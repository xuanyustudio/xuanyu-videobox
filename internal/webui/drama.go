package webui

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/narratoai/narrato-go/internal/drama"
	"github.com/narratoai/narrato-go/internal/reverse"
)

type dramaHub struct {
	mu         sync.Mutex
	sess       *drama.Session
	proj       drama.Project
	has        bool
	status     string
	installing bool
	opening    bool
	deps       drama.DepStatus
	depsAt     time.Time
}

func newDramaHub() *dramaHub {
	h := &dramaHub{status: "尚未打开短剧会话"}
	go h.refreshDeps()
	return h
}

func (h *dramaHub) refreshDeps() {
	pi := reverse.Probe(context.Background())
	rep := drama.ProbeDeps(context.Background(), reverse.DataDir(), pi.Message, pi.Installed)
	h.mu.Lock()
	h.deps = rep
	h.depsAt = time.Now()
	h.mu.Unlock()
}

func (s *server) dramaWorkRoot() string {
	if s.dramaRoot != "" {
		return s.dramaRoot
	}
	return drama.DefaultWorkRoot()
}

func (s *server) hub() *dramaHub {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.drama == nil {
		s.drama = newDramaHub()
	}
	return s.drama
}

func (s *server) handleDramaState(w http.ResponseWriter, r *http.Request) {
	h := s.hub()
	h.mu.Lock()
	deps := h.deps
	status := h.status
	installing := h.installing
	opening := h.opening
	sess := h.sess
	proj := h.proj
	has := h.has
	h.mu.Unlock()

	var messages []drama.Message
	connected := sess != nil
	busy := installing || opening
	if sess != nil {
		snap := sess.Snapshot()
		messages = snap.Messages
		if snap.Busy {
			busy = true
		}
		if snap.Status != "" {
			status = snap.Status
		}
		if snap.Closed {
			connected = false
		}
	}
	if messages == nil {
		messages = []drama.Message{}
	}
	list, _ := drama.ListProjects(s.dramaWorkRoot())
	projects := make([]map[string]string, 0, len(list))
	for _, p := range list {
		projects = append(projects, map[string]string{
			"name": p.Name,
			"slug": p.Slug,
			"dir":  p.Dir,
		})
	}
	var current map[string]string
	if has {
		current = map[string]string{"name": proj.Name, "slug": proj.Slug, "dir": proj.Dir}
	}
	writeJSON(w, map[string]any{
		"deps":       deps.Lines(),
		"problems":   deps.HasProblems(),
		"projects":   projects,
		"project":    current,
		"connected":  connected,
		"busy":       busy,
		"status":     status,
		"messages":   messages,
		"work_root":  s.dramaWorkRoot(),
		"installing": installing,
	})
}

func (s *server) handleDramaInstall(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "POST only", 405)
		return
	}
	h := s.hub()
	h.mu.Lock()
	if h.installing {
		h.mu.Unlock()
		http.Error(w, "正在安装技能", 409)
		return
	}
	h.installing = true
	h.status = "正在安装短剧技能…"
	h.mu.Unlock()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
		defer cancel()
		err := drama.Install(ctx, drama.InstallOptions{
			AgentDir: reverse.DataDir(),
			Force:    true,
			Log: func(msg string) {
				h.mu.Lock()
				h.status = msg
				h.mu.Unlock()
			},
		})
		h.mu.Lock()
		h.installing = false
		if err != nil {
			h.status = err.Error()
		} else {
			h.status = "短剧技能已安装。视频逆向的技能没有被覆盖。"
		}
		h.mu.Unlock()
		h.refreshDeps()
	}()
	writeJSON(w, map[string]string{"ok": "1"})
}

func (s *server) handleDramaOpen(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "POST only", 405)
		return
	}
	var body struct {
		Name   string `json:"name"`
		Slug   string `json:"slug"`
		Create bool   `json:"create"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		http.Error(w, err.Error(), 400)
		return
	}
	s.mu.Lock()
	cfg := s.cfg
	s.mu.Unlock()
	if _, _, _, err := drama.TextModel(cfg); err != nil {
		http.Error(w, err.Error(), 400)
		return
	}
	h := s.hub()
	h.mu.Lock()
	if h.opening {
		h.mu.Unlock()
		http.Error(w, "正在打开会话", 409)
		return
	}
	h.opening = true
	h.status = "正在打开短剧会话…"
	h.mu.Unlock()

	go func() {
		var proj drama.Project
		fail := func(msg string) {
			h.mu.Lock()
			h.opening = false
			if proj.Dir != "" {
				h.proj = proj
				h.has = true
				h.status = msg + "\n工程目录已保留，可以先放入小说。"
			} else {
				h.status = msg
			}
			h.mu.Unlock()
		}
		root := s.dramaWorkRoot()
		var err error
		if body.Create {
			proj, err = drama.CreateProject(root, body.Name)
		} else {
			list, listErr := drama.ListProjects(root)
			if listErr != nil {
				fail(listErr.Error())
				return
			}
			for _, p := range list {
				if p.Slug == body.Slug || p.Label() == body.Slug || p.Name == body.Name {
					proj = p
					break
				}
			}
			if proj.Dir == "" {
				fail("没有找到这个工程")
				return
			}
		}
		if err != nil {
			fail(err.Error())
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
		defer cancel()
		pi := reverse.Probe(ctx)
		if !pi.Installed {
			if err := reverse.Install(ctx, func(msg string) {
				h.mu.Lock()
				h.status = msg
				h.mu.Unlock()
			}); err != nil {
				fail("安装 Pi 失败：" + err.Error())
				return
			}
		}
		if !drama.SkillsReady(reverse.DataDir()) {
			if err := drama.Install(ctx, drama.InstallOptions{
				AgentDir: reverse.DataDir(),
				Log: func(msg string) {
					h.mu.Lock()
					h.status = msg
					h.mu.Unlock()
				},
			}); err != nil {
				fail(err.Error())
				return
			}
		}
		bctx, bcancel := context.WithTimeout(context.Background(), 40*time.Second)
		defer bcancel()
		next, err := drama.Open(bctx, drama.OpenOptions{Config: cfg, Project: proj, AgentDir: reverse.DataDir()})
		if err != nil {
			fail(err.Error())
			h.refreshDeps()
			return
		}
		h.mu.Lock()
		old := h.sess
		h.sess = nil
		h.mu.Unlock()
		if old != nil {
			old.Close()
		}
		h.mu.Lock()
		h.sess = next
		h.proj = proj
		h.has = true
		h.opening = false
		h.status = "已打开「" + proj.Name + "」"
		h.mu.Unlock()
		h.refreshDeps()
	}()
	writeJSON(w, map[string]string{"ok": "1"})
}

func (s *server) handleDramaSend(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "POST only", 405)
		return
	}
	var body struct {
		Text  string `json:"text"`
		Stage string `json:"stage"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		http.Error(w, err.Error(), 400)
		return
	}
	text := strings.TrimSpace(body.Text)
	if stage := strings.TrimSpace(body.Stage); stage != "" {
		cmd, err := drama.StageCommand(stage, text)
		if err != nil {
			http.Error(w, err.Error(), 400)
			return
		}
		text = cmd
	}
	h := s.hub()
	h.mu.Lock()
	sess := h.sess
	h.mu.Unlock()
	if sess == nil {
		http.Error(w, "请先新建或打开一个短剧工程", 400)
		return
	}
	if err := sess.Send(text); err != nil {
		http.Error(w, err.Error(), 400)
		return
	}
	writeJSON(w, map[string]string{"ok": "1"})
}

func (s *server) handleDramaStop(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "POST only", 405)
		return
	}
	h := s.hub()
	h.mu.Lock()
	sess := h.sess
	h.mu.Unlock()
	if sess == nil {
		writeJSON(w, map[string]string{"ok": "1"})
		return
	}
	if err := sess.Abort(); err != nil {
		http.Error(w, err.Error(), 400)
		return
	}
	writeJSON(w, map[string]string{"ok": "1"})
}

func (s *server) handleDramaImport(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "POST only", 405)
		return
	}
	var body struct {
		Path string `json:"path"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		http.Error(w, err.Error(), 400)
		return
	}
	h := s.hub()
	h.mu.Lock()
	if !h.has {
		h.mu.Unlock()
		http.Error(w, "请先新建或打开工程，再放入小说", 400)
		return
	}
	proj := h.proj
	sess := h.sess
	h.mu.Unlock()
	if err := drama.ImportNovel(&proj, body.Path); err != nil {
		http.Error(w, err.Error(), 400)
		return
	}
	h.mu.Lock()
	h.proj = proj
	h.status = "已放入 " + proj.Novel
	h.mu.Unlock()
	if sess != nil {
		_ = sess.Send("小说原文已放在工程目录的 " + proj.Novel + "。请阅读该文件，不要要求把全文贴进对话。")
	}
	writeJSON(w, map[string]string{"ok": "1", "novel": proj.Novel})
}

func (s *server) handleDramaClose(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "POST only", 405)
		return
	}
	h := s.hub()
	h.mu.Lock()
	old := h.sess
	h.sess = nil
	h.status = "会话已关闭，工程还在"
	h.mu.Unlock()
	if old != nil {
		old.Close()
	}
	writeJSON(w, map[string]string{"ok": "1"})
}
