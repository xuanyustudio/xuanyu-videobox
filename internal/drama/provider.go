package drama

import (
	"errors"
	"strings"

	"github.com/narratoai/narrato-go/internal/config"
	"github.com/narratoai/narrato-go/internal/reverse"
)

// TextProviderID is the models.json provider for short-drama text turns.
// It is separate from the vision provider used by 视频逆向.
const TextProviderID = "narrato-text"

// TextModel reads the OpenAI-compatible chat settings. The base URL is whatever
// the user saved (often a relay); it is not pinned to the vision model.
func TextModel(cfg *config.Config) (baseURL, apiKey, model string, err error) {
	if cfg == nil {
		return "", "", "", errors.New("缺少配置")
	}
	baseURL = strings.TrimRight(strings.TrimSpace(cfg.LLM.BaseURL), "/")
	if baseURL == "" {
		baseURL = "https://api.openai.com/v1"
	}
	apiKey = strings.TrimSpace(cfg.LLM.APIKey)
	model = strings.TrimSpace(cfg.LLM.Model)
	if apiKey == "" || model == "" {
		return "", "", "", errors.New("请先在「设置」里填写文本模型的 Base URL、API Key 和模型名。短剧 Agent 走这项 OpenAI 兼容接口，不使用视觉模型。")
	}
	return baseURL, apiKey, model, nil
}

// EnsureTextProvider merges the text model into Pi's models.json without removing the vision provider.
func EnsureTextProvider(agentDir string, cfg *config.Config) error {
	baseURL, apiKey, model, err := TextModel(cfg)
	if err != nil {
		return err
	}
	return reverse.UpsertModelProvider(agentDir, TextProviderID, map[string]any{
		"baseUrl": baseURL,
		"api":     "openai-completions",
		"apiKey":  apiKey,
		"compat": map[string]any{
			"supportsDeveloperRole":   false,
			"supportsReasoningEffort": false,
		},
		"models": []map[string]any{{
			"id":            model,
			"name":          "玄宇文本",
			"reasoning":     false,
			"input":         []string{"text"},
			"contextWindow": 131072,
			"maxTokens":     8192,
		}},
	})
}
