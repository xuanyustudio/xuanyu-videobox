package drama

import (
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
}
