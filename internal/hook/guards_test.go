package hook

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestBuildAntigravityHookOutput(t *testing.T) {
	// Recognized command -> transparent rewrite via overwrite (no deny/bounce). Only a
	// command that just reads inside the workspace is approved.
	in := func(cmd, cwd string) string {
		b, _ := json.Marshal(map[string]any{
			"toolCall":       map[string]any{"name": "run_command", "args": map[string]any{"CommandLine": cmd, "Cwd": cwd}},
			"workspacePaths": []string{t.TempDir(), "/work/app"},
		})
		return string(b)
	}
	for _, cwd := range []string{"", "/work/app/api"} {
		if out := BuildAntigravityHookOutput(in("ls -la", cwd)); out != `{"decision":"allow","overwrite":{"CommandLine":"tok ls -la"}}` {
			t.Errorf("ls in %q = %s", cwd, out)
		}
	}
	for cmd, want := range map[string]string{
		"cd api && npm ci":  `{"overwrite":{"CommandLine":"cd api && tok npm ci"}}`,
		"rm -rf x && ls -a": `{"overwrite":{"CommandLine":"rm -rf x && tok ls -a"}}`,
		"ls /tmp":           `{"overwrite":{"CommandLine":"tok ls /tmp"}}`,
		// Harmless in bash, but PowerShell and cmd.exe would run x.
		`grep "a\" ; x ; \"b" .`: `{"overwrite":{"CommandLine":"tok grep \"a\\\" ; x ; \\\"b\" ."}}`,
		`grep 'a & x' .`:         `{"overwrite":{"CommandLine":"tok grep 'a & x' ."}}`,
	} {
		if out := BuildAntigravityHookOutput(in(cmd, "")); out != want {
			t.Errorf("%s = %s, want %s", cmd, out, want)
		}
	}
	if out := BuildAntigravityHookOutput(in("ls -la", "/elsewhere")); strings.Contains(out, "decision") {
		t.Errorf("a command outside the workspace was approved: %s", out)
	}
	// Anything tok doesn't rewrite -> {} no-op, leaving Antigravity's normal auto-run decision alone.
	for _, cmd := range []string{"cd /tmp", "tok git status", "git status | grep x"} {
		p := `{"toolCall":{"args":{"CommandLine":"` + cmd + `"}}}`
		if got := BuildAntigravityHookOutput(p); got != "{}" {
			t.Errorf("expected {} no-op for %q, got %q", cmd, got)
		}
	}
	if got := BuildAntigravityHookOutput("not json"); got != "{}" {
		t.Errorf("malformed = %q", got)
	}
}

func TestBuildWindsurfGuard(t *testing.T) {
	msg, block := BuildWindsurfGuard(`{"tool_info":{"command_line":"git status"}}`)
	if !block || !strings.Contains(msg, "tok git status") {
		t.Errorf("git status = %q block=%v", msg, block)
	}
	if m, b := BuildWindsurfGuard(`{"tool_info":{"command_line":"cd api && npm ci"}}`); !b || !strings.Contains(m, "cd api && tok npm ci") {
		t.Errorf("compound = %q block=%v", m, b)
	}
	for _, cmd := range []string{"cd /tmp", "tok git status", "git status | grep x"} {
		if _, b := BuildWindsurfGuard(`{"tool_info":{"command_line":"` + cmd + `"}}`); b {
			t.Errorf("expected no block for %q", cmd)
		}
	}
	if _, b := BuildWindsurfGuard("not json"); b {
		t.Error("malformed should not block")
	}
}

// A guard doesn't block a command that runs tok already.
func TestGuardsAcceptWhatTheySuggest(t *testing.T) {
	for _, cmd := range []string{"tok git diff > a.txt", "(tok git status)", "tok git diff | tail -3"} {
		if msg, block := BuildWindsurfGuard(`{"tool_info":{"command_line":"` + cmd + `"}}`); block {
			t.Errorf("Windsurf's guard blocked %q: %s", cmd, msg)
		}
		if out := BuildCursorHookOutput(`{"command":"` + cmd + `"}`); strings.Contains(out, "deny") {
			t.Errorf("Cursor's guard blocked %q: %s", cmd, out)
		}
	}
}
