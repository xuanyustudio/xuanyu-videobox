package drama

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/narratoai/narrato-go/internal/config"
	"github.com/narratoai/narrato-go/internal/reverse"
)

var idSeq atomic.Uint64

func newID() string {
	return fmt.Sprintf("d%d", idSeq.Add(1))
}

// Snapshot is a copy of the chat the UI can render without holding the session lock.
type Snapshot struct {
	Messages    []Message
	Busy        bool
	Status      string
	SessionFile string
	Closed      bool
}

// Session is one long-lived Pi RPC process bound to a drama project.
type Session struct {
	cmd         *exec.Cmd
	stdin       io.WriteCloser
	writeMu     sync.Mutex
	mu          sync.Mutex
	tr          Transcript
	status      string
	sessionFile string
	pending     map[string]chan map[string]any
	subs        []func()
	done        chan struct{}
	closed      bool
	secret      string
	project     Project
}

// OpenOptions starts a chat. Bin and AgentDir default to the app's Pi install and data dir.
type OpenOptions struct {
	Config   *config.Config
	Project  Project
	AgentDir string
	Bin      string
}

// Open starts Pi in RPC mode for this project and restores the previous session when one exists.
func Open(ctx context.Context, opt OpenOptions) (*Session, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if opt.Project.Dir == "" {
		return nil, errors.New("请先新建或打开一个短剧工程")
	}
	base, key, model, err := TextModel(opt.Config)
	if err != nil {
		return nil, err
	}
	_ = base
	agent := opt.AgentDir
	if agent == "" {
		agent = reverse.DataDir()
	}
	if !SkillsReady(agent) {
		return nil, errors.New("短剧技能还没装好。请先点「安装技能」。技能会放进 Pi 的 skills 目录，不会改动视频逆向。")
	}
	bin := opt.Bin
	if bin == "" {
		bin = reverse.LookPath()
	}
	if bin == "" {
		return nil, errors.New("尚未安装 Pi Agent。请先点「安装 Pi」。")
	}
	if err := EnsureTextProvider(agent, opt.Config); err != nil {
		return nil, err
	}
	promptFile, err := writeSystemPrompt(opt.Project, agent)
	if err != nil {
		return nil, err
	}
	sessionDir := filepath.Join(opt.Project.Dir, "pi-session")
	if err := os.MkdirAll(sessionDir, 0o755); err != nil {
		return nil, err
	}
	sessionFile := opt.Project.SessionFile
	if sessionFile != "" {
		if _, err := os.Stat(sessionFile); err != nil {
			sessionFile = ""
		}
	}
	if sessionFile == "" {
		sessionFile = latestSessionFile(sessionDir)
	}
	args := buildArgs(runArgs{
		Model:       model,
		SessionDir:  sessionDir,
		SessionFile: sessionFile,
		PromptFile:  promptFile,
		Skills:      SkillDirs(agent),
		Name:        opt.Project.Name,
	})
	sess, err := startProcess(bin, args, opt.Project.Dir, agent, key)
	if err != nil {
		return nil, err
	}
	sess.project = opt.Project
	if err := sess.bootstrap(ctx); err != nil {
		sess.Close()
		return nil, err
	}
	if file := sess.SessionFile(); file != "" {
		opt.Project.SessionFile = file
		opt.Project.Updated = time.Now()
		_ = SaveProject(opt.Project)
		sess.mu.Lock()
		sess.project = opt.Project
		sess.mu.Unlock()
	}
	return sess, nil
}

type runArgs struct {
	Model       string
	SessionDir  string
	SessionFile string
	PromptFile  string
	Skills      []string
	Name        string
}

func buildArgs(a runArgs) []string {
	args := []string{
		"--mode", "rpc",
		"--provider", TextProviderID,
		"--model", a.Model,
		"--thinking", "off",
		"--no-extensions",
		"--no-context-files",
		"--no-skills",
		"--no-mcp",
		"--approve",
		"--tools", "read,edit,write,grep,find,ls,bash",
		"--session-dir", a.SessionDir,
		"--append-system-prompt", a.PromptFile,
	}
	for _, sk := range a.Skills {
		if strings.TrimSpace(sk) == "" {
			continue
		}
		args = append(args, "--skill", sk)
	}
	if strings.TrimSpace(a.Name) != "" {
		args = append(args, "--name", a.Name)
	}
	if strings.TrimSpace(a.SessionFile) != "" {
		args = append(args, "--session", a.SessionFile)
	}
	return args
}

func latestSessionFile(dir string) string {
	var best string
	var bestTime time.Time
	_ = filepath.Walk(dir, func(p string, info os.FileInfo, err error) error {
		if err != nil || info == nil || info.IsDir() {
			return nil
		}
		if !strings.HasSuffix(strings.ToLower(info.Name()), ".jsonl") {
			return nil
		}
		if info.ModTime().After(bestTime) {
			bestTime = info.ModTime()
			best = p
		}
		return nil
	})
	return best
}

func startProcess(bin string, args []string, workDir, agentDir, secret string) (*Session, error) {
	cmd := exec.Command(bin, args...)
	hideWindow(cmd)
	cmd.Dir = workDir
	env := os.Environ()
	env = append(env,
		"PI_CODING_AGENT_DIR="+agentDir,
		"PI_TELEMETRY=0",
	)
	env = pathWithBash(env)
	cmd.Env = env
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("启动 Pi Agent 失败: %w", err)
	}
	s := &Session{
		cmd:     cmd,
		stdin:   stdin,
		pending: map[string]chan map[string]any{},
		done:    make(chan struct{}),
		secret:  secret,
		status:  "正在连接 Pi…",
	}
	go s.readLoop(stdout)
	go s.drainStderr(stderr)
	go func() {
		err := cmd.Wait()
		s.mu.Lock()
		s.closed = true
		s.tr.Busy = false
		s.tr.assistantOpen = false
		if err != nil && s.status == "" || (err != nil && !strings.Contains(s.status, "已退出")) {
			s.status = s.redact("Pi 已退出：" + err.Error())
		} else if err == nil && s.status == "正在连接 Pi…" {
			s.status = "Pi 已结束"
		}
		s.mu.Unlock()
		select {
		case <-s.done:
		default:
			close(s.done)
		}
		s.notify()
	}()
	return s, nil
}

func (s *Session) bootstrap(ctx context.Context) error {
	resp, err := s.call(ctx, map[string]any{"type": "get_state"})
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
			return errors.New("等待 Pi 就绪超时。请确认 Pi Agent 已安装，且「设置」里的文本模型地址和 Key 可用。")
		}
		return fmt.Errorf("Pi 没有就绪：%s", s.redact(err.Error()))
	}
	if data, ok := resp["data"].(map[string]any); ok {
		if file, _ := data["sessionFile"].(string); file != "" {
			s.mu.Lock()
			s.sessionFile = file
			s.mu.Unlock()
		}
	}
	hist, err := s.call(ctx, map[string]any{"type": "get_messages"})
	if err != nil {
		s.mu.Lock()
		s.status = "已连接。历史消息没有读出来，新的对话仍可继续。"
		s.mu.Unlock()
		s.notify()
		return nil
	}
	var raw []any
	if data, ok := hist["data"].(map[string]any); ok {
		raw, _ = data["messages"].([]any)
	}
	s.mu.Lock()
	s.tr.LoadHistory(raw)
	s.tr.Busy = false
	if s.sessionFile != "" {
		s.status = "已接上上次的会话"
	} else {
		s.status = "新会话已就绪"
	}
	s.mu.Unlock()
	s.notify()
	return nil
}

func (s *Session) call(ctx context.Context, cmd map[string]any) (map[string]any, error) {
	id := newID()
	cmd["id"] = id
	ch := make(chan map[string]any, 1)
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil, errors.New("会话已关闭")
	}
	s.pending[id] = ch
	s.mu.Unlock()
	if err := s.writeJSON(cmd); err != nil {
		return nil, err
	}
	select {
	case resp := <-ch:
		if ok, _ := resp["success"].(bool); !ok {
			errText, _ := resp["error"].(string)
			if strings.TrimSpace(errText) == "" {
				errText = "Pi 拒绝了命令"
			}
			return resp, errors.New(s.redact(errText))
		}
		return resp, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-s.done:
		return nil, errors.New("Pi 已退出")
	}
}

// Send queues one user turn. A slash command such as /skill:novel-outline is passed through.
func (s *Session) Send(text string) error {
	text = strings.TrimSpace(text)
	if text == "" {
		return errors.New("请输入内容")
	}
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return errors.New("会话已关闭")
	}
	busy := s.tr.Busy
	s.tr.AddUser(s.redact(text))
	s.tr.Busy = true
	s.status = "正在思考…"
	s.mu.Unlock()
	s.notify()
	msg := map[string]any{"type": "prompt", "message": text, "id": newID()}
	if busy {
		msg["streamingBehavior"] = "followUp"
	}
	if err := s.writeJSON(msg); err != nil {
		s.mu.Lock()
		s.tr.Busy = false
		s.tr.AddStatus("发送失败：" + err.Error())
		s.mu.Unlock()
		s.notify()
		return err
	}
	return nil
}

// Abort stops the current turn.
func (s *Session) Abort() error {
	if err := s.writeJSON(map[string]any{"type": "abort", "id": newID()}); err != nil {
		return err
	}
	s.mu.Lock()
	s.status = "正在停止…"
	s.mu.Unlock()
	s.notify()
	return nil
}

// Close ends the Pi process.
func (s *Session) Close() {
	if s == nil {
		return
	}
	s.writeMu.Lock()
	if s.stdin != nil {
		_ = s.stdin.Close()
		s.stdin = nil
	}
	s.writeMu.Unlock()
	select {
	case <-s.done:
	case <-time.After(2 * time.Second):
		if s.cmd != nil && s.cmd.Process != nil {
			_ = s.cmd.Process.Kill()
		}
		select {
		case <-s.done:
		case <-time.After(time.Second):
		}
	}
}

// Snapshot copies the transcript.
func (s *Session) Snapshot() Snapshot {
	if s == nil {
		return Snapshot{}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	msgs := append([]Message(nil), s.tr.Messages...)
	return Snapshot{
		Messages:    msgs,
		Busy:        s.tr.Busy,
		Status:      s.status,
		SessionFile: s.sessionFile,
		Closed:      s.closed,
	}
}

// SessionFile is the Pi session path, when Pi has created one.
func (s *Session) SessionFile() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.sessionFile
}

// Subscribe registers a callback for transcript changes. The callback must not call Close.
func (s *Session) Subscribe(fn func()) {
	if fn == nil {
		return
	}
	s.mu.Lock()
	s.subs = append(s.subs, fn)
	s.mu.Unlock()
}

func (s *Session) notify() {
	s.mu.Lock()
	subs := append([]func(){}, s.subs...)
	s.mu.Unlock()
	for _, fn := range subs {
		func() {
			defer func() { _ = recover() }()
			fn()
		}()
	}
}

func (s *Session) writeJSON(v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	b = append(b, '\n')
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	if s.stdin == nil {
		return errors.New("会话已关闭")
	}
	_, err = s.stdin.Write(b)
	return err
}

func (s *Session) readLoop(r io.Reader) {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, 64*1024), 8*1024*1024)
	for sc.Scan() {
		line := strings.TrimSpace(strings.TrimRight(sc.Text(), "\r"))
		if line == "" {
			continue
		}
		var rec map[string]any
		if err := json.Unmarshal([]byte(line), &rec); err != nil {
			s.mu.Lock()
			s.status = "有一行 Pi 输出无法解析"
			s.mu.Unlock()
			s.notify()
			continue
		}
		s.handle(rec)
	}
	if err := sc.Err(); err != nil {
		s.mu.Lock()
		s.status = s.redact("读取 Pi 输出失败：" + err.Error())
		s.mu.Unlock()
		s.notify()
	}
}

func (s *Session) handle(rec map[string]any) {
	typ, _ := rec["type"].(string)
	if typ == "extension_ui_request" {
		if resp := uiResponse(rec); resp != nil {
			_ = s.writeJSON(resp)
		}
		if note := s.redact(uiNote(rec)); note != "" {
			s.mu.Lock()
			s.tr.AddStatus(note)
			s.mu.Unlock()
			s.notify()
		}
		return
	}
	if typ == "response" {
		if id, _ := rec["id"].(string); id != "" {
			s.mu.Lock()
			ch := s.pending[id]
			delete(s.pending, id)
			s.mu.Unlock()
			if ch != nil {
				ch <- rec
			}
		}
		cmd, _ := rec["command"].(string)
		ok, _ := rec["success"].(bool)
		if cmd == "prompt" && !ok {
			errText, _ := rec["error"].(string)
			s.mu.Lock()
			s.tr.Busy = false
			s.tr.assistantOpen = false
			s.tr.AddStatus(s.redact("发送失败：" + errText))
			s.status = "发送失败"
			s.mu.Unlock()
			s.notify()
		}
		if cmd == "abort" && ok {
			s.mu.Lock()
			s.tr.Busy = false
			s.tr.assistantOpen = false
			s.status = "已停止"
			s.tr.AddStatus("已停止当前这一轮")
			s.mu.Unlock()
			s.notify()
		}
		return
	}
	s.mu.Lock()
	s.tr.Apply(redactRecord(rec, s.secret))
	if typ == "agent_settled" {
		s.status = "可以继续说"
	}
	s.mu.Unlock()
	s.notify()
}

func (s *Session) drainStderr(r io.Reader) {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		line = s.redact(line)
		s.mu.Lock()
		s.status = truncate(line, 240)
		low := strings.ToLower(line)
		if strings.Contains(low, "error") || strings.Contains(line, "失败") || strings.Contains(line, "Error") {
			s.tr.AddStatus(line)
		}
		s.mu.Unlock()
		s.notify()
	}
}

func (s *Session) redact(text string) string {
	if len(s.secret) < 8 || text == "" {
		return text
	}
	return strings.ReplaceAll(text, s.secret, "****")
}

func redactRecord(rec map[string]any, secret string) map[string]any {
	if len(secret) < 8 {
		return rec
	}
	raw, err := json.Marshal(rec)
	if err != nil || !strings.Contains(string(raw), secret) {
		return rec
	}
	raw = []byte(strings.ReplaceAll(string(raw), secret, "****"))
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		return rec
	}
	return out
}
