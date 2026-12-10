package script

import (
	"bufio"
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptrace"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"
)

//go:embed prompt_xuanyu.txt
var xuanyuSystemPrompt string

const (
	// defaultFirstWait is how long to wait for the first response byte.
	defaultFirstWait = 10 * time.Minute
	// defaultIdleTimeout is the silence limit after bytes start arriving.
	// Each new chunk resets it, so a long reply is not cut off mid-stream.
	defaultIdleTimeout = 8 * time.Minute
	// defaultMaxWait caps the whole call even while output keeps flowing.
	defaultMaxWait = 45 * time.Minute
)

// LLM calls an OpenAI-compatible chat/completions API.
type LLM struct {
	BaseURL string
	APIKey  string
	Model   string
	HTTP    *http.Client
	// FirstWait is how long to wait for the first response byte. Zero uses defaultFirstWait.
	FirstWait time.Duration
	// IdleTimeout is the silence limit after output starts. Each new chunk extends the wait.
	IdleTimeout time.Duration
	// MaxWait caps the whole call even while output keeps flowing. Zero uses defaultMaxWait.
	MaxWait time.Duration
}

// NewLLM builds a client with default HTTP transport.
func NewLLM(baseURL, apiKey, model string) *LLM {
	return &LLM{
		BaseURL: baseURL,
		APIKey:  apiKey,
		Model:   model,
	}
}

// GenerateInput parameters for script generation.
type GenerateInput struct {
	SubtitleText  string
	WordCount     int
	OriginalRatio int
	// OnDelta receives the accumulated model text so far.
	// It is called from the request goroutine.
	OnDelta func(accumulated string)
	// OnRequestSent fires once per HTTP attempt after the request bytes are written,
	// before any model text. If the transport does not report that write, it fires
	// when response headers arrive instead. Nil is ignored. It runs on the request goroutine.
	OnRequestSent func()
}

type chatMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

type chatCompletionRequest struct {
	Model    string        `json:"model"`
	Messages []chatMessage `json:"messages"`
	Stream   bool          `json:"stream,omitempty"`
}

type chatCompletionResponse struct {
	Choices []struct {
		Message struct {
			Content string `json:"content"`
		} `json:"message"`
	} `json:"choices"`
	Error *struct {
		Message string `json:"message"`
	} `json:"error,omitempty"`
}

// GenerateScript requests script items from the LLM and parses the JSON array in the reply.
// The call streams when the server allows it. Silence after the first byte is limited by
// IdleTimeout, and every new chunk starts that limit over. FirstWait bounds the wait
// before any output arrives.
func (c *LLM) GenerateScript(ctx context.Context, in GenerateInput) ([]Item, error) {
	if c == nil {
		return nil, fmt.Errorf("llm: nil client")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)

	var textRunes atomic.Int64
	onDelta := func(s string) {
		textRunes.Store(int64(utf8.RuneCountInString(s)))
		if in.OnDelta != nil {
			in.OnDelta(s)
		}
	}

	start := time.Now()
	act := &byteActivity{last: start}
	stopWatch := make(chan struct{})
	defer close(stopWatch)
	go c.watchOutput(ctx, cancel, stopWatch, act, &textRunes)

	content, err := c.complete(ctx, in, act, onDelta)
	if err != nil {
		if cause := context.Cause(ctx); cause != nil && !errors.Is(cause, context.Canceled) {
			return nil, cause
		}
		if errors.Is(err, context.Canceled) {
			return nil, err
		}
		return nil, withWaitInfo(err, time.Since(start), int(textRunes.Load()))
	}
	items, err := parseScriptItems(content)
	if err != nil {
		return nil, withWaitInfo(err, time.Since(start), int(textRunes.Load()))
	}
	return items, nil
}

// withWaitInfo adds elapsed time and received text size to errors after a long wait.
// Relays often drop long requests at a fixed limit and answer with a misleading status.
func withWaitInfo(err error, elapsed time.Duration, chars int) error {
	if elapsed < 30*time.Second {
		return err
	}
	var hint string
	if chars > 0 {
		hint = fmt.Sprintf("（等待 %s，已收到 %d 字后中断。多半是中转站对单次请求有时长上限，不是地址或密钥问题）", prettyDuration(elapsed), chars)
	} else {
		hint = fmt.Sprintf("（等待 %s 后中断，期间没有收到任何文字。多半是中转站对单次请求有时长上限且不支持流式输出，不是地址或密钥问题）", prettyDuration(elapsed))
	}
	return fmt.Errorf("%w%s", err, hint)
}

func parseScriptItems(content string) ([]Item, error) {
	jsonText, err := extractJSONArray(content)
	if err != nil {
		return nil, err
	}
	var items []Item
	if err := json.Unmarshal([]byte(jsonText), &items); err != nil {
		return nil, fmt.Errorf("llm: decode items: %w", err)
	}
	return items, nil
}

func (c *LLM) firstWait() time.Duration {
	if c != nil && c.FirstWait > 0 {
		return c.FirstWait
	}
	return defaultFirstWait
}

func (c *LLM) idleTimeout() time.Duration {
	if c != nil && c.IdleTimeout > 0 {
		return c.IdleTimeout
	}
	return defaultIdleTimeout
}

func (c *LLM) maxWait() time.Duration {
	if c != nil && c.MaxWait > 0 {
		return c.MaxWait
	}
	return defaultMaxWait
}

func (c *LLM) watchOutput(ctx context.Context, cancel context.CancelCauseFunc, stop <-chan struct{}, act *byteActivity, textRunes *atomic.Int64) {
	first := c.firstWait()
	idle := c.idleTimeout()
	maxWait := c.maxWait()
	tick := 500 * time.Millisecond
	shortest := idle
	if first < shortest {
		shortest = first
	}
	if shortest < tick {
		tick = shortest / 2
	}
	if tick < 50*time.Millisecond {
		tick = 50 * time.Millisecond
	}
	start := time.Now()
	ticker := time.NewTicker(tick)
	defer ticker.Stop()
	for {
		select {
		case <-stop:
			return
		case <-ctx.Done():
			return
		case <-ticker.C:
			last, n := act.snapshot()
			chars := int(textRunes.Load())
			if n == 0 {
				if time.Since(start) > first {
					cancel(fmt.Errorf("等待模型超时（%s 内没有输出）", prettyDuration(first)))
					return
				}
				continue
			}
			if time.Since(start) > maxWait {
				cancel(fmt.Errorf("生成已超过 %s，已停止（已收到 %d 字）", prettyDuration(maxWait), chars))
				return
			}
			if time.Since(last) > idle {
				if chars > 0 {
					cancel(fmt.Errorf("模型已 %s 没有新输出（已收到 %d 字）", prettyDuration(idle), chars))
				} else {
					cancel(fmt.Errorf("模型已 %s 没有新输出", prettyDuration(idle)))
				}
				return
			}
		}
	}
}

func (c *LLM) complete(ctx context.Context, in GenerateInput, act *byteActivity, onDelta func(string)) (string, error) {
	text, err := c.roundTrip(ctx, in, true, act, onDelta)
	if err != nil && streamRejected(err) {
		return c.roundTrip(ctx, in, false, act, onDelta)
	}
	return text, err
}

func streamRejected(err error) bool {
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "http 400") && strings.Contains(msg, "stream")
}

func (c *LLM) roundTrip(ctx context.Context, in GenerateInput, stream bool, act *byteActivity, onDelta func(string)) (string, error) {
	userContent := fmt.Sprintf(
		"字幕内容：\n%s\n\n目标解说字数：%d\n原片占比（%%）：%d",
		in.SubtitleText,
		in.WordCount,
		in.OriginalRatio,
	)
	reqBody := chatCompletionRequest{
		Model:  c.Model,
		Stream: stream,
		Messages: []chatMessage{
			{Role: "system", Content: strings.TrimSpace(xuanyuSystemPrompt)},
			{Role: "user", Content: userContent},
		},
	}
	payload, err := json.Marshal(reqBody)
	if err != nil {
		return "", fmt.Errorf("llm: marshal request: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, ChatCompletionsURL(c.BaseURL), bytes.NewReader(payload))
	if err != nil {
		return "", fmt.Errorf("llm: new request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "text/event-stream, application/json")
	req.Header.Set("Authorization", "Bearer "+c.APIKey)

	// Do blocks until response headers. The relay can already be billing the
	// call (预扣 / 处理中) while this client is still inside Do, or while the
	// body is open and the model has not emitted text yet. Tell the UI as soon
	// as the request is on the wire, without changing the generated script.
	notifySent := notifyOnce(in.OnRequestSent)
	req = req.WithContext(httptrace.WithClientTrace(req.Context(), &httptrace.ClientTrace{
		WroteRequest: func(info httptrace.WroteRequestInfo) {
			if info.Err == nil {
				notifySent()
			}
		},
	}))

	httpClient := c.HTTP
	if httpClient == nil {
		httpClient = &http.Client{}
	}
	resp, err := httpClient.Do(req)
	if err != nil {
		if cause := context.Cause(ctx); cause != nil && !errors.Is(cause, context.Canceled) {
			return "", cause
		}
		return "", fmt.Errorf("llm: do request: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		body, _ := io.ReadAll(&activityReader{r: resp.Body, a: act})
		return "", fmt.Errorf("%s", formatHTTPError(resp.StatusCode, body))
	}
	notifySent()
	text, err := readModelText(resp.Header.Get("Content-Type"), &activityReader{r: resp.Body, a: act}, onDelta)
	if err != nil {
		if cause := context.Cause(ctx); cause != nil && !errors.Is(cause, context.Canceled) {
			return "", cause
		}
		return "", err
	}
	return text, nil
}

type streamChunk struct {
	Choices []struct {
		Delta struct {
			Content string `json:"content"`
		} `json:"delta"`
		Message struct {
			Content string `json:"content"`
		} `json:"message"`
		Text string `json:"text"`
	} `json:"choices"`
	Error *struct {
		Message string `json:"message"`
	} `json:"error,omitempty"`
}

func readModelText(contentType string, r io.Reader, onDelta func(string)) (string, error) {
	br := bufio.NewReader(r)
	if isEventStream(contentType, br) {
		return readSSE(br, onDelta)
	}
	body, err := io.ReadAll(br)
	if err != nil {
		return "", fmt.Errorf("llm: read response: %w", err)
	}
	text, err := contentFromJSON(body)
	if err != nil {
		return "", err
	}
	if onDelta != nil && text != "" {
		onDelta(text)
	}
	return text, nil
}

func isEventStream(contentType string, br *bufio.Reader) bool {
	if strings.Contains(strings.ToLower(contentType), "text/event-stream") {
		return true
	}
	peek, err := br.Peek(64)
	if err != nil && len(peek) == 0 {
		return false
	}
	trim := bytes.TrimSpace(peek)
	return bytes.HasPrefix(trim, []byte("data:")) || bytes.HasPrefix(trim, []byte(":"))
}

func readSSE(r io.Reader, onDelta func(string)) (string, error) {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64*1024), 4*1024*1024)
	var acc strings.Builder
	prev := 0
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, ":") {
			continue
		}
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		data := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if data == "[DONE]" {
			break
		}
		if err := applyStreamData(&acc, data); err != nil {
			return "", err
		}
		if onDelta != nil && acc.Len() != prev {
			prev = acc.Len()
			onDelta(acc.String())
		}
	}
	if err := sc.Err(); err != nil {
		if _, perr := parseScriptItems(acc.String()); perr == nil {
			return acc.String(), nil
		}
		return "", fmt.Errorf("llm: read response: %w", err)
	}
	if acc.Len() == 0 {
		return "", fmt.Errorf("llm: empty message content")
	}
	return acc.String(), nil
}

func applyStreamData(acc *strings.Builder, data string) error {
	var chunk streamChunk
	if err := json.Unmarshal([]byte(data), &chunk); err != nil {
		return nil
	}
	if chunk.Error != nil && chunk.Error.Message != "" {
		return fmt.Errorf("llm: api error: %s", chunk.Error.Message)
	}
	if len(chunk.Choices) == 0 {
		return nil
	}
	ch := chunk.Choices[0]
	appendChunk(acc, ch.Delta.Content, ch.Message.Content, ch.Text)
	return nil
}

func appendChunk(acc *strings.Builder, delta, message, text string) {
	piece := delta
	if piece == "" {
		piece = text
	}
	if piece != "" {
		acc.WriteString(piece)
		return
	}
	if message == "" {
		return
	}
	cur := acc.String()
	if cur == "" || strings.HasPrefix(message, cur) {
		acc.Reset()
		acc.WriteString(message)
		return
	}
	if strings.Contains(cur, message) {
		return
	}
	acc.WriteString(message)
}

func contentFromJSON(body []byte) (string, error) {
	var completion chatCompletionResponse
	if err := json.Unmarshal(body, &completion); err != nil {
		return "", fmt.Errorf("llm: decode response: %w", err)
	}
	if completion.Error != nil && completion.Error.Message != "" {
		return "", fmt.Errorf("llm: api error: %s", completion.Error.Message)
	}
	if len(completion.Choices) == 0 {
		return "", fmt.Errorf("llm: empty choices")
	}
	return completion.Choices[0].Message.Content, nil
}

func notifyOnce(fn func()) func() {
	var once sync.Once
	return func() {
		if fn == nil {
			return
		}
		once.Do(fn)
	}
}

type byteActivity struct {
	mu   sync.Mutex
	last time.Time
	n    int
}

func (a *byteActivity) touch(n int) {
	a.mu.Lock()
	a.last = time.Now()
	a.n += n
	a.mu.Unlock()
}

func (a *byteActivity) snapshot() (time.Time, int) {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.last, a.n
}

type activityReader struct {
	r io.Reader
	a *byteActivity
}

func (r *activityReader) Read(p []byte) (int, error) {
	n, err := r.r.Read(p)
	if n > 0 {
		r.a.touch(n)
	}
	return n, err
}

func prettyDuration(d time.Duration) string {
	if d < time.Second {
		return d.Truncate(time.Millisecond).String()
	}
	d = d.Round(time.Second)
	if d < time.Minute {
		return fmt.Sprintf("%d 秒", int(d/time.Second))
	}
	if d%time.Minute == 0 {
		return fmt.Sprintf("%d 分钟", int(d/time.Minute))
	}
	return fmt.Sprintf("%d 分 %d 秒", int(d/time.Minute), int((d%time.Minute)/time.Second))
}

// ChatCompletionsURL normalizes an OpenAI-compatible base URL and appends /chat/completions.
func ChatCompletionsURL(baseURL string) string {
	base := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	// Common mistake: paste https://ai.lupoapi.com without /v1 (homepage HTML, not API).
	if u, err := url.Parse(base); err == nil {
		if u.Scheme == "https" && strings.Trim(u.Path, "/") == "" {
			base = base + "/v1"
		}
	}
	return base + "/chat/completions"
}

func extractJSONArray(content string) (string, error) {
	s := strings.TrimSpace(content)
	if s == "" {
		return "", fmt.Errorf("llm: empty message content")
	}
	s = stripMarkdownJSONFences(s)
	s = strings.TrimSpace(s)
	if s == "" {
		return "", fmt.Errorf("llm: empty json payload")
	}
	return s, nil
}

func stripMarkdownJSONFences(s string) string {
	s = strings.TrimSpace(s)
	if !strings.HasPrefix(s, "```") {
		return s
	}
	s = strings.TrimPrefix(s, "```")
	s = strings.TrimSpace(s)
	if strings.HasPrefix(strings.ToLower(s), "json") {
		s = strings.TrimSpace(s[4:])
	}
	if idx := strings.LastIndex(s, "```"); idx >= 0 {
		s = s[:idx]
	}
	return strings.TrimSpace(s)
}

func formatHTTPError(code int, body []byte) string {
	msg := strings.TrimSpace(string(body))
	switch code {
	case 401, 403:
		return fmt.Sprintf("LLM 鉴权失败（HTTP %d），请检查设置里的 API Key", code)
	case 404:
		s := fmt.Sprintf("LLM 返回 HTTP %d：接口地址或模型名不对（请检查 Base URL 是否以 /v1 结尾、模型名是否存在）", code)
		if msg != "" {
			s += "。服务器返回: " + truncateRunes(msg, 180)
		}
		return s
	case 429:
		return fmt.Sprintf("LLM 请求过于频繁（HTTP %d），请稍后重试", code)
	case 502, 503, 504:
		hint := "上游服务暂时不可用"
		if strings.Contains(strings.ToLower(msg), "upstream") {
			hint = "上游模型服务暂时不可用（中转站/模型侧故障）"
		}
		return fmt.Sprintf("LLM %s（HTTP %d）。可稍后重试，或在设置里换模型/换 API 地址。详情: %s", hint, code, truncateRunes(msg, 180))
	default:
		return fmt.Sprintf("LLM 请求失败（HTTP %d）: %s", code, truncateRunes(msg, 240))
	}
}

func truncateRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}
