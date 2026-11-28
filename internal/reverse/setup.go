package reverse

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"

	"github.com/narratoai/narrato-go/internal/config"
)

// VisionProviderID is the models.json provider used by 视频逆向 and 提示词提取.
// Other providers in the same file (for example the short-drama text model) are kept.
const VisionProviderID = "narrato"

// WriteAgentConfig writes an isolated Pi models.json / settings.json
// that points at the vision model already configured in Narrato.
// It updates only the vision provider, so a text provider written for 短剧 Agent stays put.
func WriteAgentConfig(cfg *config.Config) (agentDir string, err error) {
	if cfg == nil {
		return "", fmt.Errorf("缺少配置")
	}
	agentDir = DataDir()
	if err = os.MkdirAll(filepath.Join(agentDir, "skills", "video-reverse"), 0o755); err != nil {
		return "", err
	}
	if err = UpsertModelProvider(agentDir, VisionProviderID, visionProvider(cfg)); err != nil {
		return "", err
	}
	settings := map[string]any{
		"defaultProjectTrust": "always",
		"quietStartup":        true,
	}
	sraw, err := json.MarshalIndent(settings, "", "  ")
	if err != nil {
		return "", err
	}
	if err = os.WriteFile(filepath.Join(agentDir, "settings.json"), sraw, 0o644); err != nil {
		return "", err
	}
	if err = os.WriteFile(filepath.Join(agentDir, "skills", "video-reverse", "SKILL.md"), []byte(skillMD), 0o644); err != nil {
		return "", err
	}
	return agentDir, nil
}

func visionProvider(cfg *config.Config) map[string]any {
	rep := cfg.Replicate
	base := rep.BaseURL
	if base == "" {
		base = "https://api-inference.modelscope.cn/v1"
	}
	model := rep.Model
	if model == "" {
		model = "Qwen/Qwen3-VL-8B-Instruct"
	}
	return map[string]any{
		"baseUrl": base,
		"api":     "openai-completions",
		"apiKey":  rep.APIKey,
		"compat": map[string]any{
			"supportsDeveloperRole":   false,
			"supportsReasoningEffort": false,
		},
		"models": []map[string]any{{
			"id":            model,
			"name":          "玄宇视觉",
			"reasoning":     false,
			"input":         []string{"text", "image"},
			"contextWindow": 131072,
			"maxTokens":     32768,
		}},
	}
}

func ModelID(cfg *config.Config) string {
	m := cfg.Replicate.Model
	if m == "" {
		return "Qwen/Qwen3-VL-8B-Instruct"
	}
	return m
}
