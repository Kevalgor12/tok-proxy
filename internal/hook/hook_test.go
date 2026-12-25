package hook

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/Kevalgor12/tok-proxy/internal/util"
)

// The hook reads the settings of tok and Claude Code, so tests point it at empty folders.
func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "tok-hook")
	if err != nil {
		panic(err)
	}
	managedDir = filepath.Join(dir, "managed")
	systemPolicies = func() ([]settings, error) { return nil, nil }
	os.Setenv("TOK_HOME", filepath.Join(dir, "tok"))
	os.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(dir, "claude"))
	os.Setenv("CLAUDE_PROJECT_DIR", "")
	util.SelfName = func() string { return "tok" }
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

// When the PATH doesn't lead to tok, the command names it in full.
func TestHooksWithoutTokOnPath(t *testing.T) {
	old := util.SelfName
	defer func() { util.SelfName = old }()
	name := "/home/me/.local/bin/tok"
	util.SelfName = func() string { return name }

	const claude, cursor = `{"tool_name":"Bash","tool_input":{"command":"cd a && git status"}}`, `{"tool_name":"Shell","tool_input":{"command":"git status"}}`
	const antigravity = `{"toolCall":{"args":{"CommandLine":"git status"}}}`
	if out, _ := BuildClaudeHookOutput(claude); !strings.Contains(out, `"command":"cd a && /home/me/.local/bin/tok git status"`) {
		t.Errorf("Claude Code: %s", out)
	}
	if out, _ := BuildClaudeHookOutput(cursor); !strings.Contains(out, `"command":"/home/me/.local/bin/tok git status"`) {
		t.Errorf("Cursor: %s", out)
	}
	if out := BuildAntigravityHookOutput(antigravity); !strings.Contains(out, `"CommandLine":"/home/me/.local/bin/tok git status"`) {
		t.Errorf("Antigravity: %s", out)
	}
	if msg, block := BuildWindsurfGuard(`{"tool_info":{"command_line":"/home/me/.local/bin/tok git status"}}`); block {
		t.Errorf("Windsurf's guard blocked the command it asks for: %s", msg)
	}
	if pass, _, reason := ProbeClaudeHook(); !pass {
		t.Error("probe:", reason)
	}

	// PowerShell takes a name in quotes for text. Claude Code's shell is always a POSIX one.
	name = `"C:/Users/Jo Doe/.local/bin/tok.exe"`
	if out, _ := BuildClaudeHookOutput(claude); !strings.Contains(out, `cd a && \"C:/Users/Jo Doe/.local/bin/tok.exe\" git status`) {
		t.Errorf("Claude Code: %s", out)
	}
	_, inCursor := BuildClaudeHookOutput(cursor)
	inAntigravity := BuildAntigravityHookOutput(antigravity) != "{}"
	if want := runtime.GOOS != "windows"; inCursor != want || inAntigravity != want {
		t.Errorf("with a name in quotes: Cursor %v, Antigravity %v, want %v", inCursor, inAntigravity, want)
	}
}

// The hooks don't touch what the user has excluded in the config.
func TestHooksLeaveExcludedCommandsAlone(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("TOK_HOME", dir)
	if err := os.WriteFile(filepath.Join(dir, "config.json"), []byte(`{"excludeCommands": ["git"]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	const claude, antigravity, windsurf = `{"tool_name":"Bash","tool_input":{"command":"%s"}}`, `{"toolCall":{"args":{"CommandLine":"%s"}}}`, `{"tool_info":{"command_line":"%s"}}`
	with := func(payload, cmd string) string { return strings.Replace(payload, "%s", cmd, 1) }
	if out, _ := BuildClaudeHookOutput(with(claude, "git status && ls")); !strings.Contains(out, `"command":"git status && tok --no-cache ls"`) {
		t.Errorf("Claude Code: %s", out)
	}
	if out, ok := BuildClaudeHookOutput(with(claude, "git status")); ok {
		t.Errorf("Claude Code: %s", out)
	}
	if out := BuildAntigravityHookOutput(with(antigravity, "git status")); out != "{}" {
		t.Errorf("Antigravity: %s", out)
	}
	if out := BuildCursorHookOutput(`{"command":"git status"}`); !strings.Contains(out, `"allow"`) {
		t.Errorf("Cursor's guard: %s", out)
	}
	if msg, block := BuildWindsurfGuard(with(windsurf, "git status")); block {
		t.Errorf("Windsurf's guard: %s", msg)
	}
	if out, ok := SelfTestClaudeHookOutput(with(claude, "git status")); !ok {
		t.Errorf("the self-test depends on the config: %s", out)
	}
}

// Claude Code takes exit code 1 of grep for "no match", but of tok for an error. Cursor makes no
// difference between them.
func TestExitCodeOfGrep(t *testing.T) {
	if out, _ := BuildClaudeHookOutput(`{"tool_name":"Bash","tool_input":{"command":"grep -rn TODO ."}}`); !strings.Contains(out, `"command":"tok --exit-zero grep -rn TODO ."`) {
		t.Errorf("Claude Code: %s", out)
	}
	if out, _ := BuildClaudeHookOutput(`{"tool_name":"Shell","tool_input":{"command":"grep -rn TODO ."}}`); !strings.Contains(out, `"command":"tok grep -rn TODO ."`) {
		t.Errorf("Cursor: %s", out)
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

func TestHookCommandsOfTok(t *testing.T) {
	self := util.SelfPath()
	for command, want := range map[string]struct {
		claude, session, any bool
		program              string
	}{
		self + " hook claude":                              {claude: true, any: true},
		"tok hook claude":                                  {claude: true, any: true, program: "tok"},
		"/usr/local/bin/tok hook claude":                   {claude: true, any: true, program: "/usr/local/bin/tok"},
		`"C:/Program Files/tok.exe" hook claude`:           {claude: true, any: true, program: "C:/Program Files/tok.exe"},
		`C:\bin\TOK.EXE hook claude`:                       {claude: true, any: true, program: `C:\bin\TOK.EXE`},
		"/tmp/tok-linux-arm64 hook session-start":          {session: true, any: true, program: "/tmp/tok-linux-arm64"},
		"~/.claude/hooks/tok-rewrite.sh":                   {claude: true, any: true, program: "~/.claude/hooks/tok-rewrite.sh"},
		"tok hook cursor":                                  {any: true, program: "tok"},
		"/opt/othertool hook claude":                       {program: "/opt/othertool"},
		"mytok hook claude":                                {program: "mytok"},
		"tokens hook claude":                               {program: "tokens"},
		"/home/me/tok/scripts/rewrite.sh":                  {program: "/home/me/tok/scripts/rewrite.sh"},
		"npx some-hook claude":                             {program: "npx"},
		"":                                                 {},
		"echo 'remember to install the hook claude needs'": {program: "echo"},
	} {
		if got := IsClaudeHook(command); got != want.claude {
			t.Errorf("IsClaudeHook(%q) = %v", command, got)
		}
		if got := IsTokHook(command, "session-start"); got != want.session {
			t.Errorf("IsTokHook(%q, session-start) = %v", command, got)
		}
		if got := IsTokCommand(command); got != want.any {
			t.Errorf("IsTokCommand(%q) = %v", command, got)
		}
		if got := Program(command); want.program != "" && got != want.program {
			t.Errorf("Program(%q) = %q, want %q", command, got, want.program)
		}
	}
}

func TestReadRegistered(t *testing.T) {
	dir := t.TempDir()
	if found, err := ReadRegistered(dir); err != nil || found != (Registered{}) {
		t.Errorf("without settings: %+v, %v", found, err)
	}
	for text, want := range map[string]Registered{
		"": {}, "{}": {},
		"\xef\xbb\xbf" + `{"hooks": {
			"PreToolUse": [{"matcher": "Edit", "hooks": [{"command": "lint hook claude"}]}, {"matcher": "Bash", "hooks": [{"command": "tok hook claude"}]}],
			"SessionStart": [{"hooks": [{"command": "echo hi"}, {"command": "tok hook session-start"}]}]}}`: {"tok hook claude", "tok hook session-start"},
	} {
		if err := os.WriteFile(filepath.Join(dir, "settings.json"), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
		if found, err := ReadRegistered(dir); err != nil || found != want {
			t.Errorf("%s\ngives %+v, %v", text, found, err)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "settings.json"), []byte("{\n\"hooks\": {},\n}"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadRegistered(dir); err == nil || !strings.Contains(err.Error(), "settings.json: line 3 is not valid JSON") {
		t.Errorf("broken settings: %v", err)
	}
}
