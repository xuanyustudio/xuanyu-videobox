package drama

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/narratoai/narrato-go/internal/config"
	"github.com/narratoai/narrato-go/internal/reverse"
)

func TestEnsureTextProviderKeepsVision(t *testing.T) {
	agent := t.TempDir()
	if err := reverse.UpsertModelProvider(agent, reverse.VisionProviderID, map[string]any{
		"baseUrl": "https://vision.example/v1",
		"apiKey":  "sk-vision-secret",
		"api":     "openai-completions",
	}); err != nil {
		t.Fatal(err)
	}
	cfg := config.Default()
	cfg.LLM.BaseURL = "https://relay.example/v1"
	cfg.LLM.APIKey = "sk-text-secret"
	cfg.LLM.Model = "demo-chat"
	if err := EnsureTextProvider(agent, cfg); err != nil {
		t.Fatal(err)
	}
	if err := reverse.UpsertModelProvider(agent, reverse.VisionProviderID, map[string]any{
		"baseUrl": "https://vision.example/v1",
		"apiKey":  "sk-vision-secret",
		"api":     "openai-completions",
	}); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(agent, "models.json"))
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	providers := doc["providers"].(map[string]any)
	text := providers[TextProviderID].(map[string]any)
	vision := providers[reverse.VisionProviderID].(map[string]any)
	if text["baseUrl"] != "https://relay.example/v1" || text["apiKey"] != "sk-text-secret" {
		t.Fatalf("text provider = %#v", text)
	}
	if vision["apiKey"] != "sk-vision-secret" {
		t.Fatalf("vision provider = %#v", vision)
	}
	models := text["models"].([]any)
	model := models[0].(map[string]any)
	input := model["input"].([]any)
	if len(input) != 1 || input[0] != "text" {
		t.Fatalf("input = %#v", input)
	}
	if TextProviderID == reverse.VisionProviderID {
		t.Fatal("providers must stay distinct")
	}
}

func TestTextModelRequiresSettings(t *testing.T) {
	_, _, _, err := TextModel(config.Default())
	if err == nil || !strings.Contains(err.Error(), "设置") || strings.Contains(err.Error(), "sk-") {
		t.Fatal(err)
	}
}
