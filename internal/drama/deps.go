package drama

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"
)

// DepStatus is what the page shows before a conversation starts.
type DepStatus struct {
	Ready    []string
	Problems []string
}

// Lines is the Chinese text for the status area. Problems come first.
func (d DepStatus) Lines() []string {
	if len(d.Problems) == 0 {
		return d.Ready
	}
	return append(append([]string{}, d.Problems...), d.Ready...)
}

func (d DepStatus) HasProblems() bool { return len(d.Problems) > 0 }

// ProbeDeps checks Node, Git Bash, and whether the stage skills are installed.
// piMessage is the existing Pi probe text. Missing tools are reported in Chinese
// and never treated as a silent success.
func ProbeDeps(ctx context.Context, agentDir, piMessage string, piInstalled bool) DepStatus {
	if ctx == nil {
		ctx = context.Background()
	}
	nodeVer, nodeOK := probeNode(ctx)
	return assessDeps(runtime.GOOS, piInstalled, piMessage, nodeOK, nodeVer, findBash(), SkillsReady(agentDir))
}

func assessDeps(goos string, piInstalled bool, piMessage string, nodeOK bool, nodeVer, bashPath string, skillsReady bool) DepStatus {
	var d DepStatus
	if piInstalled {
		if strings.TrimSpace(piMessage) == "" {
			piMessage = "Pi Agent 已就绪"
		}
		d.Ready = append(d.Ready, piMessage)
	} else {
		msg := strings.TrimSpace(piMessage)
		if msg == "" {
			msg = "尚未安装 Pi Agent。点「安装 Pi」会装到当前用户目录，不需要管理员权限。需要本机已有 Node.js。"
		}
		d.Problems = append(d.Problems, msg)
	}
	if nodeOK {
		d.Ready = append(d.Ready, "Node "+nodeVer+" 已就绪，技能校验脚本只使用标准库")
	} else if nodeVer != "" {
		d.Problems = append(d.Problems, "当前 Node 是 "+nodeVer+"，短剧技能需要 Node.js 18 或更高版本。请从 https://nodejs.org 安装，装到当前用户即可，不需要管理员权限，也不需要 npm install。")
	} else {
		d.Problems = append(d.Problems, "未找到 Node.js。短剧技能的校验脚本需要 Node.js 18 或更高版本。请从 https://nodejs.org 安装，装到当前用户即可，不需要管理员权限，也不需要 npm install。")
	}
	if bashPath != "" {
		d.Ready = append(d.Ready, "命令行环境："+bashPath)
	} else if goos == "windows" {
		d.Problems = append(d.Problems, "未找到 Git Bash。Pi 在 Windows 上要通过 Git Bash 运行技能里的 node 校验脚本。请安装 Git for Windows（https://git-scm.com/download/win），安装时保留 Git Bash，可以装到当前用户目录，完成后重启本程序。")
	} else {
		d.Problems = append(d.Problems, "未找到 bash。技能校验脚本需要在 bash 里调用 node。请先安装 bash 后再开始。")
	}
	if skillsReady {
		d.Ready = append(d.Ready, "已安装 "+strconv.Itoa(len(Stages()))+" 个短剧技能（含脚本绝对路径）")
	} else {
		d.Problems = append(d.Problems, "短剧技能还没装进 Pi 的 skills 目录。点「安装技能」会下载 shuohao-skills 到本机用户目录（Narrato\\pi-agent\\skills），不需要管理员权限。若访问 GitHub 不便，把仓库放到本机后设置环境变量 NARRATO_SHUOHAO_SRC 再安装。")
	}
	return d
}

func probeNode(ctx context.Context) (version string, ok bool) {
	cctx, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	cmd := exec.CommandContext(cctx, "node", "--version")
	hideWindow(cmd)
	out, err := cmd.Output()
	if err != nil {
		return "", false
	}
	version = strings.TrimSpace(string(out))
	return version, nodeMajor(version) >= 18
}

func nodeMajor(version string) int {
	version = strings.TrimSpace(strings.TrimPrefix(version, "v"))
	if version == "" {
		return 0
	}
	head := version
	if i := strings.IndexByte(head, '.'); i >= 0 {
		head = head[:i]
	}
	n, err := strconv.Atoi(head)
	if err != nil {
		return 0
	}
	return n
}

// findBash locates a bash executable. On Windows this is usually Git Bash, which may not be on PATH.
func findBash() string {
	if p, err := exec.LookPath("bash"); err == nil {
		return p
	}
	if runtime.GOOS == "windows" {
		if p, err := exec.LookPath("bash.exe"); err == nil {
			return p
		}
	}
	for _, c := range bashCandidates() {
		if st, err := os.Stat(c); err == nil && !st.IsDir() {
			return c
		}
	}
	return ""
}

func bashCandidates() []string {
	if runtime.GOOS != "windows" {
		return nil
	}
	var out []string
	add := func(p string) {
		if p != "" {
			out = append(out, p)
		}
	}
	if git, err := exec.LookPath("git"); err == nil {
		add(filepath.Join(filepath.Dir(git), "..", "bin", "bash.exe"))
		add(filepath.Join(filepath.Dir(git), "..", "usr", "bin", "bash.exe"))
	}
	if pf := os.Getenv("ProgramFiles"); pf != "" {
		add(filepath.Join(pf, "Git", "bin", "bash.exe"))
	}
	if pf := os.Getenv("ProgramFiles(x86)"); pf != "" {
		add(filepath.Join(pf, "Git", "bin", "bash.exe"))
	}
	if la := os.Getenv("LOCALAPPDATA"); la != "" {
		add(filepath.Join(la, "Programs", "Git", "bin", "bash.exe"))
	}
	add(`C:\Program Files\Git\bin\bash.exe`)
	return out
}

// pathWithBash prepends the Git Bash directory so Pi's bash tool can find it.
func pathWithBash(env []string) []string {
	bash := findBash()
	if bash == "" {
		return env
	}
	dir := filepath.Dir(bash)
	// Git\usr\bin\bash.exe still needs Git\bin and Git\usr\bin on PATH for a usable shell.
	gitRoot := filepath.Dir(dir)
	prefix := strings.Join([]string{
		filepath.Join(gitRoot, "bin"),
		filepath.Join(gitRoot, "usr", "bin"),
		dir,
	}, string(os.PathListSeparator))
	found := false
	for i, e := range env {
		if strings.HasPrefix(strings.ToUpper(e), "PATH=") {
			env[i] = e[:5] + prefix + string(os.PathListSeparator) + e[5:]
			found = true
			break
		}
	}
	if !found {
		env = append(env, "PATH="+prefix)
	}
	return env
}
