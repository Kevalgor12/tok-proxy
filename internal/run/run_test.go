package run

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/Kevalgor12/tok-proxy/internal/config"
	"github.com/Kevalgor12/tok-proxy/internal/store"
	"github.com/Kevalgor12/tok-proxy/internal/util"
)

func TestRunEcho(t *testing.T) {
	t.Setenv("TOK_HOME", t.TempDir())
	r := Run("echo", []string{"hello"})
	if r.ExitCode != 0 {
		t.Fatalf("exit = %d, want 0 (stderr: %q)", r.ExitCode, r.Stderr)
	}
	if !strings.Contains(r.Stdout, "hello") {
		t.Errorf("stdout = %q, want to contain %q", r.Stdout, "hello")
	}
}

func TestRunUnknownIsNonZero(t *testing.T) {
	t.Setenv("TOK_HOME", t.TempDir())
	const name = "tok-nonexistent-cmd-xyz"
	if missing(name) {
		t.Error("missing before it was tried")
	}
	if r := Run(name, nil); r.ExitCode != 127 || !strings.Contains(r.Stderr, "command not found: "+name) {
		t.Errorf("exit %d, stderr %q", r.ExitCode, r.Stderr)
	}
	if !missing(name) {
		t.Error("tok did not remember that it can't find the program")
	}
	// A whole command in quotes may hold a password.
	if Run("mysql -psecret shop", nil); missing("mysql -psecret shop") {
		t.Error("tok recorded a whole command")
	}
	// It counts again once it is there, or after a week.
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	s := store.Open()
	s.SetMeta("missing:"+exe, util.NowIso())
	s.SetMeta("missing:"+name, util.IsoAt(time.Now().Add(-missingFor-time.Hour)))
	if missing(exe) || missing(name) {
		t.Errorf("still missing: %v, %v", missing(exe), missing(name))
	}
}

func TestRunRealExecutable(t *testing.T) {
	t.Setenv("TOK_HOME", t.TempDir())
	r := Run("go", []string{"env", "GOOS"})
	if r.ExitCode != 0 || !strings.Contains(r.Stdout, runtime.GOOS) {
		t.Fatalf("go env GOOS = %q (exit %d, stderr %q), want %q", r.Stdout, r.ExitCode, r.Stderr, runtime.GOOS)
	}
}

func TestMaybeTee(t *testing.T) {
	t.Setenv("TOK_HOME", t.TempDir())
	cfg := config.Defaults().Tee
	raw := strings.Repeat("a long line of real output\n", 100)

	// A failing command whose output was shortened gets saved, with a pointer.
	out := MaybeTee(cfg, "npm test", 1, "3 failed", raw)
	if !strings.Contains(out, "[Full output: ") {
		t.Fatalf("failure not saved: %q", out)
	}
	saved, code := ShowTee(1, false)
	if code != 0 || saved != raw {
		t.Errorf("tok show did not return the full output (code %d, %d bytes)", code, len(saved))
	}

	// A successful output that tok cut short is saved too.
	if out := MaybeTee(cfg, "git diff", 0, "diff...\n[+80 more lines]", raw); !strings.Contains(out, "[Full output: ") {
		t.Errorf("truncated success not saved: %q", out)
	}
	// A successful summary that dropped nothing the caller asked for is not.
	if out := MaybeTee(cfg, "npm install", 0, "✓ Installed 12 packages", raw); out != "✓ Installed 12 packages" {
		t.Errorf("summary should not be saved: %q", out)
	}
	// Small trims never get a pointer: it would cost about as much as it saves.
	if out := MaybeTee(cfg, "git push", 1, "rejected", "rejected (non-fast-forward)"); out != "rejected" {
		t.Errorf("small trim should not be saved: %q", out)
	}
	off := cfg
	off.Mode = "never"
	if out := MaybeTee(off, "npm test", 1, "3 failed", raw); out != "3 failed" {
		t.Errorf("mode never should not save: %q", out)
	}

	list, _ := ShowTee(0, true)
	if !strings.Contains(list, "npm-test") || !strings.Contains(list, "git-diff") {
		t.Errorf("tok show --list = %q", list)
	}
	if _, code := ShowTee(99, false); code == 0 {
		t.Error("a missing entry should fail")
	}
}

// Command output can hold secrets, so other users of the computer can't read it.
func TestTeeFilesAreForTheUserAlone(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows has no such modes")
	}
	t.Setenv("TOK_HOME", t.TempDir())
	if err := os.Mkdir(teeDir(), 0o755); err != nil {
		t.Fatal(err)
	}
	MaybeTee(config.Defaults().Tee, "npm test", 1, "3 failed", strings.Repeat("a long line of real output\n", 100))
	files := teeFiles()
	if len(files) != 1 {
		t.Fatalf("saved files = %v", files)
	}
	for path, want := range map[string]os.FileMode{teeDir(): 0o700, files[0].path: 0o600} {
		if info, err := os.Stat(path); err != nil || info.Mode().Perm() != want {
			t.Errorf("%s: mode %v, %v, want %v", path, info.Mode(), err, want)
		}
	}
}

func TestCleanOldTeeFilesKeepsNewest(t *testing.T) {
	t.Setenv("TOK_HOME", t.TempDir())
	util.EnsureDir(teeDir())
	for i := 0; i < teeKeepFiles+5; i++ {
		p := filepath.Join(teeDir(), fmt.Sprintf("%d_x.log", i))
		if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
		mod := time.Now().Add(time.Duration(i-teeKeepFiles-5) * time.Minute)
		_ = os.Chtimes(p, mod, mod)
	}
	old := filepath.Join(teeDir(), "old_x.log")
	_ = os.WriteFile(old, []byte("x"), 0o644)
	ancient := time.Now().Add(-48 * time.Hour)
	_ = os.Chtimes(old, ancient, ancient)

	CleanOldTeeFiles()
	if n := len(teeFiles()); n != teeKeepFiles {
		t.Errorf("kept %d files, want %d", n, teeKeepFiles)
	}
	if util.FileExists(old) {
		t.Error("a file older than a day should be removed")
	}
}

func TestLineLimit(t *testing.T) {
	var out strings.Builder
	stops := 0
	l := &lineLimit{w: &out, max: 3, stop: func() { stops++ }}
	for _, chunk := range []string{"a\nb", "\nc\nd\n", "e\n", "f\n"} {
		if n, err := l.Write([]byte(chunk)); n != len(chunk) || err != nil {
			t.Fatalf("Write(%q) = %d, %v", chunk, n, err)
		}
	}
	if out.String() != "a\nb\nc\n" || !l.reached.Load() || stops != 1 {
		t.Errorf("out = %q, reached = %v, stops = %d", out.String(), l.reached.Load(), stops)
	}
}

func TestLastLines(t *testing.T) {
	cases := []struct {
		in   string
		n    int
		want string
	}{
		{"a\nb\nc\n", 2, "b\nc\n"},
		{"a\nb\nc", 2, "b\nc"},
		{"a\nb\nc\n", 1, "c\n"},
		{"a\n", 5, "a\n"},
		{"", 3, ""},
		{"\n\n\n", 2, "\n\n"},
		{"a\r\nb\r\n", 1, "b\r\n"},
	}
	for _, c := range cases {
		if got := lastLines(c.in, c.n); got != c.want {
			t.Errorf("lastLines(%q, %d) = %q, want %q", c.in, c.n, got, c.want)
		}
	}
}

// TestHelperWriter is not a test of its own: the tests below run the test binary with
// TOK_TEST_WRITER set, as a command that prints numbered lines until it is stopped or,
// failing that, gives up after a few seconds.
func TestHelperWriter(t *testing.T) {
	if os.Getenv("TOK_TEST_WRITER") == "" {
		t.Skip("helper process")
	}
	limit := time.Now().Add(8 * time.Second)
	if os.Getenv("TOK_TEST_WRITER") == "short" {
		fmt.Print("line 1\nline 2\n")
		os.Exit(0)
	}
	if os.Getenv("TOK_TEST_WRITER") == "long" {
		for i := 1; i <= 500; i++ {
			fmt.Printf("line %d\n", i)
		}
		fmt.Fprintln(os.Stderr, "a warning")
		os.Exit(3)
	}
	for i := 1; time.Now().Before(limit); i++ {
		fmt.Printf("line %d\n", i)
	}
	os.Exit(0)
}

func runWriter(t *testing.T, mode string) Result {
	t.Helper()
	t.Setenv("TOK_HOME", t.TempDir())
	t.Setenv("TOK_TEST_WRITER", mode)
	return Run(os.Args[0], []string{"-test.run=^TestHelperWriter$"})
}

// With HeadLines set, the command is stopped once it has printed that many lines, and the
// run reports success, as `cmd | head -N` does.
func TestRunStopsAtHeadLines(t *testing.T) {
	HeadLines = 3
	defer func() { HeadLines = 0 }()
	start := time.Now()
	r := runWriter(t, "endless")
	if r.Stdout != "line 1\nline 2\nline 3\n" || !r.Stopped || r.ExitCode != 0 {
		t.Errorf("result = %+v", r)
	}
	if elapsed := time.Since(start); elapsed > 6*time.Second {
		t.Errorf("the command ran for %v after the limit", elapsed)
	}

	// Output shorter than the limit is a normal, complete run.
	r = runWriter(t, "short")
	if r.Stdout != "line 1\nline 2\n" || r.Stopped || r.ExitCode != 0 {
		t.Errorf("short result = %+v", r)
	}
}

func TestRunTailLines(t *testing.T) {
	TailLines = 1
	defer func() { TailLines = 0 }()
	if r := runWriter(t, "short"); r.Stdout != "line 2\n" || r.Stopped {
		t.Errorf("result = %+v", r)
	}
}

// capturedOutput lets do run with a file as tok's stdout and stderr, and returns what is in it.
func capturedOutput(t *testing.T, do func()) string {
	t.Helper()
	f, err := os.Create(filepath.Join(t.TempDir(), "out.txt"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	out, errOut := os.Stdout, os.Stderr
	os.Stdout, os.Stderr = f, f
	do()
	os.Stdout, os.Stderr = out, errOut
	b, err := os.ReadFile(f.Name())
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// Output that is too long to hold in memory is passed on as it comes, all of it.
func TestRunPassesLongOutputOn(t *testing.T) {
	defer func(n int) { maxHeld, Streamed = n, 0 }(maxHeld)
	maxHeld = 1000
	var r Result
	got := capturedOutput(t, func() { r = runWriter(t, "long") })
	if r.ExitCode != 3 || r.Stdout+r.Stderr != "" {
		t.Errorf("result = %+v", r)
	}
	if !strings.HasPrefix(got, "line 1\nline 2\n") || strings.Count(got, "line ") != 500 || !strings.Contains(got, "line 500\n") ||
		!strings.Contains(got, "a warning\n") || Streamed != len(got) {
		t.Errorf("passed on %d bytes, counted %d:\n%.80s", len(got), Streamed, got)
	}

	Streamed, maxHeld = 0, 1<<20
	if r := runWriter(t, "long"); Streamed != 0 || strings.Count(r.Stdout, "\n") != 500 || r.Stderr != "a warning\n" {
		t.Errorf("below the limit: passed on %d bytes, held %d and %q", Streamed, len(r.Stdout), r.Stderr)
	}
}

func TestAttached(t *testing.T) {
	t.Setenv("TOK_HOME", t.TempDir())
	t.Setenv("TOK_TEST_WRITER", "long")
	var r Result
	got := capturedOutput(t, func() { r = Attached(os.Args[0], []string{"-test.run=^TestHelperWriter$"}) })
	if r.ExitCode != 3 || r.Stdout+r.Stderr != "" || !strings.HasSuffix(got, "line 500\na warning\n") {
		t.Errorf("result %+v, printed\n%.80s", r, got)
	}
	if r := Attached("tok-nonexistent-cmd-xyz", nil); r.ExitCode != 127 || !strings.Contains(r.Stderr, "command not found") {
		t.Errorf("missing program: %+v", r)
	}
}

// A shell also looks in folders on the PATH that are relative to the current one.
func TestRunFindsProgramsInRelativeFolders(t *testing.T) {
	t.Setenv("TOK_HOME", t.TempDir())
	dir := t.TempDir()
	name, text := "tok-test-tool", "#!/bin/sh\necho found\n"
	if runtime.GOOS == "windows" {
		name, text = name+".cmd", "@echo found\r\n"
	}
	if err := os.Mkdir(filepath.Join(dir, "bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "bin", name), []byte(text), 0o755); err != nil {
		t.Fatal(err)
	}
	wd, _ := os.Getwd()
	defer os.Chdir(wd)
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", "bin"+string(os.PathListSeparator)+os.Getenv("PATH"))
	if r := Run("tok-test-tool", nil); strings.TrimSpace(r.Stdout) != "found" || r.ExitCode != 0 {
		t.Errorf("result = %+v", r)
	}
}

// What is piped into tok is for the command.
func TestRunPassesStdinOn(t *testing.T) {
	t.Setenv("TOK_HOME", t.TempDir())
	if os.Getenv("TOK_TEST_STDIN") != "" {
		text, _ := io.ReadAll(os.Stdin)
		fmt.Printf("read %q\n", text)
		return
	}
	t.Setenv("TOK_TEST_STDIN", "1")
	in, out, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	fmt.Fprint(out, "hello")
	out.Close()
	defer func(f *os.File) { os.Stdin = f }(os.Stdin)
	os.Stdin = in
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	if r := Run(exe, []string{"-test.run=TestRunPassesStdinOn"}); !strings.Contains(r.Stdout, `read "hello"`) {
		t.Errorf("the command printed %q, %q", r.Stdout, r.Stderr)
	}
}

// A pipe that has ended is not one that another program still holds, also when the time is up.
func TestStillOpen(t *testing.T) {
	held, ended := pipe{end: make(chan struct{})}, pipe{end: make(chan struct{})}
	close(ended.end)
	if open := stillOpen(ended, held, ended, ended, ended, ended, ended, ended, ended); len(open) != 1 || open[0].end != held.end {
		t.Errorf("%d pipes are still open, want 1", len(open))
	}
}
