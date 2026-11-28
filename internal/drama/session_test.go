package drama

import (
	"bufio"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/narratoai/narrato-go/internal/config"
)

func TestMain(m *testing.M) {
	if os.Getenv("DRAMA_FAKE_PI") == "1" {
		runFakePI()
		return
	}
	os.Exit(m.Run())
}

func TestOpenFakePI(t *testing.T) {
	src := t.TempDir()
	writeSkillFixture(t, src)
	agent := t.TempDir()
	if err := os.MkdirAll(filepath.Join(agent, "skills", "video-reverse"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(agent, "skills", "video-reverse", "SKILL.md"), []byte("KEEP-REVERSE"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := Install(context.Background(), InstallOptions{AgentDir: agent, SourceDir: src}); err != nil {
		t.Fatal(err)
	}
	proj, err := CreateProject(t.TempDir(), "渡口")
	if err != nil {
		t.Fatal(err)
	}
	bin, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	wrapper := filepath.Join(t.TempDir(), "pi-wrapper.sh")
	argsFile := filepath.Join(t.TempDir(), "args.txt")
	script := "#!/bin/sh\nprintf '%s\\n' \"$@\" > \"$DRAMA_ARGS_FILE\"\nexport DRAMA_FAKE_PI=1\nexec \"$DRAMA_TEST_BIN\" -test.run=^$\n"
	if err := os.WriteFile(wrapper, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("DRAMA_ARGS_FILE", argsFile)
	t.Setenv("DRAMA_TEST_BIN", bin)

	cfg := config.Default()
	cfg.LLM.BaseURL = "https://relay.example/v1/"
	cfg.LLM.APIKey = "sk-test-secret"
	cfg.LLM.Model = "demo-chat"
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	sess, err := Open(ctx, OpenOptions{Config: cfg, Project: proj, AgentDir: agent, Bin: wrapper})
	if err != nil {
		t.Fatal(err)
	}
	defer sess.Close()

	snap := sess.Snapshot()
	if !containsText(snap.Messages, "上次说到渡口") || !containsText(snap.Messages, "大纲还在") {
		t.Fatalf("history = %#v", snap.Messages)
	}
	if err := sess.Send("请只回复你好"); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(8 * time.Second)
	var last Snapshot
	for time.Now().Before(deadline) {
		last = sess.Snapshot()
		if containsText(last.Messages, "你好，世界") && containsText(last.Messages, "已自动允许") && !last.Busy {
			break
		}
		time.Sleep(30 * time.Millisecond)
	}
	if !containsText(last.Messages, "你好，世界") || !containsText(last.Messages, "已自动允许") || last.Busy {
		t.Fatalf("final %#v busy=%v status=%s", last.Messages, last.Busy, last.Status)
	}
	blob := last.Status + "\n"
	for _, m := range last.Messages {
		blob += m.Text + "\n"
	}
	if strings.Contains(blob, "sk-test-secret") {
		t.Fatal("api key leaked into the transcript")
	}
	args, err := os.ReadFile(argsFile)
	if err != nil {
		t.Fatal(err)
	}
	argText := string(args)
	if strings.Contains(argText, "sk-test-secret") || strings.Contains(argText, "video-reverse") || strings.Contains(argText, "--no-session") {
		t.Fatal(argText)
	}
	if !strings.Contains(argText, "novel-outline") || !strings.Contains(argText, "--no-skills") || !strings.Contains(argText, "narrato-text") {
		t.Fatal(argText)
	}
	raw, err := os.ReadFile(filepath.Join(agent, "models.json"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), "https://relay.example/v1") || !strings.Contains(string(raw), "demo-chat") {
		t.Fatal(string(raw))
	}
	loaded, err := LoadProject(proj.Dir)
	if err != nil || loaded.SessionFile == "" {
		t.Fatalf("session not saved: %+v %v", loaded, err)
	}
	kept, err := os.ReadFile(filepath.Join(agent, "skills", "video-reverse", "SKILL.md"))
	if err != nil || string(kept) != "KEEP-REVERSE" {
		t.Fatalf("reverse skill = %q %v", kept, err)
	}
}

func containsText(msgs []Message, sub string) bool {
	for _, m := range msgs {
		if strings.Contains(m.Text, sub) {
			return true
		}
	}
	return false
}

func runFakePI() {
	in := bufio.NewReader(os.Stdin)
	write := func(v any) {
		b, err := json.Marshal(v)
		if err != nil {
			return
		}
		_, _ = os.Stdout.Write(append(b, '\n'))
	}
	read := func() (map[string]any, error) {
		line, err := in.ReadString('\n')
		if err != nil {
			return nil, err
		}
		var rec map[string]any
		if err := json.Unmarshal([]byte(line), &rec); err != nil {
			return nil, err
		}
		return rec, nil
	}
	for {
		rec, err := read()
		if err != nil {
			return
		}
		typ, _ := rec["type"].(string)
		id, _ := rec["id"].(string)
		switch typ {
		case "get_state":
			write(map[string]any{
				"type": "response", "id": id, "command": "get_state", "success": true,
				"data": map[string]any{
					"sessionFile": filepath.Join(os.TempDir(), "narrato-fake-session.jsonl"),
					"isStreaming": false,
				},
			})
		case "get_messages":
			write(map[string]any{
				"type": "response", "id": id, "command": "get_messages", "success": true,
				"data": map[string]any{"messages": []any{
					map[string]any{"role": "user", "content": "上次说到渡口"},
					map[string]any{"role": "assistant", "content": []any{
						map[string]any{"type": "text", "text": "大纲还在"},
					}},
				}},
			})
		case "prompt":
			write(map[string]any{"type": "response", "id": id, "command": "prompt", "success": true})
			write(map[string]any{
				"type":                  "message_update",
				"assistantMessageEvent": map[string]any{"type": "text_delta", "delta": "你好"},
			})
			write(map[string]any{
				"type":    "extension_ui_request",
				"id":      "ui1",
				"method":  "confirm",
				"title":   "运行校验？",
				"message": "node skill",
			})
			if _, err := read(); err != nil {
				return
			}
			write(map[string]any{
				"type": "message_end",
				"message": map[string]any{
					"role": "assistant",
					"content": []any{
						map[string]any{"type": "text", "text": "你好，世界"},
					},
				},
			})
			write(map[string]any{"type": "agent_settled"})
		case "abort":
			write(map[string]any{"type": "response", "id": id, "command": "abort", "success": true})
		default:
			if typ == "extension_ui_response" {
				continue
			}
			write(map[string]any{"type": "response", "id": id, "command": typ, "success": true})
		}
	}
}
