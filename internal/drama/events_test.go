package drama

import (
	"strings"
	"testing"
)

func TestTranscriptDeltaThenFinal(t *testing.T) {
	var tr Transcript
	tr.Apply(map[string]any{
		"type": "message_update",
		"assistantMessageEvent": map[string]any{
			"type":  "text_delta",
			"delta": "你好",
		},
	})
	tr.Apply(map[string]any{
		"type": "message_update",
		"assistantMessageEvent": map[string]any{
			"type":  "text_delta",
			"delta": "，世界",
		},
	})
	tr.Apply(map[string]any{
		"type": "message_end",
		"message": map[string]any{
			"role": "assistant",
			"content": []any{
				map[string]any{"type": "text", "text": "你好，世界"},
			},
		},
	})
	tr.Apply(map[string]any{"type": "agent_settled"})
	if len(tr.Messages) != 1 || tr.Messages[0].Text != "你好，世界" || tr.Busy {
		t.Fatalf("%#v busy=%v", tr.Messages, tr.Busy)
	}
}

func TestPi0742AgentEndClearsBusy(t *testing.T) {
	var tr Transcript
	tr.Apply(map[string]any{"type": "agent_start"})
	tr.Apply(map[string]any{"type": "turn_start"})
	tr.Apply(map[string]any{
		"type": "message_update",
		"assistantMessageEvent": map[string]any{
			"type":  "text_delta",
			"delta": "可用",
		},
	})
	if !tr.Busy {
		t.Fatal("expected busy while streaming")
	}
	tr.Apply(map[string]any{"type": "turn_end", "toolResults": []any{}})
	if !tr.Busy {
		t.Fatal("turn_end is one model turn, not the end of the run")
	}
	tr.Apply(map[string]any{"type": "agent_end", "messages": []any{}})
	if tr.Busy || tr.assistantOpen {
		t.Fatalf("agent_end should release busy, busy=%v open=%v", tr.Busy, tr.assistantOpen)
	}
	if len(tr.Messages) != 1 || tr.Messages[0].Text != "可用" {
		t.Fatalf("%#v", tr.Messages)
	}
	tr.Apply(map[string]any{"type": "agent_start"})
	if !tr.Busy {
		t.Fatal("a later run should be busy again")
	}
}

func TestTranscriptToolDoesNotLookLikeAReply(t *testing.T) {
	var tr Transcript
	tr.Apply(map[string]any{
		"type":     "tool_execution_start",
		"toolName": "bash",
		"args":     map[string]any{"command": "node C:/skills/novel-outline/scripts/run.mjs"},
	})
	tr.Apply(map[string]any{
		"type":     "tool_execution_end",
		"toolName": "bash",
		"isError":  true,
		"error":    "not found",
	})
	if len(tr.Messages) != 2 || tr.Messages[0].Role != "tool" || tr.Messages[1].Role != "status" {
		t.Fatalf("%#v", tr.Messages)
	}
	if !strings.Contains(tr.Messages[0].Text, "novel-outline") || !strings.Contains(tr.Messages[1].Text, "not found") {
		t.Fatal(tr.Messages)
	}
}

func TestUIConfirm(t *testing.T) {
	rec := map[string]any{"id": "ui1", "method": "confirm", "title": "运行校验？"}
	resp := uiResponse(rec)
	if resp["confirmed"] != true || resp["id"] != "ui1" {
		t.Fatal(resp)
	}
	if !strings.Contains(uiNote(rec), "已自动允许") {
		t.Fatal(uiNote(rec))
	}
	if uiResponse(map[string]any{"method": "notify", "id": "n"}) != nil {
		t.Fatal("notify should not wait")
	}
}
