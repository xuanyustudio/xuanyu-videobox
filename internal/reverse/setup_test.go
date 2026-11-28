package reverse

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/narratoai/narrato-go/internal/config"
)

func TestWriteAgentConfigKeepsOtherProviders(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir) // linux UserConfigDir; windows uses APPDATA below
	appData := filepath.Join(dir, "AppData", "Roaming")
	t.Setenv("APPDATA", appData)
	agent := DataDir()
	if err := os.MkdirAll(agent, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := UpsertModelProvider(agent, "narrato-text", map[string]any{
		"baseUrl": "https://example.test/v1",
		"apiKey":  "sk-text-secret",
		"api":     "openai-completions",
	}); err != nil {
		t.Fatal(err)
	}

	cfg := config.Default()
	cfg.Replicate.APIKey = "sk-vision-secret"
	cfg.Replicate.BaseURL = "https://vision.example/v1"
	cfg.Replicate.Model = "vision-model"
	got, err := WriteAgentConfig(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if got != agent {
		t.Fatalf("agent dir %s, want %s", got, agent)
	}

	raw, err := os.ReadFile(filepath.Join(agent, "models.json"))
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	providers, _ := doc["providers"].(map[string]any)
	if providers["narrato"] == nil || providers["narrato-text"] == nil {
		t.Fatalf("providers = %#v", providers)
	}
	text, _ := providers["narrato-text"].(map[string]any)
	if text["apiKey"] != "sk-text-secret" {
		t.Fatalf("text provider was overwritten: %#v", text)
	}
	skill, err := os.ReadFile(filepath.Join(agent, "skills", "video-reverse", "SKILL.md"))
	if err != nil || len(skill) == 0 {
		t.Fatalf("video-reverse skill missing: %v", err)
	}
	info, err := os.Stat(filepath.Join(agent, "models.json"))
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm()&0o077 != 0 {
		t.Fatalf("models.json perms = %o", info.Mode().Perm())
	}
}
