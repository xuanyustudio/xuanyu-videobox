package drama

import (
	"archive/zip"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeSkillFixture(t *testing.T, root string) {
	t.Helper()
	for _, st := range Stages() {
		dir := filepath.Join(root, "skills", st.ID)
		if err := os.MkdirAll(filepath.Join(dir, "scripts"), 0o755); err != nil {
			t.Fatal(err)
		}
		body := "---\nname: " + st.ID + "\n---\n\nnode {baseDir}/scripts/run.mjs\n"
		if err := os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "scripts", "run.mjs"), []byte("console.log(1)\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func TestInstallPatchesBaseDirAndKeepsVideoReverse(t *testing.T) {
	src := t.TempDir()
	writeSkillFixture(t, src)
	agent := t.TempDir()
	reverseSkill := filepath.Join(agent, "skills", "video-reverse", "SKILL.md")
	if err := os.MkdirAll(filepath.Dir(reverseSkill), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(reverseSkill, []byte("KEEP-REVERSE"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := Install(context.Background(), InstallOptions{AgentDir: agent, SourceDir: src}); err != nil {
		t.Fatal(err)
	}
	if !SkillsReady(agent) {
		t.Fatal("skills not ready")
	}
	got, err := os.ReadFile(reverseSkill)
	if err != nil || string(got) != "KEEP-REVERSE" {
		t.Fatalf("video-reverse changed: %q %v", got, err)
	}
	outline := filepath.Join(agent, "skills", "novel-outline", "SKILL.md")
	text, err := os.ReadFile(outline)
	if err != nil {
		t.Fatal(err)
	}
	abs := slashPath(filepath.Join(agent, "skills", "novel-outline"))
	if strings.Contains(string(text), baseDirToken) {
		t.Fatalf("placeholder left in skill:\n%s", text)
	}
	if !strings.Contains(string(text), abs+"/scripts/run.mjs") {
		t.Fatalf("absolute script path missing:\n%s", text)
	}
	if !strings.Contains(string(text), baseMarker) {
		t.Fatalf("base marker missing:\n%s", text)
	}
	srcText, err := os.ReadFile(filepath.Join(src, "skills", "novel-outline", "SKILL.md"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(srcText), baseDirToken) {
		t.Fatal("source skill was patched in place")
	}
	dirs := SkillDirs(agent)
	if len(dirs) != len(Stages()) {
		t.Fatalf("skill dirs = %d", len(dirs))
	}
	for _, dir := range dirs {
		if strings.Contains(filepath.Base(dir), "video-reverse") {
			t.Fatal(dir)
		}
	}
	if err := Install(context.Background(), InstallOptions{AgentDir: agent, SourceDir: src}); err != nil {
		t.Fatal(err)
	}
}

func TestPatchQuotesSpacedPath(t *testing.T) {
	abs := "C:/Users/A B/skills/novel-outline"
	in := "---\nname: novel-outline\n---\n\nnode {baseDir}/scripts/run.mjs\n"
	out, changed := patchSkillText(in, abs, true)
	if !changed {
		t.Fatal("expected change")
	}
	if !strings.Contains(out, `node "C:/Users/A B/skills/novel-outline/scripts/run.mjs"`) {
		t.Fatalf("quoted command missing:\n%s", out)
	}
}

func TestExtractZipRejectsSlip(t *testing.T) {
	dir := t.TempDir()
	zipPath := filepath.Join(dir, "bad.zip")
	f, err := os.Create(zipPath)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(f)
	w, err := zw.Create("../evil.txt")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write([]byte("nope")); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	err = extractZip(zipPath, filepath.Join(dir, "out"))
	if err == nil || !strings.Contains(err.Error(), "非法路径") {
		t.Fatalf("err = %v", err)
	}
}

func TestStageCommand(t *testing.T) {
	got, err := StageCommand("novel-outline", "")
	if err != nil || !strings.HasPrefix(got, "/skill:novel-outline ") {
		t.Fatalf("%q %v", got, err)
	}
	if !strings.Contains(got, "不要生成视频成片") {
		t.Fatal(got)
	}
	got, err = StageCommand("character-refs", "林晚")
	if err != nil || got != "/skill:character-refs 林晚" {
		t.Fatalf("%q %v", got, err)
	}
	if _, err := StageCommand("nope", ""); err == nil {
		t.Fatal("expected error")
	}
}
