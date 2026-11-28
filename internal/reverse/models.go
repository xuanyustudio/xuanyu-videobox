package reverse

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sync"
)

var modelsMu sync.Mutex

// UpsertModelProvider writes one provider into the Pi models.json under agentDir.
// Other providers and top-level fields are left in place so 视频逆向 and 短剧 Agent
// can share the agent directory without wiping each other's model settings.
func UpsertModelProvider(agentDir, id string, provider map[string]any) error {
	if agentDir == "" || id == "" || provider == nil {
		return errors.New("模型配置不完整")
	}
	modelsMu.Lock()
	defer modelsMu.Unlock()
	if err := os.MkdirAll(agentDir, 0o755); err != nil {
		return err
	}
	path := filepath.Join(agentDir, "models.json")
	doc := map[string]any{}
	if b, err := os.ReadFile(path); err == nil && len(bytes.TrimSpace(b)) > 0 {
		if err := json.Unmarshal(b, &doc); err != nil || doc == nil {
			doc = map[string]any{}
		}
	}
	providers, _ := doc["providers"].(map[string]any)
	if providers == nil {
		providers = map[string]any{}
	}
	providers[id] = provider
	doc["providers"] = providers
	raw, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, append(raw, '\n'), 0o600)
}
