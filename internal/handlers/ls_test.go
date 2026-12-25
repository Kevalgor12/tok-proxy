package handlers

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Kevalgor12/tok-proxy/internal/config"
)

var testNoise = map[string]bool{"node_modules": true, ".git": true}

func TestCompactLsLongFormat(t *testing.T) {
	raw := strings.Join([]string{
		"total 52",
		"drwxr-xr-x 1 keval 197121       0 Dec 22 19:23 .",
		"drwxr-xr-x 1 keval 197121       0 Aug 20 10:00 ..",
		"drwxr-xr-x 1 keval 197121       0 Dec 22 19:23 .git",
		"-rw-r--r-- 1 keval 197121     312 Aug 20 10:00 .gitignore",
		"-rw-r--r-- 1 keval 197121   14523 Dec 22 19:23 README.md",
		"drwxr-xr-x 1 keval 197121       0 Dec 22 19:23 cmd",
		"lrwxrwxrwx 1 keval 197121      10 Jan  5  2025 link -> README.md",
		"-rwxr-xr-x 1 keval 197121 4149248 Dec 22 19:23 tok.exe",
		"-rw-r--r--@ 1 dev  staff      80 Aug 20 10:00 mac file.txt",
		"-rw-r--r-- 1 dev dev 99 2025-08-20 10:00 iso.txt",
	}, "\n")
	got := compactLs(raw, false, 60, testNoise)
	want := strings.Join([]string{
		".git/", ".gitignore  312", "README.md  14.2K", "cmd/", "link -> README.md",
		"tok.exe  4M", "mac file.txt  80", "iso.txt  99",
	}, "\n")
	if got != want {
		t.Errorf("compactLs long =\n%s\nwant\n%s", got, want)
	}
	if len(got) >= len(raw)/2 {
		t.Errorf("long format should shrink a lot: %d -> %d bytes", len(raw), len(got))
	}
}

func TestCompactLsCapsBigDirectories(t *testing.T) {
	var names []string
	for i := 1; i <= 90; i++ {
		names = append(names, fmt.Sprintf("f%03d.ts", i))
	}
	for i := 1; i <= 10; i++ {
		names = append(names, fmt.Sprintf("g%02d.json", i))
	}
	got := compactLs(strings.Join(names, "\n"), false, 60, testNoise)
	lines := strings.Split(got, "\n")
	if len(lines) != 61 || lines[0] != "f001.ts" || lines[59] != "f060.ts" {
		t.Fatalf("expected 60 entries plus a summary, got %d lines", len(lines))
	}
	if lines[60] != "[+40 more: 30 .ts, 10 .json]" {
		t.Errorf("summary = %q", lines[60])
	}
	// Small plain listings pass through as they are.
	if got := compactLs("a.go\nb.go\n", false, 60, testNoise); got != "a.go\nb.go" {
		t.Errorf("small listing = %q", got)
	}
}

func TestCompactLsRecursiveSkipsNoise(t *testing.T) {
	raw := ".:\ncmd\nnode_modules\nsrc\n\n./cmd:\nmain.go\n\n./node_modules:\na\nb\n\n./node_modules/a:\nindex.js\n\n./src:\napp.ts\n"
	got := compactLs(raw, false, 60, testNoise)
	for _, want := range []string{".:\ncmd\nnode_modules\nsrc", "./cmd:\nmain.go", "./src:\napp.ts", "[+2 more directories skipped: node_modules]"} {
		if !strings.Contains(got, want) {
			t.Errorf("recursive listing missing %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "index.js") {
		t.Error("node_modules contents should be skipped")
	}
}

// A folder that can't be read isn't an empty one.
func TestTreeUnreadableFolder(t *testing.T) {
	dir := t.TempDir()
	locked := filepath.Join(dir, "locked")
	if err := os.Mkdir(locked, 0o000); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(locked, 0o700)
	if _, err := os.ReadDir(locked); err == nil {
		t.Skip("this user can read every folder")
	}
	if got := HandleTree([]string{dir}, false, config.Defaults()).Filtered; !strings.Contains(got, "locked/ (can't be read)") {
		t.Errorf("tree =\n%s", got)
	}
}

func TestHumanSize(t *testing.T) {
	for in, want := range map[string]string{"0": "0", "512": "512", "2048": "2K", "1536": "1.5K", "5242880": "5M", "1.2K": "1.2K"} {
		if got := humanSize(in); got != want {
			t.Errorf("humanSize(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestLsBuiltin(t *testing.T) {
	dir := t.TempDir()
	for _, f := range []string{"b.go", "a.txt", ".hidden"} {
		if err := os.WriteFile(filepath.Join(dir, f), []byte("hello"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Mkdir(filepath.Join(dir, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	filtered, raw, exit := lsBuiltin([]string{dir}, false, 60)
	if exit != 0 || filtered != "a.txt\nb.go\nsub/" || filtered != raw {
		t.Errorf("lsBuiltin = %q (raw %q, exit %d)", filtered, raw, exit)
	}
	if filtered, _, _ := lsBuiltin([]string{"-la", dir}, false, 60); !strings.Contains(filtered, ".hidden  5") || !strings.Contains(filtered, "a.txt  5") {
		t.Errorf("lsBuiltin -la = %q", filtered)
	}
	if _, _, exit := lsBuiltin([]string{filepath.Join(dir, "missing")}, false, 60); exit != 2 {
		t.Errorf("missing target exit = %d, want 2", exit)
	}
}

func TestHandleTree(t *testing.T) {
	dir := t.TempDir()
	_ = os.Mkdir(filepath.Join(dir, "src"), 0o755)
	_ = os.WriteFile(filepath.Join(dir, "src", "app.ts"), []byte("x"), 0o644)
	r := HandleTree([]string{dir}, false, config.Defaults())
	if r.Exit != 0 || !strings.Contains(r.Filtered, "src/") || !strings.Contains(r.Filtered, "app.ts") || r.Raw != r.Filtered {
		t.Errorf("tree = %+v", r)
	}

	// What isn't listed is counted or marked.
	for i := 0; i < 7; i++ {
		_ = os.WriteFile(filepath.Join(dir, fmt.Sprintf("f%d", i)), nil, 0o644)
		_ = os.WriteFile(filepath.Join(dir, "src", fmt.Sprintf("g%d", i)), nil, 0o644)
	}
	_ = os.MkdirAll(filepath.Join(dir, "src", "in", "node_modules"), 0o755)
	cfg := config.Defaults()
	cfg.Filters.Ls.MaxDepth = 1
	want := filepath.Base(dir) + "/ (7 files)\n└─ src/ (8 files)\n   └─ in/ ...\n\nTotal: 15 files in 2 directories"
	if got := HandleTree([]string{dir}, false, cfg).Filtered; got != want {
		t.Errorf("tree =\n%s\nwant\n%s", got, want)
	}
	if got := HandleTree([]string{dir}, true, cfg).Filtered; got != "src/8 [+7 more]" {
		t.Errorf("ultra tree = %s", got)
	}
	cfg.Filters.Ls.MaxDepth = 3
	if got := HandleTree([]string{dir}, false, cfg).Filtered; !strings.HasSuffix(got, "in 2 directories, without node_modules") {
		t.Errorf("tree =\n%s", got)
	}
	got := HandleTree([]string{"-L", "1", "-I", "f*|node_modules", dir}, false, config.Defaults()).Filtered
	if want := filepath.Base(dir) + "/\n└─ src/ ...\n"; !strings.HasPrefix(got, want) || !strings.Contains(got, "without f0") {
		t.Errorf("tree with options =\n%s", got)
	}
	for _, args := range [][]string{{"-L"}, {"-L", "x"}, {"-a", dir}, {dir, dir}} {
		if r := HandleTree(args, false, config.Defaults()); r.Exit != 2 || !strings.HasPrefix(r.Filtered, "usage:") {
			t.Errorf("tree %v = %+v", args, r)
		}
	}
	if r := HandleTree([]string{filepath.Join(dir, "nope")}, false, config.Defaults()); r.Exit != 2 {
		t.Errorf("tree on a missing dir exit = %d", r.Exit)
	}
}

func TestLsFolders(t *testing.T) {
	const row = "drwxr-xr-x 1 u g 0 Dec 25 10:00 "
	if got := compactLs("total 0\n"+row+"./\n"+row+"../\n"+row+"a/\n", false, 50, nil); got != "a/" {
		t.Errorf("ls -laF = %q", got)
	}
	if got := HandleLs([]string{t.TempDir()}, false, config.Defaults()); got.Filtered != "(empty)" || got.Exit != 0 {
		t.Errorf("an empty folder = %+v", got)
	}
}
