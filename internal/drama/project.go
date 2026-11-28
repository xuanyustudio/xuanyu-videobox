package drama

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Project is one short-drama workspace. It lives under Narrato/drama, not next to reverse_* outputs.
type Project struct {
	Name        string    `json:"name"`
	Slug        string    `json:"slug"`
	Dir         string    `json:"-"`
	SessionFile string    `json:"session_file,omitempty"`
	Novel       string    `json:"novel,omitempty"`
	Created     time.Time `json:"created"`
	Updated     time.Time `json:"updated"`
}

var stageDirs = []string{"outline", "characters", "art", "script", "staging", "storyboard", "docs"}

// DefaultWorkRoot is ~/Narrato/drama. It is not the video projects root and not a reverse_* folder.
func DefaultWorkRoot() string {
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		return filepath.Join(home, "Narrato", "drama")
	}
	return filepath.Join(os.TempDir(), "narrato-drama")
}

// CreateProject makes a new workspace with one directory per production stage.
func CreateProject(root, name string) (Project, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return Project{}, errors.New("请先填写工程名")
	}
	if strings.TrimSpace(root) == "" {
		return Project{}, errors.New("缺少短剧工程目录")
	}
	if err := os.MkdirAll(root, 0o755); err != nil {
		return Project{}, err
	}
	slug := sanitizeName(name)
	dir := ""
	for i := 1; i <= 200; i++ {
		candidate := slug
		if i > 1 {
			candidate = slug + "-" + strconv.Itoa(i)
		}
		try := filepath.Join(root, candidate)
		_, err := os.Stat(try)
		if errors.Is(err, os.ErrNotExist) {
			dir = try
			break
		}
		if err != nil {
			return Project{}, err
		}
	}
	if dir == "" {
		return Project{}, errors.New("无法创建工程目录")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return Project{}, err
	}
	for _, sub := range stageDirs {
		if err := os.MkdirAll(filepath.Join(dir, sub), 0o755); err != nil {
			return Project{}, err
		}
	}
	if err := os.MkdirAll(filepath.Join(dir, "pi-session"), 0o755); err != nil {
		return Project{}, err
	}
	now := time.Now()
	p := Project{
		Name:    name,
		Slug:    filepath.Base(dir),
		Dir:     dir,
		Created: now,
		Updated: now,
	}
	if err := SaveProject(p); err != nil {
		return Project{}, err
	}
	return p, nil
}

// SaveProject writes project.json. The directory itself is the identity.
func SaveProject(p Project) error {
	if p.Dir == "" {
		return errors.New("工程目录为空")
	}
	if p.Updated.IsZero() {
		p.Updated = time.Now()
	}
	raw, err := json.MarshalIndent(p, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(p.Dir, "project.json"), append(raw, '\n'), 0o644)
}

// LoadProject reads one workspace.
func LoadProject(dir string) (Project, error) {
	raw, err := os.ReadFile(filepath.Join(dir, "project.json"))
	if err != nil {
		return Project{}, err
	}
	var p Project
	if err := json.Unmarshal(raw, &p); err != nil {
		return Project{}, err
	}
	p.Dir = dir
	if p.Slug == "" {
		p.Slug = filepath.Base(dir)
	}
	if p.Name == "" {
		p.Name = p.Slug
	}
	return p, nil
}

// ListProjects returns workspaces newest first.
func ListProjects(root string) ([]Project, error) {
	entries, err := os.ReadDir(root)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	var out []Project
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		p, err := LoadProject(filepath.Join(root, e.Name()))
		if err != nil {
			continue
		}
		out = append(out, p)
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].Updated.After(out[j].Updated)
	})
	return out, nil
}

// ImportNovel copies a text file into the project as novel.txt or novel.md.
func ImportNovel(p *Project, src string) error {
	if p == nil || p.Dir == "" {
		return errors.New("请先新建或打开一个短剧工程")
	}
	src = strings.TrimSpace(src)
	if src == "" {
		return errors.New("请选择小说文件")
	}
	st, err := os.Stat(src)
	if err != nil || st.IsDir() {
		return errors.New("找不到这本小说文件")
	}
	name := "novel.txt"
	switch strings.ToLower(filepath.Ext(src)) {
	case ".md", ".markdown":
		name = "novel.md"
	}
	dst := filepath.Join(p.Dir, name)
	if filepath.Clean(src) != filepath.Clean(dst) {
		if err := copyFile(src, dst, 0o644); err != nil {
			return err
		}
	}
	p.Novel = name
	p.Updated = time.Now()
	return SaveProject(*p)
}

// NovelPath is the imported novel, or empty.
func (p Project) NovelPath() string {
	if p.Dir == "" || strings.TrimSpace(p.Novel) == "" {
		return ""
	}
	return filepath.Join(p.Dir, p.Novel)
}

// Label is the text shown in the project picker.
func (p Project) Label() string {
	if p.Slug != "" && p.Slug != p.Name {
		return p.Name + "（" + p.Slug + "）"
	}
	return p.Name
}

func sanitizeName(name string) string {
	name = strings.TrimSpace(name)
	name = strings.Map(func(r rune) rune {
		switch r {
		case '\\', '/', ':', '*', '?', '"', '<', '>', '|':
			return '-'
		default:
			return r
		}
	}, name)
	name = strings.Trim(name, ". ")
	if name == "" {
		return "未命名"
	}
	return name
}
