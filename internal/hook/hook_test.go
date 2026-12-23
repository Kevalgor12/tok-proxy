package hook

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The hook reads Claude Code's settings, so tests point it at empty folders.
func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "tok-hook")
	if err != nil {
		panic(err)
	}
	managedDir = filepath.Join(dir, "managed")
	systemPolicies = func() ([]settings, error) { return nil, nil }
	os.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(dir, "claude"))
	os.Setenv("CLAUDE_PROJECT_DIR", "")
	code := m.Run()
	os.RemoveAll(dir)
	os.Exit(code)
}

func TestBuildClaudeHookOutputRewrites(t *testing.T) {
	out, ok := BuildClaudeHookOutput(`{"tool_name":"Bash","tool_input":{"command":"git status"}}`)
	if !ok {
		t.Fatal("expected a rewrite for git status")
	}
	if !strings.Contains(out, `"command":"tok git status"`) {
		t.Errorf("missing rewritten command:\n%s", out)
	}
}

func TestBuildClaudeHookOutputSubagentSkipsCache(t *testing.T) {
	out, ok := BuildClaudeHookOutput(`{"tool_name":"Bash","agent_id":"a1b2","tool_input":{"command":"git status"}}`)
	if !ok || !strings.Contains(out, `"command":"tok --no-cache git status"`) {
		t.Errorf("subagent command should skip the cache:\n%s", out)
	}
	out, _ = BuildClaudeHookOutput(`{"tool_name":"Bash","agent_type":"general-purpose","tool_input":{"command":"git status"}}`)
	if strings.Contains(out, "--no-cache") {
		t.Errorf("main agent command should use the cache:\n%s", out)
	}
}

func TestBuildClaudeHookOutputPassThrough(t *testing.T) {
	cases := map[string]string{
		"non-Bash tool": `{"tool_name":"Read","tool_input":{"file":"x"}}`,
		"pipeline":      `{"tool_name":"Bash","tool_input":{"command":"git log | grep fix"}}`,
		"background":    `{"tool_name":"Bash","tool_input":{"command":"npm test","run_in_background":true}}`,
		"no rule":       `{"tool_name":"Bash","tool_input":{"command":"whoami"}}`,
		"bad json":      `not json`,
	}
	for name, payload := range cases {
		if _, ok := BuildClaudeHookOutput(payload); ok {
			t.Errorf("%s: expected pass-through (no output)", name)
		}
	}
}

func TestProbeClaudeHook(t *testing.T) {
	pass, rewrite, reason := ProbeClaudeHook()
	if !pass {
		t.Fatalf("probe failed: %s", reason)
	}
	if rewrite != "tok git status" {
		t.Errorf("probe rewrite = %q, want %q", rewrite, "tok git status")
	}
}

func TestDebugLogRotates(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("TOK_HOME", dir)
	if err := os.WriteFile(filepath.Join(dir, "hook-debug"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	big := make([]byte, hookLogMaxBytes+10)
	if err := os.WriteFile(filepath.Join(dir, "hook.log"), big, 0o644); err != nil {
		t.Fatal(err)
	}
	DebugLog(`{"tool_name":"Bash","tool_input":{"command":"git status --short"}}`, true)
	got, _ := os.ReadFile(filepath.Join(dir, "hook.log"))
	if !strings.Contains(string(got), "tool=Bash rewrote=true prog=git") || len(got) > 200 {
		t.Errorf("hook.log after rotation = %q", got)
	}
	if strings.Contains(string(got), "--short") {
		t.Error("the log must not record command arguments")
	}
	if info, err := os.Stat(filepath.Join(dir, "hook.log.1")); err != nil || info.Size() != int64(len(big)) {
		t.Errorf("old log not kept as hook.log.1: %v", err)
	}
}
