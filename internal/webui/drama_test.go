package webui

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/narratoai/narrato-go/internal/config"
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
