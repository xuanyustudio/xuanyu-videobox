package drama

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestNodeMajor(t *testing.T) {
	if nodeMajor("v18.20.0") != 18 || nodeMajor("v22.1.0") != 22 || nodeMajor("v16.0.0") != 16 {
		t.Fatal(nodeMajor("v18.20.0"), nodeMajor("v22.1.0"), nodeMajor("v16.0.0"))
	}
	if nodeMajor("nope") != 0 {
		t.Fatal(nodeMajor("nope"))
	}
}

func TestAssessDepsChineseInstallHints(t *testing.T) {
	bad := assessDeps("windows", false, "", false, "", "", false)
	text := strings.Join(bad.Lines(), "\n")
	for _, want := range []string{"Node.js", "Git Bash", "git-scm.com", "管理员", "短剧技能", "NARRATO_SHUOHAO_SRC"} {
		if !strings.Contains(text, want) {
			t.Fatalf("missing %q in:\n%s", want, text)
		}
	}
	if !bad.HasProblems() {
		t.Fatal("expected problems")
	}
	good := assessDeps("windows", true, "Pi Agent 1.2.3", true, "v22.0.0", `C:\Program Files\Git\bin\bash.exe`, true)
	if good.HasProblems() {
		t.Fatal(good.Lines())
	}
	joined := strings.Join(good.Lines(), "\n")
	if !strings.Contains(joined, "v22.0.0") || !strings.Contains(joined, "7") {
		t.Fatal(joined)
	}
	if !strings.Contains(joined, "命令行环境：") {
		t.Fatal(joined)
	}
}

func TestSystem32BashIsNotReady(t *testing.T) {
	d := assessDeps("windows", true, "Pi Agent 0.74.2", true, "v22.0.0", `C:\Windows\System32\bash.exe`, true)
	if !d.HasProblems() {
		t.Fatal(d.Lines())
	}
	text := strings.Join(d.Lines(), "\n")
	if strings.Contains(text, "命令行环境：") {
		t.Fatal(text)
	}
	for _, want := range []string{"System32", "Git Bash", "WSL"} {
		if !strings.Contains(text, want) {
			t.Fatalf("missing %q in %s", want, text)
		}
	}
	sysnative := assessDeps("windows", true, "Pi Agent 0.74.2", true, "v22.0.0", `C:\Windows\Sysnative\bash.exe`, true)
	if !sysnative.HasProblems() || strings.Contains(strings.Join(sysnative.Lines(), "\n"), "命令行环境：") {
		t.Fatal(sysnative.Lines())
	}
	ugit := `C:\Users\admin\AppData\Local\UGit\app-5.55.1\resources\app\git\bin\bash.exe`
	good := assessDeps("windows", true, "Pi Agent 0.74.2", true, "v22.0.0", ugit, true)
	if good.HasProblems() {
		t.Fatal(good.Lines())
	}
	if !strings.Contains(strings.Join(good.Lines(), "\n"), "命令行环境："+ugit) {
		t.Fatal(good.Lines())
	}
}

func TestSelectBashSkipsWSLLauncher(t *testing.T) {
	sys := `C:\Windows\System32\bash.exe`
	ugit := `C:\Users\admin\AppData\Local\UGit\app-5.55.1\resources\app\git\bin\bash.exe`
	if !isWindowsBashLauncher(sys) || !isWindowsBashLauncher(`C:\Windows\Sysnative\bash.exe`) || !isWindowsBashLauncher(`C:/Windows/System32/bash.exe`) {
		t.Fatal("launcher not detected")
	}
	if isWindowsBashLauncher(ugit) || isWindowsBashLauncher(`C:\Program Files\Git\bin\bash.exe`) {
		t.Fatal("git bash flagged as launcher")
	}
	exists := map[string]bool{sys: true, ugit: true}
	got := selectBash("windows", func(string) string { return sys }, []string{ugit}, func(p string) bool { return exists[p] })
	if got != ugit {
		t.Fatal(got)
	}
	got = selectBash("windows", func(string) string { return sys }, nil, func(p string) bool { return p == sys })
	if got != "" {
		t.Fatalf("launcher treated as ready: %s", got)
	}
	got = selectBash("linux", func(string) string { return "/usr/bin/bash" }, nil, nil)
	if got != "/usr/bin/bash" {
		t.Fatal(got)
	}
}

func TestUGit5560BashBeatsSystem32(t *testing.T) {
	root := t.TempDir()
	bash := filepath.Join(root, "UGit", "app-5.56.0", "resources", "app", "git", "bin", "bash.exe")
	if err := os.MkdirAll(filepath.Dir(bash), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(bash, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	cands := windowsBashCandidates("", "", root, "")
	sys := `C:\Windows\System32\bash.exe`
	got := selectBash("windows", func(string) string { return sys }, cands, func(p string) bool {
		if isWindowsBashLauncher(p) {
			return true
		}
		st, err := os.Stat(p)
		return err == nil && !st.IsDir()
	})
	if got != bash {
		t.Fatalf("got %q want %q candidates %v", got, bash, cands)
	}
	git := filepath.Join("C:", "Users", "admin", "AppData", "Local", "UGit", "app-5.56.0", "resources", "app", "git", "cmd", "git.exe")
	derived := windowsBashCandidates("", "", "", git)
	want := filepath.Clean(filepath.Join(filepath.Dir(git), "..", "bin", "bash.exe"))
	if len(derived) == 0 || derived[0] != want || !strings.Contains(filepath.ToSlash(want), "UGit/app-5.56.0/resources/app/git/bin/bash.exe") {
		t.Fatalf("derived %v want %s", derived, want)
	}
}

func TestWindowsBashFromGitOnPath(t *testing.T) {
	git := filepath.Join("C:", "Users", "admin", "AppData", "Local", "UGit", "app-5.55.1", "resources", "app", "git", "cmd", "git.exe")
	cands := windowsBashCandidates("", "", "", git)
	want := filepath.Clean(filepath.Join(filepath.Dir(git), "..", "bin", "bash.exe"))
	if len(cands) == 0 || cands[0] != want {
		t.Fatalf("got %v want first %s", cands, want)
	}
	if !strings.Contains(want, filepath.Join("git", "bin", "bash.exe")) {
		t.Fatal(want)
	}
}

func TestUGitBashCandidatesPreferNewer(t *testing.T) {
	root := t.TempDir()
	older := filepath.Join(root, "UGit", "app-5.9.0", "resources", "app", "git", "bin", "bash.exe")
	newer := filepath.Join(root, "UGit", "app-5.55.1", "resources", "app", "git", "bin", "bash.exe")
	for _, p := range []string{older, newer} {
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	cands := windowsBashCandidates("", "", root, "")
	ni, oi := -1, -1
	for i, c := range cands {
		if c == newer {
			ni = i
		}
		if c == older {
			oi = i
		}
	}
	if ni < 0 || oi < 0 || ni > oi {
		t.Fatalf("newer %d older %d in %v", ni, oi, cands)
	}
}
