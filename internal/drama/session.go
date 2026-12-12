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
	bin         string
	args        []string
	workDir     string
	logPath     string
	stderrText  string
	stderrTrunc bool
	stderrDone  chan struct{}
	failure     string
	ready       bool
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
	})
	args = append(args, supportedPiFlags(bin, opt.Project.Name)...)
	logPath := filepath.Join(sessionDir, "pi-startup.log")
	sess, err := startProcess(bin, args, opt.Project.Dir, agent, key, logPath)
	if err != nil {
		return nil, err
	}
	sess.project = opt.Project
	if err := sess.bootstrap(ctx); err != nil {
		sess.Close()
		return nil, err
	}
	_ = os.Remove(logPath)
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
}

// buildArgs is the flag set defined by pi-coding-agent 0.74.2.
// --no-mcp, --approve and --name are not in that release; supportedPiFlags adds
// them only when the installed CLI defines them.
func buildArgs(a runArgs) []string {
	args := []string{
		"--mode", "rpc",
		"--provider", TextProviderID,
		"--model", a.Model,
		"--thinking", "off",
		"--no-extensions",
		"--no-context-files",
		"--no-skills",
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

func startProcess(bin string, args []string, workDir, agentDir, secret, logPath string) (*Session, error) {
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
		cmd:        cmd,
		stdin:      stdin,
		pending:    map[string]chan map[string]any{},
		done:       make(chan struct{}),
		secret:     secret,
		status:     "正在连接 Pi…",
		bin:        bin,
		args:       append([]string(nil), args...),
		workDir:    workDir,
		logPath:    logPath,
		stderrDone: make(chan struct{}),
	}
	go s.readLoop(stdout)
	go func() {
		defer close(s.stderrDone)
		s.drainStderr(stderr)
	}()
	go func() {
		// StderrPipe's read end is closed by Wait. Finish reading first so the
		// exit message still has the real stderr.
		<-s.stderrDone
		err := cmd.Wait()
		s.finishExit(err)
		s.notify()
	}()
	return s, nil
}

func (s *Session) finishExit(err error) {
	s.mu.Lock()
	code := exitCodeOf(err)
	stderr := s.stderrText
	if s.stderrTrunc {
		stderr = strings.TrimRight(stderr, "\n") + "\n（后面的输出已省略）"
	}
	waitMsg := ""
	if err != nil {
		waitMsg = s.redact(err.Error())
	}
	logPath := s.logPath
	bin := s.bin
	args := append([]string(nil), s.args...)
	workDir := s.workDir
	startup := !s.ready
	s.closed = true
	s.tr.Busy = false
	s.tr.assistantOpen = false
	s.mu.Unlock()

	if err != nil {
		detail := formatPiFailure(code, stderr, waitMsg, startup)
		if logPath != "" {
			if werr := writePiStartupLog(logPath, bin, args, workDir, code, stderr, startup); werr == nil {
				detail += "\n日志已写入 " + logPath
			}
		}
		detail = s.redact(detail)
		s.mu.Lock()
		s.failure = detail
		s.status = detail
		s.mu.Unlock()
		close(s.done)
		return
	}
	s.mu.Lock()
	if s.status == "正在连接 Pi…" {
		s.status = "Pi 已结束"
	}
	s.mu.Unlock()
	close(s.done)
}

func exitCodeOf(err error) int {
	if err == nil {
		return 0
	}
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		return ee.ExitCode()
	}
	return -1
}

func formatPiFailure(code int, stderr, waitMsg string, startup bool) string {
	stderr = strings.TrimSpace(stderr)
	var b strings.Builder
	if startup {
		b.WriteString("Pi 启动失败")
	} else {
		b.WriteString("Pi 进程已结束")
	}
	if code > 0 {
		fmt.Fprintf(&b, "，退出码 %d", code)
	} else if strings.TrimSpace(waitMsg) != "" {
		b.WriteString("：" + strings.TrimSpace(waitMsg))
	}
	b.WriteString("。")
	if stderr != "" {
		b.WriteByte('\n')
		b.WriteString(truncate(stderr, 800))
	} else {
		b.WriteString("没有留下错误输出。")
	}
	return b.String()
}

func writePiStartupLog(path, bin string, args []string, workDir string, code int, stderr string, startup bool) error {
	if strings.TrimSpace(path) == "" {
		return errors.New("没有日志路径")
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	title := "Pi 进程已结束"
	if startup {
		title = "Pi 启动失败"
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%s\n时间: %s\n退出码: %d\n工作目录: %s\n命令: %s\n参数:\n",
		title, time.Now().Format(time.RFC3339), code, workDir, bin)
	for _, a := range args {
		b.WriteString(a)
		b.WriteByte('\n')
	}
	b.WriteString("--- stderr ---\n")
	b.WriteString(stderr)
	if stderr != "" && !strings.HasSuffix(stderr, "\n") {
		b.WriteByte('\n')
	}
	return os.WriteFile(path, []byte(b.String()), 0o644)
}

func (s *Session) bootstrap(ctx context.Context) error {
	resp, err := s.call(ctx, map[string]any{"type": "get_state"})
	if err != nil {
		if msg := s.failureMessage(); msg != "" {
			return fmt.Errorf("Pi 没有就绪：%s", msg)
		}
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
		s.ready = true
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
	s.ready = true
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
		if msg := s.waitFailure(ctx); msg != "" {
			return nil, errors.New(msg)
		}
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
		if msg := s.failureMessage(); msg != "" {
			return nil, errors.New(msg)
		}
		return nil, ctx.Err()
	case <-s.done:
		if msg := s.failureMessage(); msg != "" {
			return nil, errors.New(msg)
		}
		return nil, errors.New("Pi 已退出")
	}
}

func (s *Session) failureMessage() string {
	if s == nil {
		return ""
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.failure
}

// waitFailure gives a process that died during startup a moment to publish stderr.
func (s *Session) waitFailure(ctx context.Context) string {
	if msg := s.failureMessage(); msg != "" {
		return msg
	}
	timer := time.NewTimer(500 * time.Millisecond)
	defer timer.Stop()
	select {
	case <-s.done:
	case <-ctx.Done():
	case <-timer.C:
	}
	return s.failureMessage()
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
	if typ == "agent_end" || typ == "agent_settled" {
		s.status = "可以继续说"
	}
	s.mu.Unlock()
	s.notify()
}

func (s *Session) appendStderrLocked(line string) {
	const max = 16 * 1024
	if s.stderrTrunc {
		return
	}
	extra := line
	if s.stderrText != "" {
		extra = "\n" + line
	}
	if len(s.stderrText)+len(extra) > max {
		s.stderrTrunc = true
		remain := max - len(s.stderrText)
		if remain > 0 {
			s.stderrText += extra[:remain]
		}
		return
	}
	s.stderrText += extra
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
		s.appendStderrLocked(line)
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
