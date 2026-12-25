package handlers

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Kevalgor12/tok-proxy/internal/config"
	"github.com/Kevalgor12/tok-proxy/internal/run"
)

func TestGrepPassthrough(t *testing.T) {
	cases := map[string]bool{
		"-rn foo .":                  false,
		"-rni --include=*.go foo .":  false,
		"-c foo a.go":                true,
		"-rl foo .":                  true,
		"--files-with-matches foo .": true,
		"-q foo a.go":                true,
		"-A3 foo a.go":               true,
		"-C 2 foo a.go":              true,
		"--context=2 foo a.go":       true,
		"-2 foo a.go":                true,
		"-h foo a.go b.go":           true,
		"-e -c a.go":                 false, // -c is the pattern here
		"-m 5 foo .":                 false,
		"--count foo":                true,
		"-- -c a.go":                 false,
		"-Pzo foo a.go":              true,
	}
	for in, want := range cases {
		if got := grepPassthrough("grep", strings.Fields(in)); got != want {
			t.Errorf("grepPassthrough(%q) = %v, want %v", in, got, want)
		}
	}
	// rg's -r and -g take a value, so letters after them are not options.
	for in, want := range map[string]bool{"-g *.ts foo": false, "-r x -c foo": true, "-rc foo": false, "-l foo": true, "-z foo": false} {
		if got := grepPassthrough("rg", strings.Fields(in)); got != want {
			t.Errorf("rg grepPassthrough(%q) = %v, want %v", in, got, want)
		}
	}
}

// A long line is shown around its match.
func TestClipMatch(t *testing.T) {
	line := strings.Repeat("a", 300) + "find(Me)" + strings.Repeat("b", 300)
	for args, want := range map[string]string{
		"grep -rn find(Me) .":                "find(Me)",
		"grep -rnE find\\(Me\\) .":           "find(Me)",
		"grep -rnF find(Me) .":               "find(Me)",
		"grep -rni -e FIND .":                "find(Me)",
		"grep -rn no\\|find .":               "find(Me)",
		"grep -m 5 -rn find .":               "find(Me)",
		"grep --regexp=find -rn .":           "find(Me)",
		"rg -g *.ts find\\(Me\\) .":          "find(Me)",
		"grep -rn --include *.ts find .":     "find(Me)",
		"grep -rn --exclude-dir dist find .": "find(Me)",
		"rg --type ts find .":                "find(Me)",
		"rg --glob !x find .":                "find(Me)",
		"grep -rn FIND . -i":                 "find(Me)",
		"grep -rn find\\(Me\\) . -E":         "find(Me)",
		"rg (?<=x)y .":                       "aaaa", // Go can't read it
	} {
		argv := strings.Fields(args)
		got := clipMatch(line, grepPattern(argv[0], argv[1:]))
		if !strings.Contains(got, want) || len(got) > grepClipLine+40 {
			t.Errorf("%s: %q", args, got)
		}
	}
}

// A line can hold carriage returns, such as the progress in a log.
func TestGrepKeepsCarriageReturns(t *testing.T) {
	const out = "a.log:3:50%\r100% found\r\nb.log:1:found\r\n"
	if got := groupGrepMatches(out, false, 100, nil); got != "a.log\n  3: 50%\r100% found\nb.log\n  1: found" {
		t.Errorf("grouped = %q", got)
	}
	if got := grepLines(out, nil); got != "a.log:3: 50%\r100% found\nb.log:1: found" {
		t.Errorf("lines = %q", got)
	}
}

func TestGrepLineFlags(t *testing.T) {
	cases := []struct{ tool, args, want string }{
		{"grep", "-r foo .", "-n -H"},
		{"grep", "-rn foo .", "-H"},
		{"grep", "-rnH foo .", ""},
		{"grep", "--line-number foo a.go", "-H"},
		{"grep", "-e n a.go", "-n -H"}, // n is the pattern, not a flag
		{"rg", "foo src", "-n -H --no-heading"},
		{"rg", "-n foo", "-H --no-heading"},
	}
	for _, c := range cases {
		if got := strings.Join(grepLineFlags(c.tool, strings.Fields(c.args)), " "); got != c.want {
			t.Errorf("grepLineFlags(%s %q) = %q, want %q", c.tool, c.args, got, c.want)
		}
	}
}

func TestGroupGrepMatchesCaps(t *testing.T) {
	var lines []string
	for f := 0; f < 30; f++ {
		for l := 1; l <= 12; l++ {
			lines = append(lines, fmt.Sprintf("pkg/f%02d.go:%d:   match %d", f, l, l))
		}
	}
	got := groupGrepMatches(strings.Join(lines, "\n"), false, 100, nil)
	if !strings.Contains(got, "pkg/f00.go\n  1: match 1") {
		t.Errorf("first file missing:\n%s", got)
	}
	if !strings.Contains(got, "  [+2 more in this file]") {
		t.Error("per-file cap not marked")
	}
	if !strings.Contains(got, "[+240 more matches in 20 files]") {
		t.Errorf("overall cap not marked:\n%s", got[len(got)-200:])
	}
	// A single file shows up to the overall budget.
	one := groupGrepMatches(strings.Join(lines[:12], "\n"), false, 100, nil)
	if strings.Contains(one, "more in this file") || !strings.Contains(one, "12: match 12") {
		t.Errorf("single file was capped:\n%s", one)
	}
	long := groupGrepMatches("a.go:1:"+strings.Repeat("x", 500), false, 100, nil)
	if !strings.Contains(long, "+340 chars") {
		t.Errorf("long line not clipped: %q", long)
	}
}

// Under a head or tail pipe every match is one line, and a file's path is on its first line.
func TestGrepLines(t *testing.T) {
	raw := "src/a.go:12:    func A() {\n" +
		"src/a.go:15:\treturn A\n" +
		"src/b.go:3:func B() {}\n" +
		"Binary file src/c.bin matches\n" +
		"src/b.go:9:" + strings.Repeat("x", 300) + "\n"
	got := strings.Split(grepLines(raw, nil), "\n")
	want := []string{
		"src/a.go:12: func A() {",
		"  15: return A",
		"src/b.go:3: func B() {}",
		"Binary file src/c.bin matches",
		"src/b.go:9: " + strings.Repeat("x", 160) + " ...[+140 chars]",
	}
	if len(got) != len(want) {
		t.Fatalf("got %d lines, want %d:\n%s", len(got), len(want), strings.Join(got, "\n"))
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("line %d = %q, want %q", i, got[i], want[i])
		}
	}
}

// A grep stopped by --head keeps the first lines with a path on top, reports success, and
// keeps its stderr apart so the pipe after tok cuts only matches.
func TestHandleGrepWindow(t *testing.T) {
	if _, err := exec.LookPath("grep"); err != nil {
		t.Skip("grep not installed")
	}
	t.Setenv("TOK_HOME", t.TempDir())
	dir := t.TempDir()
	file := filepath.Join(dir, "a.txt")
	var b strings.Builder
	for i := 1; i <= 5000; i++ {
		fmt.Fprintf(&b, "match %d\n", i)
	}
	if err := os.WriteFile(file, []byte(b.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg := config.Defaults()
	defer func() { run.HeadLines, run.TailLines = 0, 0 }()

	run.HeadLines = 3
	r := HandleGrep("grep", []string{"match", file}, false, cfg)
	lines := strings.Split(r.Filtered, "\n")
	if r.Exit != 0 || len(lines) != 3 || !strings.HasSuffix(lines[0], "a.txt:1: match 1") || lines[2] != "  3: match 3" {
		t.Errorf("head result = %+v", r)
	}

	missing := filepath.Join(dir, "missing.txt")
	r = HandleGrep("grep", []string{"match", missing, file}, false, cfg)
	if r.Stderr == "" || strings.Contains(r.Filtered, "missing") || strings.Contains(r.Raw, "missing") {
		t.Errorf("stderr went into the output: %+v", r)
	}

	run.HeadLines, run.TailLines = 0, 2
	r = HandleGrep("grep", []string{"match", file}, false, cfg)
	lines = strings.Split(r.Filtered, "\n")
	if len(lines) != 2 || !strings.HasSuffix(lines[0], "a.txt:4999: match 4999") || lines[1] != "  5000: match 5000" {
		t.Errorf("tail result = %q", r.Filtered)
	}

	run.TailLines = 0
	run.HeadLines = 5
	if r := HandleGrep("grep", []string{"nothing-here", file}, false, cfg); r.Filtered != "0 matches" || r.Exit != 1 {
		t.Errorf("no-match result = %+v", r)
	}
}
