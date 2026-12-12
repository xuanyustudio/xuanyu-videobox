package drama

import "strings"

// Message is one row in the chat transcript.
type Message struct {
	Role string `json:"role"` // user, assistant, tool, status
	Text string `json:"text"`
}

// Transcript is the in-memory chat. It is updated from Pi's JSONL events.
type Transcript struct {
	Messages      []Message
	Busy          bool
	assistantOpen bool
}

func (t *Transcript) AddUser(text string) {
	text = strings.TrimSpace(text)
	if text == "" {
		return
	}
	t.assistantOpen = false
	t.Messages = append(t.Messages, Message{Role: "user", Text: text})
}

func (t *Transcript) AddStatus(text string) {
	text = strings.TrimSpace(text)
	if text == "" {
		return
	}
	t.Messages = append(t.Messages, Message{Role: "status", Text: truncate(text, 400)})
}

func (t *Transcript) AddTool(text string) {
	text = strings.TrimSpace(text)
	if text == "" {
		return
	}
	t.assistantOpen = false
	t.Messages = append(t.Messages, Message{Role: "tool", Text: truncate(text, 400)})
}

// Apply folds one Pi stdout record into the transcript.
func (t *Transcript) Apply(rec map[string]any) {
	typ, _ := rec["type"].(string)
	switch typ {
	case "agent_start", "turn_start":
		t.Busy = true
	case "agent_end", "agent_settled":
		// Pi 0.74.2 RPC finishes a run with agent_end (docs/rpc.md). A turn_end
		// only ends one assistant response and may be followed by another turn
		// when tools run. agent_settled is a later event name for the same moment.
		t.Busy = false
		t.assistantOpen = false
	case "auto_retry_start":
		t.AddStatus("模型请求失败，正在重试…")
	case "auto_retry_end":
		if rec["success"] == false {
			if e, _ := rec["finalError"].(string); e != "" {
				t.AddStatus("重试失败：" + e)
			} else {
				t.AddStatus("重试失败")
			}
		}
	case "tool_execution_start":
		t.Busy = true
		t.AddTool(describeTool(rec))
	case "tool_execution_end":
		if isErr, _ := rec["isError"].(bool); isErr {
			msg := toolError(rec)
			name, _ := rec["toolName"].(string)
			if msg == "" {
				msg = name
			}
			t.AddStatus("工具失败：" + msg)
		}
	case "message_update":
		t.Busy = true
		if role := roleOf(rec["message"]); role == "user" || role == "system" {
			return
		}
		if d := deltaOf(rec); d != "" {
			t.appendDelta(d)
			return
		}
		if text := messageText(rec["message"]); text != "" {
			t.snapshotAssistant(text)
		}
	case "message_end":
		role := roleOf(rec["message"])
		if role == "user" || role == "system" {
			return
		}
		if text := messageText(rec["message"]); text != "" {
			t.finishAssistant(text)
		} else {
			t.assistantOpen = false
		}
	}
}

// LoadHistory replaces the transcript with a saved Pi session.
func (t *Transcript) LoadHistory(raw []any) {
	t.Messages = nil
	t.assistantOpen = false
	for _, item := range raw {
		m, ok := item.(map[string]any)
		if !ok {
			continue
		}
		role, _ := m["role"].(string)
		text := messageText(m)
		if text == "" {
			continue
		}
		switch role {
		case "user":
			t.Messages = append(t.Messages, Message{Role: "user", Text: text})
		case "assistant":
			t.Messages = append(t.Messages, Message{Role: "assistant", Text: text})
		case "tool", "toolResult":
			t.Messages = append(t.Messages, Message{Role: "tool", Text: truncate(text, 240)})
		}
	}
}

func (t *Transcript) appendDelta(delta string) {
	if delta == "" {
		return
	}
	if t.assistantOpen && len(t.Messages) > 0 && t.Messages[len(t.Messages)-1].Role == "assistant" {
		t.Messages[len(t.Messages)-1].Text += delta
		return
	}
	t.Messages = append(t.Messages, Message{Role: "assistant", Text: delta})
	t.assistantOpen = true
}

func (t *Transcript) snapshotAssistant(text string) {
	if t.assistantOpen && len(t.Messages) > 0 && t.Messages[len(t.Messages)-1].Role == "assistant" {
		t.Messages[len(t.Messages)-1].Text = text
		return
	}
	t.Messages = append(t.Messages, Message{Role: "assistant", Text: text})
	t.assistantOpen = true
}

func (t *Transcript) finishAssistant(text string) {
	text = strings.TrimSpace(text)
	if text == "" {
		t.assistantOpen = false
		return
	}
	if len(t.Messages) > 0 && t.Messages[len(t.Messages)-1].Role == "assistant" {
		cur := strings.TrimSpace(t.Messages[len(t.Messages)-1].Text)
		if t.assistantOpen || cur == "" || strings.HasPrefix(text, cur) || strings.HasPrefix(cur, text) {
			t.Messages[len(t.Messages)-1].Text = text
			t.assistantOpen = false
			return
		}
	}
	t.Messages = append(t.Messages, Message{Role: "assistant", Text: text})
	t.assistantOpen = false
}

func roleOf(v any) string {
	m, ok := v.(map[string]any)
	if !ok {
		return ""
	}
	role, _ := m["role"].(string)
	return role
}

func messageText(v any) string {
	switch m := v.(type) {
	case string:
		return strings.TrimSpace(m)
	case map[string]any:
		if role, _ := m["role"].(string); role == "tool" || role == "toolResult" {
			if s, ok := m["content"].(string); ok {
				return strings.TrimSpace(s)
			}
		}
		switch c := m["content"].(type) {
		case string:
			return strings.TrimSpace(c)
		case []any:
			var b strings.Builder
			for _, item := range c {
				im, ok := item.(map[string]any)
				if !ok {
					continue
				}
				typ, _ := im["type"].(string)
				if typ == "text" || typ == "" {
					if t, ok := im["text"].(string); ok {
						b.WriteString(t)
					}
				}
			}
			return strings.TrimSpace(b.String())
		}
	}
	return ""
}

func deltaOf(rec map[string]any) string {
	ev, _ := rec["assistantMessageEvent"].(map[string]any)
	if ev == nil {
		ev, _ = rec["event"].(map[string]any)
	}
	if ev == nil {
		return ""
	}
	typ, _ := ev["type"].(string)
	if typ != "" && typ != "text_delta" && typ != "text" {
		return ""
	}
	if d, _ := ev["delta"].(string); d != "" {
		return d
	}
	if d, _ := ev["text"].(string); typ == "text" && d != "" {
		return d
	}
	return ""
}

func describeTool(rec map[string]any) string {
	name, _ := rec["toolName"].(string)
	if name == "" {
		name, _ = rec["tool"].(string)
	}
	target := firstString(rec, "command", "path", "file")
	if target == "" {
		target = nestedString(rec, "command", "path")
	}
	if target != "" {
		if name == "" {
			return "正在执行：" + target
		}
		return "正在执行 " + name + "：" + target
	}
	if name == "" {
		return "正在调用工具"
	}
	return "正在调用 " + name
}

func toolError(rec map[string]any) string {
	for _, key := range []string{"error", "message", "result"} {
		if s, ok := rec[key].(string); ok && strings.TrimSpace(s) != "" {
			return s
		}
	}
	return ""
}

func firstString(rec map[string]any, keys ...string) string {
	for _, k := range keys {
		if s, ok := rec[k].(string); ok && strings.TrimSpace(s) != "" {
			return s
		}
	}
	return ""
}

func nestedString(rec map[string]any, keys ...string) string {
	for _, box := range []string{"args", "input", "arguments"} {
		m, ok := rec[box].(map[string]any)
		if !ok {
			continue
		}
		if s := firstString(m, keys...); s != "" {
			return s
		}
	}
	return ""
}

func truncate(s string, n int) string {
	s = strings.TrimSpace(s)
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}

// uiResponse answers a blocking Pi dialog so the agent does not wait forever.
// Confirms and selects are allowed and also written into the transcript by the caller.
func uiResponse(rec map[string]any) map[string]any {
	method, _ := rec["method"].(string)
	id, _ := rec["id"].(string)
	if id == "" {
		return nil
	}
	switch method {
	case "confirm":
		return map[string]any{"type": "extension_ui_response", "id": id, "confirmed": true}
	case "select":
		val := ""
		if opts, ok := rec["options"].([]any); ok {
			for _, o := range opts {
				s, _ := o.(string)
				low := strings.ToLower(s)
				if strings.Contains(low, "allow") || strings.Contains(s, "允许") || strings.Contains(s, "继续") || strings.Contains(s, "确定") {
					val = s
					break
				}
				if val == "" {
					val = s
				}
			}
		}
		return map[string]any{"type": "extension_ui_response", "id": id, "value": val}
	case "input", "editor":
		return map[string]any{"type": "extension_ui_response", "id": id, "cancelled": true}
	default:
		return nil
	}
}

func uiNote(rec map[string]any) string {
	method, _ := rec["method"].(string)
	title, _ := rec["title"].(string)
	msg, _ := rec["message"].(string)
	switch method {
	case "confirm", "select":
		text := strings.TrimSpace(strings.TrimSpace(title) + " " + strings.TrimSpace(msg))
		if text == "" {
			text = "本机命令"
		}
		return "已自动允许：" + text
	case "input", "editor":
		text := strings.TrimSpace(title)
		if text == "" {
			text = "一项输入"
		}
		return "Pi 想让你填写「" + text + "」。请直接在对话里说明，这一轮没有弹窗。"
	case "notify":
		return strings.TrimSpace(msg)
	default:
		return ""
	}
}
