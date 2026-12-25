package doctor

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/Kevalgor12/tok-proxy/internal/config"
	"github.com/Kevalgor12/tok-proxy/internal/constants"
	"github.com/Kevalgor12/tok-proxy/internal/install"
	"github.com/Kevalgor12/tok-proxy/internal/store"
)

// sandbox gives the test a home folder of its own with Claude Code in it, and returns the path
// of its settings.
func sandbox(t *testing.T) (settings string) {
	home := t.TempDir()
	for name, value := range map[string]string{
		"HOME": home, "USERPROFILE": home, "APPDATA": filepath.Join(home, "AppData"),
		"TOK_HOME": t.TempDir(), "CLAUDE_CONFIG_DIR": "",
	} {
		t.Setenv(name, value)
	}
	settings = filepath.Join(home, ".claude", "settings.json")
	if err := os.MkdirAll(filepath.Dir(settings), 0o755); err != nil {
		t.Fatal(err)
	}
	return settings
}

func write(t *testing.T, path, text string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

func has(t *testing.T, name, out string, want ...string) {
	t.Helper()
	for _, w := range want {
		if !strings.Contains(out, w) {
			t.Errorf("%s lacks %q:\n%s", name, w, out)
		}
	}
}

func hasNot(t *testing.T, name, out string, bad ...string) {
	t.Helper()
	for _, b := range bad {
		if strings.Contains(out, b) {
			t.Errorf("%s has %q:\n%s", name, b, out)
		}
	}
}

func TestHookTest(t *testing.T) {
	settings := sandbox(t)
	out, code := RunHookTest()
	if code != 0 {
		t.Errorf("exit code %d", code)
	}
	has(t, "hook-test", out, "0 failed", "PASS  rewrites bare git status", "PASS  leaves cd alone",
		"PASS  no-op when already prefixed with tok", "Claude Code doesn't run the hook", "tok init --claude")

	write(t, settings, "{,}")
	out, _ = RunHookTest()
	has(t, "hook-test", out, "Can't tell whether Claude Code runs the hook", "line 1 is not valid JSON")

	write(t, settings, "\xef\xbb\xbf"+`{"hooks":{"PreToolUse":[{"matcher":"Bash","hooks":[{"type":"command","command":"\"/my apps/tok\" hook claude"}]}]}}`)
	out, _ = RunHookTest()
	has(t, "hook-test", out, `Testing hook: "/my apps/tok" hook claude`, "Claude Code runs the hook, as listed in")
}

func TestDoctorAndVerify(t *testing.T) {
	settings := sandbox(t)
	s := store.Open()
	doctor := func() string { return RunDoctor(s, config.Load()) }

	has(t, "doctor before init", doctor(), "WARN  Claude Code\n", "tok is not set up in it", "tok init --claude")
	has(t, "verify before init", RunVerify(s), "Claude Code     not set up, run: tok init --claude", "Cursor          not found", "Not set up yet, run: tok init")

	if out, code := install.RunInit(s, install.InitOptions{}); code != 0 {
		t.Fatalf("init:\n%s", out)
	}
	out := doctor()
	has(t, "doctor", out, "tok doctor - v"+constants.Version, "OK    Claude Code\n", "automatic, set up in ~", `rewrites "git status"`)
	hasNot(t, "doctor", out, "FAIL", "Hook debug log", "session hook", "Cursor")
	out = RunVerify(s)
	has(t, "verify", out, "OK    Claude Code     automatic  ~", "probe passed", "Set up by this version of tok")
	hasNot(t, "verify", out, "WARN", "FAIL")

	// The session hook is missing, and the program of the other hook is gone.
	write(t, settings, `{"hooks":{"PreToolUse":[{"matcher":"Bash","hooks":[{"type":"command","command":"\"`+filepath.ToSlash(filepath.Join(t.TempDir(), "tok"))+`\" hook claude"}]}]}}`)
	s.SetMeta("hook_version", "0.1.0")
	has(t, "doctor", doctor(), "FAIL  Claude Code\n", "which isn't there", "WARN  Claude Code session hook")
	has(t, "verify", RunVerify(s), "WARN: session hook missing", "WARN: set up by tok v0.1.0")

	write(t, settings, `{"hooks": {},}`)
	has(t, "doctor", doctor(), "FAIL  Claude Code\n", "tok can't read its settings", "line 1 is not valid JSON", "correct that file")
	has(t, "verify", RunVerify(s), "FAIL  Claude Code     unknown: ", "line 1 is not valid JSON")
}

func TestDoctorChecksTheData(t *testing.T) {
	sandbox(t)
	s := store.Open()
	write(t, filepath.Join(os.Getenv("TOK_HOME"), "hook-debug"), "")
	write(t, config.Path(), `{"cache": {"ttlMinutes": "9"}}`)
	has(t, "doctor", RunDoctor(s, config.Load()), "WARN  Hook debug log", "hook-debug to turn it off",
		"WARN  Config", `"cache.ttlMinutes" has the wrong type (string)`, "3 warnings")
}

func TestDoctorFindsEveryTokOnPath(t *testing.T) {
	name := "tok"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	dirs := []string{t.TempDir(), t.TempDir(), t.TempDir()}
	for _, dir := range dirs[:2] {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("x"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	first, second := filepath.Join(dirs[0], name), filepath.Join(dirs[1], name)
	if err := os.Link(first, filepath.Join(dirs[2], name)); err != nil {
		t.Fatal(err)
	}
	path := func(dirs ...string) { t.Setenv("PATH", strings.Join(dirs, string(os.PathListSeparator))) }

	path(dirs[2], "bin", dirs[0], dirs[2], dirs[1])
	if out := checkTokOnPath(); len(out) != 2 || out[1].level != "warn" || !strings.Contains(out[1].detail, "2 different programs") ||
		!strings.Contains(out[1].detail, second) || strings.Contains(out[1].detail, first) {
		t.Errorf("two programs: %+v", out)
	}
	path(dirs[0], dirs[2], dirs[0])
	if out := checkTokOnPath(); len(out) != 1 || out[0].level != "ok" || out[0].detail != first {
		t.Errorf("one program: %+v", out)
	}
}

func TestDoctorWithoutAShell(t *testing.T) {
	sandbox(t)
	t.Setenv("PATH", t.TempDir())
	c := checkShell()
	if git := strings.Contains(c.detail+c.fix, "Git"); git != (runtime.GOOS == "windows") || runtime.GOOS != "windows" && c.level != "warn" {
		t.Errorf("without a shell: %+v", c)
	}
}

// The hooks find tok by its full path, but a tool that follows tok's rule needs it on the PATH.
func TestDoctorWithoutTokOnPath(t *testing.T) {
	settings := sandbox(t)
	t.Setenv("PATH", t.TempDir())
	exe, err := os.Executable()
	if err != nil {
		t.Skip(err)
	}
	if out := checkTokOnPath(); len(out) != 1 || out[0].level != "ok" || !strings.Contains(out[0].detail, filepath.Dir(exe)) {
		t.Errorf("with hooks only: %+v", out)
	}

	windsurf := filepath.Join(filepath.Dir(filepath.Dir(settings)), ".codeium", "windsurf", "memories", "global_rules.md")
	if err := os.MkdirAll(filepath.Dir(windsurf), 0o755); err != nil {
		t.Fatal(err)
	}
	if out, code := install.RunInit(store.Open(), install.InitOptions{Tools: []string{"windsurf"}}); code != 0 {
		t.Fatalf("init:\n%s", out)
	}
	if out := checkTokOnPath(); len(out) != 1 || out[0].level != "warn" || !strings.Contains(out[0].fix, filepath.Dir(exe)) {
		t.Errorf("with a tool that follows a rule: %+v", out)
	}
}
