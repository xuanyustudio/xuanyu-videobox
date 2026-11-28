package drama

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPiFlagsUnknownTo0742StayOff(t *testing.T) {
	src := `
else if (arg === "--no-skills" || arg === "-ns") {
} else if (arg === "--no-extensions" || arg === "-ne") {
} else if (arg === "--tools" || arg === "-t") {
`
	got := strings.Join(piFlagsFromSource(src, "0.74.2", "渡口"), "\n")
	if got != "" {
		t.Fatal(got)
	}
	for _, ver := range []string{"0.74.2", "0.77.0", "v0.74.2\n", ""} {
		got = strings.Join(piFlagsFromSource("", ver, "渡口"), " ")
		if got != "" {
			t.Fatalf("version %q produced %q", ver, got)
		}
	}
}

func TestPiFlagsFollowArgsJSNotJustVersion(t *testing.T) {
	onlyName := `else if (arg === "--name" || arg === "-n") {`
	got := piFlagsFromSource(onlyName, "1.7.0", "渡口")
	if strings.Join(got, " ") != "--name 渡口" {
		t.Fatalf("%q", got)
	}
	// A file that only mentions --no-approve must not turn on --approve.
	noApprove := `else if (arg === "--no-approve" || arg === "-na") {`
	if flags := piFlagsFromSource(noApprove, "", "渡口"); len(flags) != 0 {
		t.Fatal(flags)
	}
	newer := `
else if (arg === "--name" || arg === "-n") {
} else if (arg === "--no-mcp") {
} else if (arg === "--approve" || arg === "-a") {
} else if (arg === "--no-approve" || arg === "-na") {
`
	got = piFlagsFromSource(newer, "", "渡口")
	if strings.Join(got, " ") != "--no-mcp --approve --name 渡口" {
		t.Fatalf("%q", got)
	}
	if flags := piFlagsFromSource(newer, "", "  -bad"); len(flags) != 2 || flags[0] != "--no-mcp" || flags[1] != "--approve" {
		t.Fatal(flags)
	}
}

func TestPiFlagsVersionFallback(t *testing.T) {
	cases := []struct {
		ver  string
		want string
	}{
		{"0.78.0", "--name 渡口"},
		{"0.78.1", "--name 渡口"},
		{"0.79.0", "--approve --name 渡口"},
		{"1.0.3", "--approve --name 渡口"},
		{"1.0.4", "--no-mcp --approve --name 渡口"},
		{"1.7.0", "--no-mcp --approve --name 渡口"},
	}
	for _, tc := range cases {
		got := strings.Join(piFlagsFromSource("", tc.ver, "渡口"), " ")
		if got != tc.want {
			t.Fatalf("%s: got %q want %q", tc.ver, got, tc.want)
		}
	}
}

func TestReadInstalledArgsJS(t *testing.T) {
	root := t.TempDir()
	bin := filepath.Join(root, "node_modules", ".bin", "pi")
	if err := os.MkdirAll(filepath.Dir(bin), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(bin, []byte("shim"), 0o755); err != nil {
		t.Fatal(err)
	}
	args := filepath.Join(root, "node_modules", "@earendil-works", "pi-coding-agent", "dist", "cli", "args.js")
	if err := os.MkdirAll(filepath.Dir(args), 0o755); err != nil {
		t.Fatal(err)
	}
	body := `else if (arg === "--no-skills" || arg === "-ns") {`
	if err := os.WriteFile(args, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := supportedPiFlags(bin, "渡口"); len(got) != 0 {
		t.Fatal(got)
	}
	if err := os.WriteFile(args, []byte(body+` else if (arg === "--name" || arg === "-n") {`), 0o644); err != nil {
		t.Fatal(err)
	}
	got := supportedPiFlags(bin, "渡口")
	if strings.Join(got, " ") != "--name 渡口" {
		t.Fatal(got)
	}
}
