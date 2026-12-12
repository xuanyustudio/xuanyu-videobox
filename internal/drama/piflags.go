package drama

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// Flags that @earendil-works/pi-coding-agent@0.74.2 does not define in dist/cli/args.js.
// Passing them makes that release exit 1 with:
//
//	Error: Unknown options: --no-mcp, --approve, --name
//
// They were added later, and not in the same release:
//
//	--name    0.78.0
//	--approve 0.79.0
//	--no-mcp  1.0.4
//
// The installed dist/cli/args.js is the source of truth. `pi --version` is only
// a fallback when that file is not next to the binary. An unknown version gets
// none of these flags, which is what 0.74.2 needs in order to stay up in RPC mode.
func supportedPiFlags(bin, name string) []string {
	if src := readPiArgsJS(bin); src != "" {
		return piFlagsFromSource(src, "", name)
	}
	return piFlagsFromSource("", probePiVersion(bin), name)
}

func piFlagsFromSource(src, version, name string) []string {
	var defines func(string) bool
	if strings.TrimSpace(src) != "" {
		defines = func(flag string) bool { return jsDefinesFlag(src, flag) }
	} else {
		parsed, ok := parsePiVersion(version)
		defines = func(flag string) bool {
			return ok && versionSupportsFlag(parsed, flag)
		}
	}
	return flagsFor(defines, name)
}

func flagsFor(defines func(string) bool, name string) []string {
	if defines == nil {
		return nil
	}
	var args []string
	if defines("--no-mcp") {
		args = append(args, "--no-mcp")
	}
	if defines("--approve") {
		args = append(args, "--approve")
	}
	name = cleanSessionName(name)
	if name != "" && defines("--name") {
		args = append(args, "--name", name)
	}
	return args
}

func cleanSessionName(name string) string {
	name = strings.TrimSpace(strings.ReplaceAll(strings.ReplaceAll(name, "\r", " "), "\n", " "))
	if name == "" || strings.HasPrefix(name, "-") {
		return ""
	}
	return name
}

func jsDefinesFlag(src, flag string) bool {
	if src == "" || flag == "" {
		return false
	}
	return strings.Contains(src, `"`+flag+`"`) || strings.Contains(src, `'`+flag+`'`)
}

type piVersion struct {
	major int
	minor int
	patch int
}

func parsePiVersion(s string) (piVersion, bool) {
	s = strings.TrimSpace(s)
	if s == "" {
		return piVersion{}, false
	}
	if i := strings.IndexAny(s, "\r\n"); i >= 0 {
		s = strings.TrimSpace(s[:i])
	}
	fields := strings.Fields(s)
	if len(fields) == 0 {
		return piVersion{}, false
	}
	tok := strings.TrimPrefix(fields[0], "v")
	if i := strings.IndexAny(tok, "-+"); i >= 0 {
		tok = tok[:i]
	}
	parts := strings.Split(tok, ".")
	if len(parts) < 3 {
		return piVersion{}, false
	}
	maj, err1 := strconv.Atoi(parts[0])
	min, err2 := strconv.Atoi(parts[1])
	pat, err3 := strconv.Atoi(parts[2])
	if err1 != nil || err2 != nil || err3 != nil {
		return piVersion{}, false
	}
	return piVersion{major: maj, minor: min, patch: pat}, true
}

func versionSupportsFlag(v piVersion, flag string) bool {
	switch flag {
	case "--name":
		return versionAtLeast(v, 0, 78, 0)
	case "--approve":
		return versionAtLeast(v, 0, 79, 0)
	case "--no-mcp":
		return versionAtLeast(v, 1, 0, 4)
	default:
		return false
	}
}

func versionAtLeast(v piVersion, major, minor, patch int) bool {
	if v.major != major {
		return v.major > major
	}
	if v.minor != minor {
		return v.minor > minor
	}
	return v.patch >= patch
}

func readPiArgsJS(bin string) string {
	for _, p := range piArgsJSCandidates(bin) {
		st, err := os.Stat(p)
		if err != nil || st.IsDir() || st.Size() == 0 || st.Size() > 2<<20 {
			continue
		}
		b, err := os.ReadFile(p)
		if err != nil || len(b) == 0 {
			continue
		}
		return string(b)
	}
	return ""
}

func piArgsJSCandidates(bin string) []string {
	if strings.TrimSpace(bin) == "" {
		return nil
	}
	dir := filepath.Dir(bin)
	list := []string{
		filepath.Join(dir, "..", "@earendil-works", "pi-coding-agent", "dist", "cli", "args.js"),
		filepath.Join(dir, "..", "pi-coding-agent", "dist", "cli", "args.js"),
		filepath.Join(dir, "node_modules", "@earendil-works", "pi-coding-agent", "dist", "cli", "args.js"),
		filepath.Join(dir, "node_modules", "pi-coding-agent", "dist", "cli", "args.js"),
	}
	if strings.EqualFold(filepath.Base(bin), "cli.js") {
		list = append(list, filepath.Join(dir, "cli", "args.js"))
	}
	return list
}

func probePiVersion(bin string) string {
	if strings.TrimSpace(bin) == "" {
		return ""
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, "--version")
	hideWindow(cmd)
	cmd.Stdin = strings.NewReader("")
	out, err := cmd.Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}
