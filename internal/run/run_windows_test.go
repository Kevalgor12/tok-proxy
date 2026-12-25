//go:build windows

package run

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// inFolder makes a new folder the current one, with the given files in it.
func inFolder(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for name, text := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	wd, _ := os.Getwd()
	t.Cleanup(func() { os.Chdir(wd) })
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	return dir
}

// A .cmd launcher, like npm's, gets its arguments through cmd.exe. Nothing in them may run as
// a command, and the program behind it has to see them unchanged.
func TestRunPassesArgumentsThroughCmd(t *testing.T) {
	t.Setenv("TOK_HOME", t.TempDir())
	bin := inFolder(t, map[string]string{"shim.cmd": `@node -e "console.log(JSON.stringify(process.argv.slice(1)))" -- %*`})
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	dir := inFolder(t, nil)
	args := []string{
		"%CMDCMDLINE:~-1%&echo x>made.txt&rem ", `" & echo x>made.txt & rem "`, "%PATH%", "100% a&b", "%%", "a^b",
		`C:\some dir\`, `say "hi" \"there\"`, `a\\b c`, "!PATH!", "", "plain", "--x=1,2;3",
	}
	r := Run("shim", args)
	if _, err := exec.LookPath("node"); err == nil {
		var got []string
		if err := json.Unmarshal([]byte(r.Stdout), &got); err != nil || !slices.Equal(got, args) {
			t.Errorf("got  %q\nwant %q\n(%v, stderr %q)", got, args, err, r.Stderr)
		}
	}
	Run("no-such-program", args)
	if files, _ := os.ReadDir(dir); len(files) > 0 {
		t.Errorf("an argument ran as a command and made %s", files[0].Name())
	}
}

// A shell finds programs on PATH, not in the current folder.
func TestRunIgnoresProgramsInCurrentFolder(t *testing.T) {
	t.Setenv("TOK_HOME", t.TempDir())
	t.Setenv(notCurrentDir, "") // so that it is restored afterwards
	os.Unsetenv(notCurrentDir)
	inFolder(t, map[string]string{"git.bat": "@echo planted\r\n", "no-such-program.bat": "@echo planted\r\n", "here.bat": "@echo here\r\n"})
	for _, name := range []string{"git", "no-such-program"} {
		if r := Run(name, []string{"--version"}); strings.Contains(r.Stdout, "planted") {
			t.Errorf("%s ran the file in the current folder", name)
		}
	}
	if r := Run("./here.bat", nil); strings.TrimSpace(r.Stdout) != "here" {
		t.Errorf("a program named by its path did not run: %q, %q", r.Stdout, r.Stderr)
	}
	if _, set := os.LookupEnv(notCurrentDir); set {
		t.Error("the variable leaked into the commands tok runs")
	}
}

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

// Git Bash can run a script without an extension, and give one an argument with a line break.
// Windows can't do either.
func TestUnfit(t *testing.T) {
	t.Setenv("TOK_HOME", t.TempDir())
	bin := inFolder(t, map[string]string{"shim.cmd": "@echo %*", "script": "#!/bin/sh\n"})
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	for _, c := range []struct {
		program string
		args    []string
		want    bool
	}{
		{"./script", nil, true},
		{"./shim", nil, false},
		{"shim", []string{"a b"}, false},
		{"shim", []string{"a\nb"}, true},
		{"go", []string{"a\nb"}, false},
	} {
		if got := Unfit(c.program, c.args); got != c.want {
			t.Errorf("Unfit(%s, %q) = %v", c.program, c.args, got)
		}
	}
	if r := Run("shim", []string{"a\nb"}); r.ExitCode != 126 || !strings.Contains(r.Stderr, "Run it without tok") {
		t.Errorf("exit %d, %q", r.ExitCode, r.Stderr)
	}
}
