package drama

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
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
	if bashPath != "" && !isWindowsBashLauncher(bashPath) {
		d.Ready = append(d.Ready, "命令行环境："+bashPath)
	} else if goos == "windows" {
		d.Problems = append(d.Problems, "未找到 Git Bash。Pi 在 Windows 上要通过 Git Bash 运行技能里的 node 校验脚本。Windows 自带的 System32\\bash.exe（以及 Sysnative 下的同名文件）是 WSL 启动器，不能当作已经就绪的命令行环境。请安装 Git for Windows（https://git-scm.com/download/win），安装时保留 Git Bash；已安装 UGit 时，确认它自带的 git\\bin\\bash.exe 还在。可以装到当前用户目录，完成后重启本程序。")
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

// findBash locates a bash executable. On Windows this is Git Bash.
// C:\Windows\System32\bash.exe is the WSL launcher and is not accepted, even when LookPath finds it first.
func findBash() string {
	git := ""
	if p, err := exec.LookPath("git"); err == nil {
		git = p
	}
	return selectBash(runtime.GOOS, func(name string) string {
		p, err := exec.LookPath(name)
		if err != nil {
			return ""
		}
		return p
	}, bashCandidates(git), func(p string) bool {
		st, err := os.Stat(p)
		return err == nil && !st.IsDir()
	})
}

func selectBash(goos string, look func(string) string, candidates []string, exists func(string) bool) string {
	if exists == nil {
		exists = func(string) bool { return true }
	}
	consider := func(p string) string {
		p = strings.TrimSpace(p)
		if p == "" || !exists(p) {
			return ""
		}
		if goos == "windows" && isWindowsBashLauncher(p) {
			return ""
		}
		return p
	}
	if goos == "windows" {
		for _, c := range candidates {
			if p := consider(c); p != "" {
				return p
			}
		}
		if look != nil {
			for _, name := range []string{"bash", "bash.exe"} {
				if p := consider(look(name)); p != "" {
					return p
				}
			}
		}
		return ""
	}
	if look == nil {
		return ""
	}
	return consider(look("bash"))
}

// isWindowsBashLauncher reports the Microsoft WSL bash launcher.
// System32 is the real location; Sysnative is the alias a 32-bit process uses to see it.
func isWindowsBashLauncher(p string) bool {
	p = strings.ToLower(strings.TrimSpace(p))
	p = strings.ReplaceAll(p, "/", `\`)
	if !(strings.HasSuffix(p, `\bash.exe`) || strings.HasSuffix(p, `\bash`)) {
		return false
	}
	dir := p
	if i := strings.LastIndex(dir, `\`); i >= 0 {
		dir = dir[:i]
	}
	return strings.HasSuffix(dir, `\system32`) || strings.HasSuffix(dir, `\sysnative`)
}

func bashCandidates(gitExe string) []string {
	if runtime.GOOS != "windows" {
		return nil
	}
	return windowsBashCandidates(os.Getenv("ProgramFiles"), os.Getenv("ProgramFiles(x86)"), os.Getenv("LOCALAPPDATA"), gitExe)
}

func windowsBashCandidates(programFiles, programFilesX86, localAppData, gitExe string) []string {
	var out []string
	add := func(p string) {
		if strings.TrimSpace(p) != "" {
			out = append(out, p)
		}
	}
	if gitExe != "" {
		dir := filepath.Dir(gitExe)
		add(filepath.Clean(filepath.Join(dir, "..", "bin", "bash.exe")))
		add(filepath.Clean(filepath.Join(dir, "..", "usr", "bin", "bash.exe")))
		add(filepath.Join(dir, "bash.exe"))
	}
	if programFiles != "" {
		add(filepath.Join(programFiles, "Git", "bin", "bash.exe"))
		add(filepath.Join(programFiles, "Git", "usr", "bin", "bash.exe"))
	}
	if programFilesX86 != "" {
		add(filepath.Join(programFilesX86, "Git", "bin", "bash.exe"))
	}
	if localAppData != "" {
		add(filepath.Join(localAppData, "Programs", "Git", "bin", "bash.exe"))
		matches, _ := filepath.Glob(filepath.Join(localAppData, "UGit", "app-*", "resources", "app", "git", "bin", "bash.exe"))
		sort.SliceStable(matches, func(i, j int) bool {
			return appVersionNewer(matches[i], matches[j])
		})
		for _, m := range matches {
			add(m)
		}
	}
	add(`C:\Program Files\Git\bin\bash.exe`)
	return out
}

func appVersionNewer(a, b string) bool {
	am, an, ap, aok := appVersion(a)
	bm, bn, bp, bok := appVersion(b)
	if aok && bok {
		if am != bm {
			return am > bm
		}
		if an != bn {
			return an > bn
		}
		return ap > bp
	}
	if aok != bok {
		return aok
	}
	return a > b
}

func appVersion(p string) (major, minor, patch int, ok bool) {
	s := filepath.ToSlash(p)
	i := strings.Index(s, "/app-")
	if i < 0 {
		return 0, 0, 0, false
	}
	s = s[i+len("/app-"):]
	if j := strings.IndexByte(s, '/'); j >= 0 {
		s = s[:j]
	}
	parts := strings.Split(s, ".")
	nums := []int{0, 0, 0}
	for n := 0; n < len(parts) && n < 3; n++ {
		v, err := strconv.Atoi(parts[n])
		if err != nil {
			return 0, 0, 0, false
		}
		nums[n] = v
	}
	if len(parts) == 0 {
		return 0, 0, 0, false
	}
	return nums[0], nums[1], nums[2], true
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
