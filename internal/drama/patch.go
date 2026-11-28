package drama

import (
	"os"
	"path/filepath"
	"strings"
)

const (
	baseDirToken = "{baseDir}"
	baseMarker   = "narrato-skill-base:"
)

// slashPath is a Pi/Node/Git Bash friendly absolute path.
func slashPath(p string) string {
	return filepath.ToSlash(filepath.Clean(p))
}

// patchSkillTree rewrites {baseDir} to the skill directory's absolute path.
// Pi no longer substitutes that placeholder, and models often look for scripts
// in the project working directory instead of the skill directory.
func patchSkillTree(root string) error {
	abs := slashPath(root)
	return filepath.Walk(root, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if info.IsDir() {
			return nil
		}
		switch strings.ToLower(filepath.Ext(path)) {
		case ".md", ".markdown", ".txt":
		default:
			return nil
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		next, changed := patchSkillText(string(b), abs, filepath.Base(path) == "SKILL.md")
		if !changed {
			return nil
		}
		perm := info.Mode().Perm()
		if perm == 0 {
			perm = 0o644
		}
		return os.WriteFile(path, []byte(next), perm)
	})
}

func patchSkillText(s, abs string, skillFile bool) (string, bool) {
	changed := false
	old := markedBase(s)
	if strings.Contains(s, baseDirToken) {
		s = strings.ReplaceAll(s, baseDirToken, abs)
		changed = true
	}
	if old != "" && old != abs {
		s = strings.ReplaceAll(s, old, abs)
		changed = true
	}
	if strings.Contains(abs, " ") {
		quoted, qChanged := quoteNodeCalls(s, abs)
		if qChanged {
			s = quoted
			changed = true
		}
	}
	if skillFile && !strings.Contains(s, baseMarker) {
		note := "\n<!-- " + baseMarker + " " + abs + " -->\n" +
			"技能目录（绝对路径）：" + abs + "\n" +
			"执行 node 脚本时只能使用这一绝对路径，不要在当前工程目录查找 scripts/。\n"
		s = insertAfterFrontmatter(s, note)
		changed = true
	}
	return s, changed
}

func markedBase(s string) string {
	i := strings.Index(s, baseMarker)
	if i < 0 {
		return ""
	}
	rest := strings.TrimLeft(s[i+len(baseMarker):], " \t")
	end := strings.IndexAny(rest, " \t\r\n-")
	if end < 0 {
		end = len(rest)
	}
	return strings.TrimSpace(rest[:end])
}

func quoteNodeCalls(s, abs string) (string, bool) {
	needle := "node " + abs + "/"
	if !strings.Contains(s, needle) {
		return s, false
	}
	var b strings.Builder
	changed := false
	for len(s) > 0 {
		i := strings.Index(s, needle)
		if i < 0 {
			b.WriteString(s)
			break
		}
		b.WriteString(s[:i])
		rel := s[i+len(needle):]
		end := strings.IndexAny(rel, " \t\r\n\"'`|&;<>")
		if end < 0 {
			end = len(rel)
		}
		b.WriteString("node \"")
		b.WriteString(abs)
		b.WriteString("/")
		b.WriteString(rel[:end])
		b.WriteString("\"")
		changed = true
		s = rel[end:]
	}
	if !changed {
		return s, false
	}
	return b.String(), true
}

func insertAfterFrontmatter(s, note string) string {
	if !strings.HasPrefix(s, "---") {
		return note + s
	}
	rest := s[3:]
	// opening fence may be "---\n" or "---\r\n"
	if n := strings.Index(rest, "\n"); n >= 0 && strings.TrimSpace(rest[:n]) == "" {
		rest = rest[n+1:]
	}
	close := strings.Index(rest, "\n---")
	if close < 0 {
		return note + s
	}
	// include the newline before the closing fence's following content
	after := rest[close+1:] // starts at ---
	nl := strings.Index(after, "\n")
	if nl < 0 {
		return s + note
	}
	head := s[:len(s)-len(after)+nl+1]
	return head + note + after[nl+1:]
}
