package install

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Kevalgor12/tok-proxy/internal/constants"
	"github.com/Kevalgor12/tok-proxy/internal/hook"
	"github.com/Kevalgor12/tok-proxy/internal/store"
)

// sandbox gives the test a home folder of its own, with the given folders in it. No AI tool is
// on its PATH.
func sandbox(t *testing.T, folders ...string) (home string, s *store.Store) {
	home = t.TempDir()
	for name, value := range map[string]string{
		"HOME": home, "USERPROFILE": home, "APPDATA": filepath.Join(home, "AppData"),
		"TOK_HOME": t.TempDir(), "CLAUDE_CONFIG_DIR": "", "PATH": "",
	} {
		t.Setenv(name, value)
	}
	for _, dir := range folders {
		if err := os.MkdirAll(filepath.Join(home, dir), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	return home, store.Open()
}

func write(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

// read returns the text of a file, or "" when there is none.
func read(path string) string {
	b, _ := os.ReadFile(path)
	return string(b)
}

func initTools(s *store.Store, tools ...string) (string, int) {
	return RunInit(s, InitOptions{Tools: tools})
}

func uninstallTools(s *store.Store, tools ...string) (string, int) {
	return RunInit(s, InitOptions{Tools: tools, Uninstall: true})
}

func TestClaudeSettingsComeBackAsTheyWere(t *testing.T) {
	const user = `{
    "model": "opus",
    "env": {
        "Z_FIRST": "a <b> & c",
        "A_SECOND": 12345678901234567890
    },
    "permissions": {
        "deny": [
            "Read(./.env)"
        ]
    },
    "hooks": {
        "PreToolUse": [
            {
                "matcher": "Bash",
                "hooks": [
                    {
                        "type": "command",
                        "command": "/opt/othertool hook claude"
                    }
                ]
            }
        ],
        "SessionStart": [
            {
                "hooks": [
                    {
                        "type": "command",
                        "command": "echo hi"
                    }
                ]
            }
        ]
    }
}
`
	for name, before := range map[string]string{
		"with hooks": user,
		"no hooks":   "{\n  \"model\": \"opus\"\n}",
		"CRLF lines": "{\r\n\t\"model\": \"opus\"\r\n}\r\n",
		"empty":      "{}\n",
	} {
		t.Run(name, func(t *testing.T) {
			home, s := sandbox(t, ".claude")
			file := filepath.Join(home, ".claude", "settings.json")
			write(t, file, before)

			if out, code := initTools(s, "claude"); code != 0 || !strings.Contains(out, "automatic  installed") {
				t.Fatalf("init, exit code %d:\n%s", code, out)
			}
			found, err := hook.ReadRegistered(filepath.Dir(file))
			if err != nil || !strings.HasSuffix(found.PreToolUse, " hook claude") || !strings.HasSuffix(found.SessionStart, " hook session-start") {
				t.Fatalf("registered %+v, %v", found, err)
			}
			if v, _ := s.GetMeta("hook_version"); v != constants.Version {
				t.Errorf("hook_version = %q", v)
			}
			after := read(file)
			if out, _ := initTools(s, "claude"); !strings.Contains(out, "up to date") || read(file) != after {
				t.Errorf("a second init changed the settings:\n%s\n%s", out, read(file))
			}
			if out, code := uninstallTools(s); code != 0 || !strings.HasPrefix(out, "Removed:\n  - "+file) {
				t.Errorf("uninstall, exit code %d:\n%s", code, out)
			}
			if got := read(file); got != before {
				t.Errorf("settings after uninstall:\n%s\nwant:\n%s", got, before)
			}
			if out, code := uninstallTools(s); code != 0 || out != "Nothing to uninstall." {
				t.Errorf("second uninstall, exit code %d:\n%s", code, out)
			}
		})
	}
}

func TestClaudeHooksOfEarlierVersions(t *testing.T) {
	home, s := sandbox(t, ".claude")
	file := filepath.Join(home, ".claude", "settings.json")
	write(t, filepath.Join(home, ".claude", "hooks", "tok-rewrite.sh"), "old")
	write(t, file, "\xef\xbb\xbf"+`{"hooks": {
		"PreToolUse": [
			{"matcher": "Bash|Task", "hooks": [
				{"type": "command", "command": "~/.claude/hooks/tok-rewrite.sh", "timeout": 5},
				{"type": "command", "command": "echo mine"}]},
			{"matcher": "Bash", "hooks": [{"type": "command", "command": "\"C:/Program Files/tok/tok.exe\" hook claude"}]}],
		"SessionStart": [
			{"hooks": [{"type": "command", "command": "/old/tok-linux-x64 hook session-start"}]},
			{"hooks": [{"type": "command", "command": "tok hook session-start"}]}],
		"PostToolUse": [{"hooks": [{"type": "command", "command": "~/.claude/hooks/tok-usage.sh"}]}]}}`)

	if out, code := initTools(s, "claude"); code != 0 || !strings.Contains(out, "updated") {
		t.Fatalf("init, exit code %d:\n%s", code, out)
	}
	got := read(file)
	for text, times := range map[string]int{
		" hook claude": 1, " hook session-start": 1, "tok-rewrite.sh": 0, "tok-usage.sh": 0, "PostToolUse": 0,
		"echo mine": 1, `"Bash|Task"`: 1, `"timeout": 5`: 1,
	} {
		if n := strings.Count(got, text); n != times {
			t.Errorf("%q is there %d times, want %d:\n%s", text, n, times, got)
		}
	}
	if read(filepath.Join(home, ".claude", "hooks", "tok-rewrite.sh")) != "" {
		t.Error("the old script is still there")
	}
}

// Settings that tok can't make sense of may hold anything, so they stay as they are.
func TestUnreadableSettingsStay(t *testing.T) {
	files := map[string]string{
		"claude": ".claude/settings.json", "antigravity": ".gemini/config/hooks.json",
		"cursor": ".cursor/hooks.json", "windsurf": ".codeium/windsurf/hooks.json",
	}
	for name, text := range map[string]string{
		"comment":        "{\n  // my rules\n  \"permissions\": {\"deny\": [\"Bash(rm:*)\"]}\n}",
		"trailing comma": "{\n  \"permissions\": {\"deny\": [\"Bash(rm:*)\"]},\n}",
		"not an object":  "[]",
		"wrong type":     `{"hooks": "none", "tok": 1}`,
	} {
		for tool, path := range files {
			if tool == "antigravity" && name == "wrong type" {
				continue // its file has no "hooks"
			}
			t.Run(tool+", "+name, func(t *testing.T) {
				home, s := sandbox(t, ".claude", ".cursor", ".codeium/windsurf")
				file := filepath.Join(home, path)
				write(t, file, text)
				out, code := RunInit(s, InitOptions{Tools: []string{tool}, Enforce: true})
				if code != 1 || !strings.Contains(out, "FAIL") || !strings.Contains(out, file) {
					t.Errorf("init, exit code %d:\n%s", code, out)
				}
				if v, ok := s.GetMeta("hook_version"); ok {
					t.Errorf("a failed init recorded version %q", v)
				}
				out, code = uninstallTools(s, tool)
				if code != 1 || !strings.Contains(out, "Could not remove tok from:") || !strings.Contains(out, file) {
					t.Errorf("uninstall, exit code %d:\n%s", code, out)
				}
				if got := read(file); got != text {
					t.Errorf("the file changed:\n%s", got)
				}
			})
		}
	}
}

func TestReadOnlySettingsStay(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root can write to every file")
	}
	home, s := sandbox(t, ".claude")
	file := filepath.Join(home, ".claude", "settings.json")
	write(t, file, "{}")
	if err := os.Chmod(file, 0o444); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(file, 0o644) })
	if out, code := initTools(s); code != 1 || !strings.Contains(out, "FAIL") || read(file) != "{}" {
		t.Errorf("init, exit code %d:\n%s", code, out)
	}
	if left, _ := filepath.Glob(filepath.Join(home, ".claude", ".tok-*")); len(left) > 0 {
		t.Errorf("files left behind: %v", left)
	}
}

func TestRulesFileKeepsTheUsersText(t *testing.T) {
	rule := ruleStart + "\n" + ruleText + "\n" + ruleEnd
	for name, tc := range map[string]struct{ before, with, without string }{
		"no file":        {"", rule + "\n", ""},
		"own rules":      {"# Mine\n\nWrite tests.\n", "# Mine\n\nWrite tests.\n\n" + rule + "\n", "# Mine\n\nWrite tests.\n"},
		"old rule":       {"# Mine\n\n" + ruleStart + "\nold\n" + ruleEnd + "\n\n# More\n", "# Mine\n\n" + rule + "\n\n# More\n", "# Mine\n\n# More\n"},
		"end is missing": {"# Mine\n\n" + ruleStart + "\nold\n\n# More\n", "# Mine\n\n" + rule + "\nold\n\n# More\n", "# Mine\n\nold\n\n# More\n"},
	} {
		t.Run(name, func(t *testing.T) {
			home, s := sandbox(t, ".codeium/windsurf")
			file := filepath.Join(home, ".codeium", "windsurf", "memories", "global_rules.md")
			if tc.before != "" {
				write(t, file, tc.before)
			}
			if out, code := initTools(s); code != 0 || !strings.Contains(out, "guided") || read(file) != tc.with {
				t.Errorf("init, exit code %d:\n%s\n%s", code, out, read(file))
			}
			if out, _ := initTools(s); !strings.Contains(out, "up to date") {
				t.Errorf("second init:\n%s", out)
			}
			if out, code := uninstallTools(s); code != 0 || read(file) != tc.without {
				t.Errorf("uninstall, exit code %d:\n%s\n%s", code, out, read(file))
			}
		})
	}
}

func TestUninstallOnlyTheToolsNamed(t *testing.T) {
	const (
		claude      = ".claude/settings.json"
		cursor      = ".cursor/hooks.json"
		copilot     = ".copilot/instructions/tok.instructions.md"
		gemini      = ".gemini/GEMINI.md"
		windsurf    = ".codeium/windsurf/memories/global_rules.md"
		guard       = ".codeium/windsurf/hooks.json"
		devin       = ".devin/global_rules.md"
		cline       = ".cline/rules/tok.md"
		roo         = ".roo/rules/tok.md"
		antigravity = ".gemini/config/hooks.json"
	)
	files := []string{claude, cursor, copilot, gemini, windsurf, guard, devin, cline, roo, antigravity}
	for tools, tc := range map[string]struct {
		changed []string
		says    string
	}{
		"claude":         {[]string{claude}, ""}, // Cursor still has its guard
		"cursor":         {[]string{cursor}, "tok init --uninstall --claude"},
		"claude cursor":  {[]string{claude, cursor}, ""},
		"copilot":        {[]string{copilot}, ""},
		"gemini":         {[]string{gemini}, ""},
		"windsurf":       {[]string{windsurf, guard, devin}, ""},
		"cline":          {[]string{cline, roo}, ""},
		"antigravity":    {[]string{antigravity}, ""},
		"gemini copilot": {[]string{copilot, gemini}, ""},
		"":               {files, ""},
	} {
		t.Run("tools "+tools, func(t *testing.T) {
			home, s := sandbox(t, ".claude", ".cursor", ".gemini/antigravity", ".codeium/windsurf", ".devin", ".cline", ".roo", ".copilot")
			if out, code := RunInit(s, InitOptions{Enforce: true}); code != 0 {
				t.Fatalf("init:\n%s", out)
			}
			initTools(s, "gemini") // not on the PATH, so only by name
			before := map[string]string{}
			for _, f := range files {
				if before[f] = read(filepath.Join(home, f)); before[f] == "" {
					t.Fatalf("init wrote nothing to %s", f)
				}
			}

			out, code := uninstallTools(s, strings.Fields(tools)...)
			var changed []string
			for _, f := range files {
				if read(filepath.Join(home, f)) != before[f] {
					changed = append(changed, f)
				}
			}
			if !slices.Equal(slices.Sorted(slices.Values(changed)), slices.Sorted(slices.Values(tc.changed))) {
				t.Errorf("changed %v, want %v", changed, tc.changed)
			}
			if code != 0 || !strings.HasPrefix(out, "Removed:") || strings.Count(out, "  - ") != len(tc.changed) {
				t.Errorf("exit code %d, and the output does not list %d removals:\n%s", code, len(tc.changed), out)
			}
			if tc.says == "" && strings.Contains(out, "\n\n") || !strings.Contains(out, tc.says) {
				t.Errorf("note about the shared hook, want %q:\n%s", tc.says, out)
			}
		})
	}
}

// Cursor reads the hook in Claude Code's settings.
func TestUninstallTellsAboutTheSharedHook(t *testing.T) {
	const note = "Cursor used the same hook"
	_, s := sandbox(t, ".claude", ".cursor")
	initTools(s)
	if out, _ := uninstallTools(s, "cursor"); !strings.Contains(out, "Nothing to uninstall.") || !strings.Contains(out, "tok init --uninstall --claude") {
		t.Errorf("uninstall --cursor:\n%s", out)
	}
	if out, _ := uninstallTools(s, "claude"); !strings.Contains(out, note) {
		t.Errorf("uninstall --claude:\n%s", out)
	}

	_, s = sandbox(t, ".claude")
	initTools(s)
	if cursor := Statuses()[1]; cursor.Tool != "Cursor" || cursor.Mode != "" {
		t.Errorf("Cursor isn't on this computer, but its status is %+v", cursor)
	}
	if out, _ := uninstallTools(s, "claude"); strings.Contains(out, note) {
		t.Errorf("uninstall --claude without Cursor:\n%s", out)
	}
	if out, _ := initTools(s, "cursor"); !strings.Contains(out, "Cursor          automatic  installed") {
		t.Errorf("init --cursor without Cursor:\n%s", out)
	}
}

func TestInitSetsUpWhatItFinds(t *testing.T) {
	home, s := sandbox(t, ".claude", ".cursor", ".devin", ".vscode/extensions/saoudrizwan.claude-dev-3.1.0")
	modes := func() string {
		var all []string
		for _, t := range Statuses() {
			if t.Err != nil {
				all = append(all, t.Err.Error())
			}
			if t.Mode != "" {
				all = append(all, t.Tool+" "+t.Mode)
			}
		}
		return strings.Join(all, ", ")
	}
	if got := modes(); got != "" {
		t.Errorf("status before init: %s", got)
	}
	if out, code := initTools(s); code != 0 {
		t.Fatalf("init:\n%s", out)
	}
	if got := modes(); got != "Claude Code automatic, Cursor automatic, Devin Desktop guided, Cline guided" {
		t.Errorf("status after init: %s", got)
	}

	// An option for two tools means the one that is there, and a tool that isn't found is set
	// up when it is named.
	initTools(s, "windsurf", "copilot")
	if read(filepath.Join(home, ".codeium", "windsurf", "memories", "global_rules.md")) != "" {
		t.Error("Windsurf was set up, though only Devin Desktop is there")
	}
	if got := read(filepath.Join(home, ".copilot", "instructions", "tok.instructions.md")); !strings.HasPrefix(got, "---\napplyTo: \"**\"\n---\n") {
		t.Errorf("Copilot's instructions: %q", got)
	}

	// The guard goes again with the next init that doesn't ask for it.
	guard := filepath.Join(home, ".cursor", "hooks.json")
	RunInit(s, InitOptions{Tools: []string{"cursor"}, Enforce: true})
	if !strings.Contains(read(guard), " hook cursor") || !strings.Contains(read(guard), `"version": 1`) {
		t.Errorf("guard: %s", read(guard))
	}
	if got := modes(); !strings.Contains(got, "Claude Code automatic, Cursor enforced") {
		t.Errorf("status with the hook and the guard: %s", got)
	}
	uninstallTools(s, "claude")
	if got := modes(); !strings.Contains(got, "Cursor enforced") {
		t.Errorf("status with the guard alone: %s", got)
	}
	initTools(s, "cursor")
	if strings.Contains(read(guard), "tok") {
		t.Errorf("the guard is still there: %s", read(guard))
	}
}

func TestOldFilesGo(t *testing.T) {
	old := []string{
		".claude/hooks/tok-usage.sh", ".cursor/rules/tok.mdc", ".cursor/hooks/tok-rewrite.sh", ".gemini/tok-awareness.md",
		".cline/tok-awareness.md", ".codeium/windsurf/tok-awareness.md", "AppData/Code/User/tok-awareness.md", ".config/Code/User/tok-awareness.md",
	}
	settings := map[string][2]string{
		".gemini/settings.json": {`{"hooks":{"BeforeTool":[{"id":"tok-rewrite"}]},"theme":"x"}`, "{\n  \"theme\": \"x\"\n}"},
		".cursor/hooks.json":    {`{"version":1,"hooks":{"preToolUse":[{"id":"tok-rewrite"},{"command":"mine"}]}}`, "mine"},
		".gemini/AGENTS.md":     {"Mine.\n\n" + ruleStart + "\nold\n" + ruleEnd + "\n", "Mine.\n"},
	}
	for name, run := range map[string]func(*store.Store) (string, int){
		"init":      func(s *store.Store) (string, int) { return initTools(s) },
		"uninstall": func(s *store.Store) (string, int) { return uninstallTools(s) },
	} {
		t.Run(name, func(t *testing.T) {
			home, s := sandbox(t)
			for _, f := range old {
				write(t, filepath.Join(home, f), "old")
			}
			for f, text := range settings {
				write(t, filepath.Join(home, f), text[0])
			}
			if out, code := run(s); code != 0 {
				t.Fatalf("exit code %d:\n%s", code, out)
			}
			for _, f := range old {
				if read(filepath.Join(home, f)) != "" {
					t.Errorf("%s is still there", f)
				}
			}
			for f, text := range settings {
				if got := read(filepath.Join(home, f)); !strings.Contains(got, text[1]) || strings.Contains(got, "tok") {
					t.Errorf("%s = %s", f, got)
				}
			}
		})
	}
}

// Claude Code can keep its settings elsewhere. Cursor still reads them from the home folder.
func TestClaudeConfigDir(t *testing.T) {
	home, s := sandbox(t, ".cursor")
	dir := filepath.Join(t.TempDir(), "claude")
	t.Setenv("CLAUDE_CONFIG_DIR", dir)
	write(t, filepath.Join(dir, "settings.json"), "{}")
	if out, code := initTools(s); code != 0 {
		t.Fatalf("init:\n%s", out)
	}
	for _, file := range []string{filepath.Join(dir, "settings.json"), filepath.Join(home, ".claude", "settings.json")} {
		if !strings.Contains(read(file), " hook claude") {
			t.Errorf("no hook in %s", file)
		}
	}
	if out, _ := uninstallTools(s, "claude"); strings.Contains(out, "Cursor") {
		t.Errorf("Cursor has settings of its own:\n%s", out)
	}
	uninstallTools(s)
	if got := read(filepath.Join(home, ".claude", "settings.json")); got != "{}\n" {
		t.Errorf("settings for Cursor after uninstall: %q", got)
	}
}

func TestStatusNamesTheCommand(t *testing.T) {
	home, _ := sandbox(t, ".claude")
	write(t, filepath.Join(home, ".claude", "settings.json"),
		`{"hooks":{"PreToolUse":[{"matcher":"Bash","hooks":[{"command":"other hook claude"},{"command":"\"/my apps/tok\" hook claude"}]}]}}`)
	st := Statuses()[0]
	if st.Mode != Automatic || hook.Program(st.Command) != "/my apps/tok" {
		t.Errorf("status = %+v", st)
	}
}
