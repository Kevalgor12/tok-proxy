package install

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Kevalgor12/tok-proxy/internal/hook"
	"github.com/Kevalgor12/tok-proxy/internal/store"
)

func TestGenerators(t *testing.T) {
	md := GenerateAwarenessMd("9.9.9")
	if !strings.Contains(md, "tok-hook-version: 9.9.9") || !strings.Contains(md, "tok git <args>") {
		t.Errorf("awareness md = %q", md)
	}
}

func TestUpsertHookCommand(t *testing.T) {
	// Fresh array: installs.
	arr, st := upsertHookCommand(nil, "BIN hook claude")
	if st != "installed" || len(arr) != 1 || str(arr[0].(map[string]any)["command"]) != "BIN hook claude" {
		t.Fatalf("install = %q %#v", st, arr)
	}
	// Same command again: skipped.
	if _, st := upsertHookCommand(arr, "BIN hook claude"); st != "skipped" {
		t.Errorf("skipped expected, got %q", st)
	}
	// Legacy + duplicate ours + an unrelated entry: updates the first, drops the duplicate,
	// keeps the unrelated one.
	mixed := []any{
		map[string]any{"type": "command", "command": "~/.cursor/hooks/tok-rewrite.sh"},
		map[string]any{"type": "command", "command": "echo unrelated"},
		map[string]any{"type": "command", "command": "/abs/tok hook claude"},
	}
	out, st := upsertHookCommand(mixed, "NEW hook claude")
	if st != "updated" || len(out) != 2 {
		t.Fatalf("updated = %q len=%d", st, len(out))
	}
	if str(out[0].(map[string]any)["command"]) != "NEW hook claude" {
		t.Errorf("first not updated: %#v", out[0])
	}
	for _, e := range out {
		if strings.Contains(str(e.(map[string]any)["command"]), "tok-rewrite.sh") {
			t.Errorf("legacy entry not collapsed: %#v", out)
		}
	}
}

func TestInitClaudeRoundTrip(t *testing.T) {
	tempHome := t.TempDir()
	t.Setenv("USERPROFILE", tempHome)
	t.Setenv("HOME", tempHome)
	t.Setenv("APPDATA", filepath.Join(tempHome, "AppData", "Roaming"))
	t.Setenv("TOK_HOME", t.TempDir())
	if err := os.MkdirAll(filepath.Join(tempHome, ".claude"), 0o755); err != nil {
		t.Fatal(err)
	}

	s := store.Open()
	if out := RunInit(s, InitOptions{Claude: true}); !strings.Contains(out, "Claude Code") || !strings.Contains(out, "[transparent]") {
		t.Errorf("init = %q", out)
	}
	if cmd := hook.ReadRegisteredClaudeCommand(); !strings.Contains(cmd, "hook claude") {
		t.Errorf("registered command = %q", cmd)
	}
	settings, _ := os.ReadFile(filepath.Join(tempHome, ".claude", "settings.json"))
	if !strings.Contains(string(settings), "hook claude") || !strings.Contains(string(settings), `"matcher": "Bash"`) {
		t.Errorf("settings.json = %q", settings)
	}
	if cmd := hook.ReadRegisteredSessionStartCommand(); !strings.Contains(cmd, "hook session-start") {
		t.Errorf("session hook = %q", cmd)
	}
	// Running init again changes nothing and adds no duplicates.
	RunInit(s, InitOptions{Claude: true})
	again, _ := os.ReadFile(filepath.Join(tempHome, ".claude", "settings.json"))
	if string(again) != string(settings) || strings.Count(string(again), "session-start") != 1 {
		t.Errorf("second init changed settings:\n%s", again)
	}

	if out := RunInit(s, InitOptions{Show: true}); !strings.Contains(out, "Claude Code (hook)") {
		t.Errorf("show = %q", out)
	}

	if out := RunInit(s, InitOptions{Uninstall: true}); !strings.Contains(out, "Removed") {
		t.Errorf("uninstall = %q", out)
	}
	if cmd := hook.ReadRegisteredClaudeCommand(); cmd != "" {
		t.Errorf("hook should be gone, got %q", cmd)
	}
	if cmd := hook.ReadRegisteredSessionStartCommand(); cmd != "" {
		t.Errorf("session hook should be gone, got %q", cmd)
	}
	after, _ := os.ReadFile(filepath.Join(tempHome, ".claude", "settings.json"))
	if strings.Contains(string(after), "SessionStart") || strings.Contains(string(after), "PreToolUse") {
		t.Errorf("empty tok entries left behind:\n%s", after)
	}
}

func TestUpsertSessionStartHookKeepsUserHooks(t *testing.T) {
	entries := []any{
		map[string]any{"matcher": "startup", "hooks": []any{map[string]any{"type": "command", "command": "echo hi"}}},
		map[string]any{"hooks": []any{map[string]any{"type": "command", "command": "old/tok hook session-start"}}},
		map[string]any{"hooks": []any{map[string]any{"type": "command", "command": "tok hook session-start"}}},
	}
	out, changed := upsertSessionStartHook(entries, "NEW hook session-start")
	if !changed || len(out) != 2 {
		t.Fatalf("changed=%v entries=%d, want true and 2: %#v", changed, len(out), out)
	}
	user := out[0].(map[string]any)["hooks"].([]any)[0].(map[string]any)
	ours := out[1].(map[string]any)["hooks"].([]any)[0].(map[string]any)
	if user["command"] != "echo hi" || ours["command"] != "NEW hook session-start" {
		t.Errorf("unexpected entries: %#v", out)
	}
	if _, changed := upsertSessionStartHook(out, "NEW hook session-start"); changed {
		t.Error("a current entry should report no change")
	}
}

func TestUninstallOnlyTheToolsNamed(t *testing.T) {
	const (
		claude      = ".claude/settings.json"
		cursor      = ".cursor/hooks.json"
		copilot     = ".config/Code/User/tok-awareness.md"
		gemini      = ".gemini/tok-awareness.md"
		windsurf    = ".codeium/windsurf/memories/global_rules.md"
		guard       = ".codeium/windsurf/hooks.json"
		cline       = ".cline/tok-awareness.md"
		antigravity = ".gemini/config/hooks.json"
		oldRule     = ".gemini/AGENTS.md"
	)
	files := []string{claude, cursor, copilot, gemini, windsurf, guard, cline, antigravity, oldRule}
	for name, tc := range map[string]struct {
		opts    InitOptions
		changed []string
		says    string
	}{
		"claude":          {InitOptions{Claude: true}, []string{claude}, "Cursor reads this hook too"},
		"cursor":          {InitOptions{Cursor: true}, []string{cursor}, "tok init --uninstall --claude"},
		"claude, cursor":  {InitOptions{Claude: true, Cursor: true}, []string{claude, cursor}, ""},
		"copilot":         {InitOptions{Copilot: true}, []string{copilot}, ""},
		"gemini":          {InitOptions{Gemini: true}, []string{gemini}, ""},
		"windsurf":        {InitOptions{Windsurf: true}, []string{windsurf, guard}, ""},
		"cline":           {InitOptions{Cline: true}, []string{cline}, ""},
		"antigravity":     {InitOptions{Antigravity: true}, []string{antigravity, oldRule}, ""},
		"every tool":      {InitOptions{}, files, ""},
		"gemini, copilot": {InitOptions{Gemini: true, Copilot: true}, []string{copilot, gemini}, ""},
	} {
		t.Run(name, func(t *testing.T) {
			home := t.TempDir()
			for _, v := range []string{"HOME", "USERPROFILE"} {
				t.Setenv(v, home)
			}
			t.Setenv("APPDATA", filepath.Join(home, "AppData"))
			t.Setenv("TOK_HOME", t.TempDir())
			for _, dir := range []string{".claude", ".cursor", ".config/Code", ".gemini", ".codeium/windsurf", ".cline"} {
				if err := os.MkdirAll(filepath.Join(home, dir), 0o755); err != nil {
					t.Fatal(err)
				}
			}
			read := func() map[string]string {
				all := map[string]string{}
				for _, f := range files {
					b, _ := os.ReadFile(filepath.Join(home, f))
					all[f] = string(b)
				}
				return all
			}
			s := store.Open()
			RunInit(s, InitOptions{Enforce: true})
			upsertRulesBlock(filepath.Join(home, oldRule))
			before := read()
			for f, text := range before {
				if text == "" {
					t.Fatalf("init wrote nothing to %s", f)
				}
			}

			opts := tc.opts
			opts.Uninstall = true
			out := RunInit(s, opts)
			var changed []string
			for f, text := range read() {
				if text != before[f] {
					changed = append(changed, f)
				}
			}
			if want := slices.Sorted(slices.Values(tc.changed)); !slices.Equal(slices.Sorted(slices.Values(changed)), want) {
				t.Errorf("changed %v, want %v", changed, want)
			}
			if !strings.HasPrefix(out, "Removed:") || strings.Count(out, "  - ") != len(tc.changed) {
				t.Errorf("output does not list %d removals:\n%s", len(tc.changed), out)
			}
			if tc.says == "" && strings.Contains(out, "\n\n") || !strings.Contains(out, tc.says) {
				t.Errorf("note about the shared hook, want %q:\n%s", tc.says, out)
			}
		})
	}
}
