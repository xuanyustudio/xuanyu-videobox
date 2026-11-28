package webui

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/narratoai/narrato-go/internal/config"
	"github.com/narratoai/narrato-go/internal/drama"
)

func TestDramaStateOmitsSecrets(t *testing.T) {
	s := &server{
		cfg:       config.Default(),
		dramaRoot: t.TempDir(),
		drama:     &dramaHub{status: "尚未打开短剧会话"},
	}
	s.cfg.LLM.APIKey = "sk-test-secret"
	s.cfg.LLM.BaseURL = "https://relay.example/v1"
	s.cfg.Replicate.APIKey = "sk-vision-secret"
	req := httptest.NewRequest(http.MethodGet, "/api/drama/state", nil)
	rr := httptest.NewRecorder()
	s.handleDramaState(rr, req)
	if rr.Code != http.StatusOK {
		t.Fatalf("status %d %s", rr.Code, rr.Body.String())
	}
	body := rr.Body.String()
	if strings.Contains(body, "sk-test-secret") || strings.Contains(body, "sk-vision-secret") {
		t.Fatal(body)
	}
	if !strings.Contains(body, "work_root") || !strings.Contains(body, "messages") {
		t.Fatal(body)
	}
}

func TestDramaSendWithoutSession(t *testing.T) {
	s := &server{
		cfg:       config.Default(),
		dramaRoot: t.TempDir(),
		drama:     &dramaHub{},
	}
	req := httptest.NewRequest(http.MethodPost, "/api/drama/send", strings.NewReader(`{"stage":"novel-outline"}`))
	rr := httptest.NewRecorder()
	s.handleDramaSend(rr, req)
	if rr.Code != http.StatusBadRequest {
		t.Fatalf("status %d", rr.Code)
	}
	if !strings.Contains(rr.Body.String(), "工程") {
		t.Fatal(rr.Body.String())
	}
}

func TestDramaImportWithoutLiveSession(t *testing.T) {
	root := t.TempDir()
	proj, err := drama.CreateProject(root, "渡口")
	if err != nil {
		t.Fatal(err)
	}
	novel := filepath.Join(t.TempDir(), "story.txt")
	if err := os.WriteFile(novel, []byte("第一章"), 0o644); err != nil {
		t.Fatal(err)
	}
	body := `{"path":` + strconv.Quote(novel) + `}`
	s := &server{
		cfg:       config.Default(),
		dramaRoot: root,
		drama:     &dramaHub{has: true, proj: proj, status: "Pi 启动失败，退出码 1。"},
	}
	req := httptest.NewRequest(http.MethodPost, "/api/drama/import", strings.NewReader(body))
	rr := httptest.NewRecorder()
	s.handleDramaImport(rr, req)
	if rr.Code != http.StatusOK {
		t.Fatalf("status %d %s", rr.Code, rr.Body.String())
	}
	loaded, err := drama.LoadProject(proj.Dir)
	if err != nil || loaded.Novel == "" {
		t.Fatalf("novel not saved: %+v %v", loaded, err)
	}
	if _, err := os.Stat(filepath.Join(proj.Dir, loaded.Novel)); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(rr.Body.String(), "sk-") {
		t.Fatal(rr.Body.String())
	}

	closed := &server{
		cfg:       config.Default(),
		dramaRoot: root,
		drama:     &dramaHub{},
	}
	req = httptest.NewRequest(http.MethodPost, "/api/drama/import", strings.NewReader(body))
	rr = httptest.NewRecorder()
	closed.handleDramaImport(rr, req)
	if rr.Code != http.StatusBadRequest || !strings.Contains(rr.Body.String(), "放入小说") {
		t.Fatalf("status %d %s", rr.Code, rr.Body.String())
	}
}
