package drama

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCreateAndResumeProject(t *testing.T) {
	root := t.TempDir()
	p, err := CreateProject(root, "渡口/第一部")
	if err != nil {
		t.Fatal(err)
	}
	if strings.HasPrefix(filepath.Base(p.Dir), "reverse_") {
		t.Fatal(p.Dir)
	}
	if filepath.Base(p.Dir) != "渡口-第一部" {
		t.Fatalf("slug dir = %s", p.Dir)
	}
	for _, sub := range stageDirs {
		if _, err := os.Stat(filepath.Join(p.Dir, sub)); err != nil {
			t.Fatal(sub, err)
		}
	}
	again, err := CreateProject(root, "渡口/第一部")
	if err != nil {
		t.Fatal(err)
	}
	if again.Dir == p.Dir {
		t.Fatal("expected a second directory")
	}
	novel := filepath.Join(t.TempDir(), "book.txt")
	if err := os.WriteFile(novel, []byte("第一章\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := ImportNovel(&p, novel); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(p.NovelPath())
	if err != nil || string(b) != "第一章\n" {
		t.Fatalf("novel = %q %v", b, err)
	}
	list, err := ListProjects(root)
	if err != nil || len(list) != 2 {
		t.Fatalf("list %v %v", list, err)
	}
	loaded, err := LoadProject(p.Dir)
	if err != nil || loaded.Novel != "novel.txt" || loaded.Dir != p.Dir {
		t.Fatalf("%+v %v", loaded, err)
	}
}

func TestSystemPromptSeparatesReverseAndVideo(t *testing.T) {
	p := Project{Name: "渡口", Dir: filepath.Join(t.TempDir(), "drama", "渡口"), Novel: "novel.txt"}
	text := SystemPrompt(p, filepath.Join(t.TempDir(), "pi-agent"))
	if !strings.Contains(text, "不是") && !strings.Contains(text, "不要生成视频成片") {
		t.Fatal("missing not-a-finished-video guidance")
	}
	if !strings.Contains(text, "投产包") || !strings.Contains(text, "reverse_") {
		t.Fatal(text)
	}
	if strings.Contains(text, "sk-") || strings.Contains(text, "apiKey") {
		t.Fatal("prompt mentions a key")
	}
	if !strings.Contains(text, "novel-outline") || !strings.Contains(text, "/skill:novel-storyboard") {
		t.Fatal(text)
	}
}
