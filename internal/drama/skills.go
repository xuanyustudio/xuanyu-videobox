package drama

import (
	"archive/zip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"strings"
	"time"
)

const (
	shuohaoRepo = "https://github.com/eternityspring/shuohao-skills.git"
	shuohaoZip  = "https://codeload.github.com/eternityspring/shuohao-skills/zip/refs/heads/main"
	srcEnv      = "NARRATO_SHUOHAO_SRC"
	maxZipBytes = 300 << 20
)

// InstallOptions controls where shuohao-skills is copied.
// AgentDir is the Pi agent directory (Narrato/pi-agent). SourceDir, when set,
// is a local checkout and skips the network. The video-reverse skill is never touched.
type InstallOptions struct {
	AgentDir  string
	SourceDir string
	Force     bool
	Log       func(string)
}

type installMeta struct {
	Source   string    `json:"source"`
	At       time.Time `json:"installed_at"`
	Skills   []string  `json:"skills"`
	AgentDir string    `json:"agent_dir"`
}

// SkillsReady reports whether every stage directory is installed and path-patched.
func SkillsReady(agentDir string) bool {
	if strings.TrimSpace(agentDir) == "" {
		return false
	}
	for _, st := range Stages() {
		b, err := os.ReadFile(filepath.Join(agentDir, "skills", st.ID, "SKILL.md"))
		if err != nil || !strings.Contains(string(b), baseMarker) {
			return false
		}
		abs := slashPath(filepath.Join(agentDir, "skills", st.ID))
		if !strings.Contains(string(b), abs) {
			return false
		}
	}
	return true
}

// SkillDirs returns absolute skill directories that should be passed to Pi via --skill.
// video-reverse is not included.
func SkillDirs(agentDir string) []string {
	out := make([]string, 0, len(Stages()))
	for _, st := range Stages() {
		dir := filepath.Join(agentDir, "skills", st.ID)
		if st, err := os.Stat(filepath.Join(dir, "SKILL.md")); err == nil && !st.IsDir() {
			out = append(out, dir)
		}
	}
	return out
}

// Install copies each shuohao stage into agentDir/skills and rewrites script paths.
func Install(ctx context.Context, opt InstallOptions) error {
	if ctx == nil {
		ctx = context.Background()
	}
	log := opt.Log
	if log == nil {
		log = func(string) {}
	}
	agent := opt.AgentDir
	if strings.TrimSpace(agent) == "" {
		return errors.New("缺少 Pi 数据目录")
	}
	if !opt.Force && SkillsReady(agent) {
		log("短剧技能已安装")
		return nil
	}
	src, err := resolveSkillSource(ctx, agent, opt.SourceDir, log)
	if err != nil {
		return err
	}
	skillsRoot, err := locateSkillsRoot(src)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Join(agent, "skills"), 0o755); err != nil {
		return err
	}
	var installed []string
	for _, st := range Stages() {
		from := filepath.Join(skillsRoot, st.ID)
		if _, err := os.Stat(filepath.Join(from, "SKILL.md")); err != nil {
			return fmt.Errorf("技能源里没有 %s。请确认这是 shuohao-skills 仓库（含 skills/%s/SKILL.md）", st.ID, st.ID)
		}
		dest := filepath.Join(agent, "skills", st.ID)
		if filepath.Clean(dest) == filepath.Join(agent, "skills", "video-reverse") {
			return errors.New("拒绝覆盖视频逆向技能")
		}
		log("正在安装 " + st.Title + "（" + st.ID + "）")
		if err := os.RemoveAll(dest); err != nil {
			return fmt.Errorf("清理旧的 %s 失败: %w", st.ID, err)
		}
		if err := copyTree(from, dest); err != nil {
			return fmt.Errorf("复制 %s 失败: %w", st.ID, err)
		}
		if err := patchSkillTree(dest); err != nil {
			return fmt.Errorf("修正 %s 脚本路径失败: %w", st.ID, err)
		}
		installed = append(installed, st.ID)
	}
	raw, err := json.MarshalIndent(installMeta{
		Source:   src,
		At:       time.Now(),
		Skills:   installed,
		AgentDir: agent,
	}, "", "  ")
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(agent, "shuohao-install.json"), append(raw, '\n'), 0o644); err != nil {
		return err
	}
	log("短剧技能已安装到 " + filepath.Join(agent, "skills"))
	return nil
}

func resolveSkillSource(ctx context.Context, agentDir, explicit string, log func(string)) (string, error) {
	if s := strings.TrimSpace(explicit); s != "" {
		return s, nil
	}
	if s := strings.TrimSpace(os.Getenv(srcEnv)); s != "" {
		log("使用本机技能源 " + s)
		return s, nil
	}
	cache := filepath.Join(agentDir, "cache", "shuohao-skills")
	if err := fetchShuohao(ctx, cache, log); err != nil {
		return "", err
	}
	return cache, nil
}

func fetchShuohao(ctx context.Context, cache string, log func(string)) error {
	if git, err := exec.LookPath("git"); err == nil {
		if err := gitSync(ctx, git, cache, log); err == nil {
			return nil
		} else {
			log("git 获取失败，改为下载压缩包：" + err.Error())
		}
	} else {
		log("未找到 git，改为下载压缩包")
	}
	return downloadZipSource(ctx, cache, log)
}

func gitSync(ctx context.Context, git, cache string, log func(string)) error {
	if st, err := os.Stat(filepath.Join(cache, ".git")); err == nil && st.IsDir() {
		log("正在更新短剧技能…")
		cmd := exec.CommandContext(ctx, git, "-C", cache, "pull", "--ff-only")
		hideWindow(cmd)
		out, err := cmd.CombinedOutput()
		if err == nil {
			return nil
		}
		log(strings.TrimSpace(string(out)))
		if rmErr := os.RemoveAll(cache); rmErr != nil {
			return rmErr
		}
	}
	if err := os.MkdirAll(filepath.Dir(cache), 0o755); err != nil {
		return err
	}
	_ = os.RemoveAll(cache)
	log("正在克隆 shuohao-skills …")
	cmd := exec.CommandContext(ctx, git, "clone", "--depth", "1", shuohaoRepo, cache)
	hideWindow(cmd)
	out, err := cmd.CombinedOutput()
	if err != nil {
		msg := strings.TrimSpace(string(out))
		if msg == "" {
			msg = err.Error()
		}
		return fmt.Errorf("克隆 shuohao-skills 失败：%s", msg)
	}
	return nil
}

func downloadZipSource(ctx context.Context, cache string, log func(string)) error {
	log("正在从 GitHub 下载 shuohao-skills …")
	tmp, err := os.MkdirTemp("", "shuohao-zip-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	zipPath := filepath.Join(tmp, "shuohao.zip")
	if err := downloadFile(ctx, shuohaoZip, zipPath); err != nil {
		return err
	}
	extractDir := filepath.Join(tmp, "extract")
	if err := extractZip(zipPath, extractDir); err != nil {
		return err
	}
	if err := os.RemoveAll(cache); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(cache), 0o755); err != nil {
		return err
	}
	if err := copyTree(extractDir, cache); err != nil {
		return fmt.Errorf("保存技能压缩包失败: %w", err)
	}
	return nil
}

func downloadFile(ctx context.Context, url, dest string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "narrato-go")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return fmt.Errorf("下载 shuohao-skills 失败：%s。若访问 GitHub 不便，请把仓库放到本机并设置环境变量 %s 后重新安装", err.Error(), srcEnv)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("下载 shuohao-skills 失败：HTTP %d。若访问 GitHub 不便，请把仓库放到本机并设置环境变量 %s 后重新安装", resp.StatusCode, srcEnv)
	}
	f, err := os.Create(dest)
	if err != nil {
		return err
	}
	defer f.Close()
	n, err := io.Copy(f, io.LimitReader(resp.Body, maxZipBytes+1))
	if err != nil {
		return err
	}
	if n > maxZipBytes {
		return errors.New("技能包超过 300MB，已中止下载")
	}
	return f.Close()
}

func locateSkillsRoot(src string) (string, error) {
	src = strings.TrimSpace(src)
	if src == "" {
		return "", errors.New("没有技能源目录")
	}
	if st, err := os.Stat(filepath.Join(src, "novel-outline", "SKILL.md")); err == nil && !st.IsDir() {
		return src, nil
	}
	nested := filepath.Join(src, "skills")
	if st, err := os.Stat(filepath.Join(nested, "novel-outline", "SKILL.md")); err == nil && !st.IsDir() {
		return nested, nil
	}
	found := ""
	err := filepath.Walk(src, func(p string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if info.IsDir() && info.Name() == "novel-outline" {
			if st, statErr := os.Stat(filepath.Join(p, "SKILL.md")); statErr == nil && !st.IsDir() {
				found = filepath.Dir(p)
				return filepath.SkipAll
			}
		}
		return nil
	})
	if err != nil {
		return "", err
	}
	if found == "" {
		return "", fmt.Errorf("在 %s 里没有找到 skills/novel-outline/SKILL.md", src)
	}
	return found, nil
}

func copyTree(src, dst string) error {
	return filepath.Walk(src, func(p string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, p)
		if err != nil {
			return err
		}
		if rel == "." {
			return os.MkdirAll(dst, 0o755)
		}
		base := filepath.Base(p)
		if base == ".git" {
			if info.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		target := filepath.Join(dst, rel)
		if info.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		if info.Mode()&os.ModeSymlink != 0 {
			link, err := os.Readlink(p)
			if err != nil {
				return err
			}
			if !filepath.IsAbs(link) {
				link = filepath.Join(filepath.Dir(p), link)
			}
			st, err := os.Stat(link)
			if err != nil {
				return err
			}
			if st.IsDir() {
				return copyTree(link, target)
			}
			return copyFile(link, target, st.Mode().Perm())
		}
		return copyFile(p, target, info.Mode().Perm())
	})
}

func copyFile(src, dst string, perm os.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	if perm == 0 {
		perm = 0o644
	}
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, perm)
	if err != nil {
		return err
	}
	defer out.Close()
	if _, err := io.Copy(out, in); err != nil {
		return err
	}
	return out.Close()
}

func extractZip(zipPath, dest string) error {
	r, err := zip.OpenReader(zipPath)
	if err != nil {
		return fmt.Errorf("无法打开技能压缩包: %w", err)
	}
	defer r.Close()
	if err := os.MkdirAll(dest, 0o755); err != nil {
		return err
	}
	root := filepath.Clean(dest) + string(os.PathSeparator)
	for _, f := range r.File {
		name := path.Clean(strings.ReplaceAll(f.Name, "\\", "/"))
		if name == "." || name == "" {
			continue
		}
		if strings.HasPrefix(name, "../") || name == ".." || strings.Contains(name, "/../") {
			return errors.New("技能包包含非法路径，已拒绝解压")
		}
		target := filepath.Join(dest, filepath.FromSlash(name))
		clean := filepath.Clean(target)
		if clean != filepath.Clean(dest) && !strings.HasPrefix(clean, root) {
			return errors.New("技能包包含非法路径，已拒绝解压")
		}
		if f.FileInfo().IsDir() {
			if err := os.MkdirAll(clean, 0o755); err != nil {
				return err
			}
			continue
		}
		if err := os.MkdirAll(filepath.Dir(clean), 0o755); err != nil {
			return err
		}
		rc, err := f.Open()
		if err != nil {
			return err
		}
		out, err := os.OpenFile(clean, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o644)
		if err != nil {
			rc.Close()
			return err
		}
		_, copyErr := io.Copy(out, io.LimitReader(rc, maxZipBytes))
		closeErr := out.Close()
		rc.Close()
		if copyErr != nil {
			return copyErr
		}
		if closeErr != nil {
			return closeErr
		}
	}
	return nil
}
