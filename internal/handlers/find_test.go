package handlers

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestFindPath(t *testing.T) {
	cases := []struct{ dir, full, want string }{
		{".", filepath.Join("internal", "run", "run.go"), "./internal/run/run.go"},
		{"internal", filepath.Join("internal", "run", "run.go"), "internal/run/run.go"},
		{"internal/", filepath.Join("internal", "run.go"), "internal/run.go"},
	}
	for _, c := range cases {
		if got := findPath(c.dir, c.full); got != c.want {
			t.Errorf("findPath(%q, %q) = %q, want %q", c.dir, c.full, got, c.want)
		}
	}
}

// Options such as -type and -maxdepth are honored by running a real find, never dropped by
// tok's own search. Without a Unix find, tok says so instead of listing the wrong files.
func TestHandleFindHonorsOptions(t *testing.T) {
	t.Setenv("TOK_HOME", t.TempDir())
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "sub", "deep"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{"top.go", filepath.Join("sub", "mid.go"), filepath.Join("sub", "deep", "low.go")} {
		if err := os.WriteFile(filepath.Join(dir, f), nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}

	r := HandleFind([]string{dir, "-type", "d", "-name", "sub"}, false)
	if !unixFind() {
		if r.Exit != 2 || !strings.Contains(r.Filtered, "no Unix find") {
			t.Errorf("without a Unix find: %+v", r)
		}
		return
	}
	if lines := strings.Split(r.Filtered, "\n"); len(lines) != 1 || !strings.HasSuffix(lines[0], "sub") {
		t.Errorf("-type d -name sub = %q", r.Filtered)
	}
	r = HandleFind([]string{dir, "-maxdepth", "1", "-name", "*.go"}, false)
	if strings.Contains(r.Filtered, "mid.go") || strings.Contains(r.Filtered, "low.go") || !strings.Contains(r.Filtered, "top.go") {
		t.Errorf("-maxdepth 1 = %q", r.Filtered)
	}
}

// Without a Unix find, tok's own search lists paths with forward slashes.
func TestWalkFilesUsesForwardSlashes(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "a"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "a", "x.go"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if got := walkFiles(dir, globToRegex("a", false)); len(got) != 1 || !strings.HasSuffix(got[0], "/a") {
		t.Errorf("the folder a = %v", got)
	}
	if got := walkFiles(dir, nil); len(got) != 3 || got[0] != filepath.ToSlash(dir) {
		t.Errorf("everything = %v", got)
	}
	if got := walkFiles(filepath.Join(dir, "none"), nil); got != nil {
		t.Errorf("a missing folder = %v", got)
	}
	got := walkFiles(dir, globToRegex("*.go", false))
	want := strings.TrimSuffix(filepath.ToSlash(dir), "/") + "/a/x.go"
	if len(got) != 1 || got[0] != want {
		t.Errorf("walkFiles = %v, want [%s]", got, want)
	}
	if runtime.GOOS == "windows" && strings.Contains(got[0], `\`) {
		t.Errorf("backslash in %q", got[0])
	}
}

func TestParseFindArgs(t *testing.T) {
	for line, want := range map[string]bool{
		"": true, "src": true, "src -name *.go": true, "-iname a?": true, ". ! -name *.go": false, "a b -name x": false, ". -name *.[ch]": false,
		". -name": false, ". -name a -name b": false, ". -type f": false, "( -name a )": false,
	} {
		if _, _, ok := parseFindArgs(strings.Fields(line)); ok != want {
			t.Errorf("find %s: %v, want %v", line, ok, want)
		}
	}
}
