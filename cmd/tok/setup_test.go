package main

import (
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/Kevalgor12/tok-proxy/internal/hook"
)

// posixShell returns the shell that Claude Code runs commands in.
func posixShell(t *testing.T) string {
	t.Helper()
	if runtime.GOOS != "windows" {
		return "/bin/sh"
	}
	bash := filepath.Join(os.Getenv("ProgramFiles"), "Git", "bin", "bash.exe")
	if _, err := os.Stat(bash); err != nil {
		t.Skip("needs Git Bash")
	}
	return bash
}

// This goes the way of a new user: tok init, then the hook it set up, then the command that the
// hook answers with. tok's folder has a space in its name, and is on the PATH or not.
func TestFromSetupToCommand(t *testing.T) {
	shell := posixShell(t)
	program, err := os.ReadFile(os.Args[0])
	if err != nil {
		t.Fatal(err)
	}
	for _, onPath := range []bool{false, true} {
		home := filepath.Join(t.TempDir(), "Jo Doe")
		bin, project := filepath.Join(home, ".local", "bin"), filepath.Join(home, "project")
		for _, dir := range []string{bin, project} {
			if err := os.MkdirAll(dir, 0o755); err != nil {
				t.Fatal(err)
			}
		}
		tok := filepath.Join(bin, "tok")
		if runtime.GOOS == "windows" {
			tok += ".exe"
		}
		for file, content := range map[string][]byte{tok: program, filepath.Join(project, "notes.txt"): []byte("hello\n")} {
			if err := os.WriteFile(file, content, 0o755); err != nil {
				t.Fatal(err)
			}
		}
		claude := filepath.Join(home, ".claude")
		env := append(os.Environ(), "TOK_TEST_MAIN=1", "HOME="+home, "USERPROFILE="+home, "TOK_HOME="+filepath.Join(home, ".tok"),
			"CLAUDE_CONFIG_DIR="+claude, "CLAUDE_PROJECT_DIR=", "GIT_CEILING_DIRECTORIES="+home, "LC_ALL=C")
		if onPath {
			env = append(env, "PATH="+bin+string(os.PathListSeparator)+os.Getenv("PATH"))
		}
		start := func(stdin, name string, args ...string) (string, int) {
			cmd := exec.Command(name, args...)
			cmd.Env, cmd.Dir, cmd.Stdin = env, project, strings.NewReader(stdin)
			out, err := cmd.CombinedOutput()
			if exit := (*exec.ExitError)(nil); err != nil && !errors.As(err, &exit) {
				t.Fatalf("%s %q: %v", name, args, err)
			}
			return string(out), cmd.ProcessState.ExitCode()
		}

		if out, code := start("", tok, "init", "--claude"); code != 0 {
			t.Fatalf("tok init: exit %d\n%s", code, out)
		}
		registered, err := hook.ReadRegistered(claude)
		if err != nil || registered.PreToolUse == "" {
			t.Fatalf("no hook after tok init: %v", err)
		}
		for _, c := range []struct {
			command, says string
			code          int
		}{
			{"ls -la", "notes.txt", 0},
			{"git status", "not a git repository", 128},
		} {
			payload, _ := json.Marshal(map[string]any{"tool_name": "Bash", "cwd": project, "tool_input": map[string]any{"command": c.command}})
			answer, _ := start(string(payload), shell, "-c", registered.PreToolUse)
			var parsed struct {
				HookSpecificOutput struct{ UpdatedInput struct{ Command string } }
			}
			if err := json.Unmarshal([]byte(answer), &parsed); err != nil {
				t.Fatalf("on the PATH %v: the hook answered %q: %v", onPath, answer, err)
			}
			rewritten := parsed.HookSpecificOutput.UpdatedInput.Command
			if !strings.HasSuffix(rewritten, " "+c.command) || strings.HasPrefix(rewritten, "tok ") != onPath {
				t.Errorf("on the PATH %v: %q became %q", onPath, c.command, rewritten)
			}
			if out, code := start("", shell, "-c", rewritten); code != c.code || !strings.Contains(out, c.says) {
				t.Errorf("on the PATH %v: %s: exit %d, want %d with %q\n%s", onPath, rewritten, code, c.code, c.says, out)
			}
		}
	}
}
