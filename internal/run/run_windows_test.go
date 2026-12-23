//go:build windows

package run

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// Every argument goes in quotes so an MSYS2 or Cygwin program doesn't expand it, with
// backslashes and quotes escaped the way that runtime reads them.
func TestPosixCommandLine(t *testing.T) {
	got := posixCommandLine(`C:\Git\usr\bin\grep.exe`, []string{"-c", "run*", `a\|b`, `two\\x`, `end\`, `say "hi"`, ""})
	want := `C:\Git\usr\bin\grep.exe "-c" "run*" "a\|b" "two\\\x" "end\\" "say \"hi\"" ""`
	if got != want {
		t.Errorf("posixCommandLine =\n%s\nwant\n%s", got, want)
	}
}

// With Git for Windows installed, its grep gets wildcard and brace patterns as they are,
// not expanded into the names of files in the folder.
func TestRunKeepsWildcardsForPosixPrograms(t *testing.T) {
	grep, err := exec.LookPath("grep")
	if err != nil || !posixRuntime(grep) {
		t.Skip("no MSYS2 or Cygwin grep on PATH")
	}
	t.Setenv("TOK_HOME", t.TempDir())
	dir := t.TempDir()
	for _, name := range []string{"run.go", "run_test.go", "a2", "a3"} {
		if err := os.WriteFile(filepath.Join(dir, name), nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "x.txt"), []byte("run here\naa a2\nnothing\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	wd, _ := os.Getwd()
	defer os.Chdir(wd)
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	for pattern, want := range map[string]string{"run*": "1", "a{2,3}": "1", "[ab]2": "1"} {
		r := Run("grep", []string{"-c", "-E", pattern, "x.txt"})
		if got := strings.TrimSpace(r.Stdout); got != want {
			t.Errorf("grep -c -E %q = %q (stderr %q), want %q", pattern, got, r.Stderr, want)
		}
	}
}
