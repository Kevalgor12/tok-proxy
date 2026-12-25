package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/Kevalgor12/tok-proxy/internal/config"
	"github.com/Kevalgor12/tok-proxy/internal/install"
	"github.com/Kevalgor12/tok-proxy/internal/registry"
	"github.com/Kevalgor12/tok-proxy/internal/run"
	"github.com/Kevalgor12/tok-proxy/internal/store"
)

// TestMain lets a test run this binary as tok itself, or as a program that tok runs.
func TestMain(m *testing.M) {
	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "print-long": // more than tok holds in memory
			line := strings.Repeat("x", 1023) + "\n"
			for i := 0; i < 9<<10; i++ {
				fmt.Print(line)
			}
			os.Exit(3)
		case "start-server": // goes on with the same stdout and stderr after this program
			server := exec.Command(os.Args[0], "serve", os.Args[2])
			server.Stdout, server.Stderr = os.Stdout, os.Stderr
			if err := server.Start(); err != nil {
				panic(err)
			}
			fmt.Println("started")
			os.Exit(0)
		case "serve":
			time.Sleep(3500 * time.Millisecond)
			for i := 0; i < 3; i++ {
				if _, err := fmt.Println("a request"); err != nil {
					os.Exit(1)
				}
				time.Sleep(100 * time.Millisecond)
			}
			if err := os.WriteFile(os.Args[2], []byte("still there"), 0o644); err != nil {
				panic(err)
			}
			os.Exit(0)
		}
	}
	if os.Getenv("TOK_TEST_MAIN") == "1" {
		main()
	}
	os.Exit(m.Run())
}

// command returns a command that runs this binary as tok, with its data in dataDir.
func command(dataDir string, args ...string) *exec.Cmd {
	cmd := exec.Command(os.Args[0], args...)
	cmd.Env = append(os.Environ(), "TOK_TEST_MAIN=1", "TOK_HOME="+dataDir)
	return cmd
}

// runTok runs tok with its own data folder and returns what it printed and the folder.
func runTok(t *testing.T, args ...string) (out, dataDir string) {
	t.Helper()
	dataDir = t.TempDir()
	b, err := command(dataDir, args...).CombinedOutput()
	if err != nil {
		t.Fatalf("tok %v: %v\n%s", args, err, b)
	}
	return string(b), dataDir
}

func TestValuesStayHidden(t *testing.T) {
	file := filepath.Join(t.TempDir(), "d.json")
	if err := os.WriteFile(file, []byte(`{"key":"fakevalue"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	calls := [][]string{{"json", file}, {"-vv", "json", file}}
	if _, err := exec.LookPath("env"); err == nil {
		calls = append(calls, []string{"env", "-i", "key=fakevalue"}, []string{"-vv", "env", "-i", "key=fakevalue"})
	}
	for _, args := range calls {
		if out, _ := runTok(t, args...); strings.Contains(out, "fakevalue") || !strings.Contains(out, "key") {
			t.Errorf("tok %v:\n%s", args, out)
		}
	}
}

func TestOnlyTheProgramNameIsRecorded(t *testing.T) {
	program, err := filepath.Abs(os.Args[0])
	if err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"proxy", program}, {"err", program}, {"summary", program}, {program}} {
		_, dataDir := runTok(t, args...)
		b, _ := os.ReadFile(filepath.Join(dataDir, "commands.ndjson"))
		if row := string(b); !strings.Contains(row, "test") || strings.ContainsAny(row, `/\`) {
			t.Errorf("tok %s recorded %s", args[0], row)
		}
	}
}

// A whole command in quotes may hold a password, so not even its first word is recorded.
func TestACommandInQuotesIsNotRecorded(t *testing.T) {
	const quoted = "tok-no-such-cmd -psecret"
	for _, args := range [][]string{{quoted}, {"summary", quoted}, {"proxy", quoted}, {"err", quoted}} {
		dataDir := t.TempDir()
		cmd := command(dataDir, args...)
		if err := cmd.Run(); cmd.ProcessState.ExitCode() != 127 {
			t.Errorf("tok %q: %v", args, err)
		}
		files, _ := filepath.Glob(filepath.Join(dataDir, "*.*json"))
		for _, f := range files {
			if b, _ := os.ReadFile(f); strings.Contains(string(b), "secret") {
				t.Errorf("tok %q recorded %s", args, b)
			}
		}
		if len(files) == 0 {
			t.Errorf("tok %q recorded nothing", args)
		}
	}
}

// An excluded command and one after tok proxy get tok's own stdin, stdout, and stderr.
func TestCommandsThatRunUntouched(t *testing.T) {
	program, err := filepath.Abs(os.Args[0])
	if err != nil {
		t.Fatal(err)
	}
	const payload = `{"tool_name":"Bash","tool_input":{"command":"git status"}}`
	run := func(dataDir string, args ...string) (string, string, int) {
		cmd := command(dataDir, args...)
		var out, errOut strings.Builder
		cmd.Stdin, cmd.Stdout, cmd.Stderr = strings.NewReader(payload), &out, &errOut
		if err := cmd.Run(); cmd.ProcessState == nil {
			t.Fatal(err)
		}
		return out.String(), errOut.String(), cmd.ProcessState.ExitCode()
	}
	config := fmt.Sprintf(`{"excludeCommands": [%q]}`, registry.ProgramName(program))
	for _, args := range [][]string{{"hook", "cursor"}, {"rewrite", "git status"}, {"--head", "0"}} {
		want, wantErr, wantCode := run(t.TempDir(), args...)

		dataDir := t.TempDir()
		out, errOut, code := run(dataDir, append([]string{"proxy", program}, args...)...)
		if out != want || errOut != wantErr || code != wantCode {
			t.Errorf("tok proxy ... %v: exit %d, want %d\n%s%s", args, code, wantCode, out, errOut)
		}
		if b, _ := os.ReadFile(filepath.Join(dataDir, "commands.ndjson")); !strings.Contains(string(b), `"input_bytes":0,"out_bytes":0`) {
			t.Errorf("tok proxy recorded %s", b)
		}

		dataDir = t.TempDir()
		if err := os.WriteFile(filepath.Join(dataDir, "config.json"), []byte(config), 0o644); err != nil {
			t.Fatal(err)
		}
		out, errOut, code = run(dataDir, append([]string{program}, args...)...)
		if out != want || errOut != wantErr || code != wantCode {
			t.Errorf("excluded %v: exit %d, want %d\n%s%s", args, code, wantCode, out, errOut)
		}
		if _, err := os.Stat(filepath.Join(dataDir, "commands.ndjson")); err == nil {
			t.Errorf("an excluded command was recorded")
		}
	}
	if out, errOut, code := run(t.TempDir(), "proxy", "tok-no-such-cmd"); out != "" || !strings.HasSuffix(errOut, "\n") || code != 127 {
		t.Errorf("a missing program: exit %d, %q, %q", code, out, errOut)
	}
}

func TestExitZero(t *testing.T) {
	program, err := filepath.Abs(os.Args[0])
	if err != nil {
		t.Fatal(err)
	}
	for args, want := range map[string]int{"rewrite nothing": 1, "--exit-zero rewrite nothing": 0, "--head 0": 2, "--exit-zero --head 0": 2, "version": 0} {
		flag, rest, given := strings.Cut(args, "--exit-zero ")
		if !given {
			flag, rest = "", args
		} else {
			flag = "--exit-zero"
		}
		cmd := command(t.TempDir(), append(strings.Fields(flag+" "+program), strings.Fields(rest)...)...)
		if err := cmd.Run(); cmd.ProcessState == nil || cmd.ProcessState.ExitCode() != want {
			t.Errorf("tok %s: %v, want %d", args, err, want)
		}
	}
}

// Output that is too long for tok to hold comes through whole, and counts as nothing saved.
func TestVeryLongOutput(t *testing.T) {
	program, err := filepath.Abs(os.Args[0])
	if err != nil {
		t.Fatal(err)
	}
	dataDir := t.TempDir()
	cmd := command(dataDir, program, "print-long")
	out, _ := cmd.Output()
	if len(out) != 9<<20 || cmd.ProcessState.ExitCode() != 3 {
		t.Errorf("%d bytes, exit %d", len(out), cmd.ProcessState.ExitCode())
	}
	if b, _ := os.ReadFile(filepath.Join(dataDir, "commands.ndjson")); !strings.Contains(string(b), `"input_bytes":9437184,"out_bytes":9437184,"saved_bytes":0`) {
		t.Errorf("recorded %s", b)
	}
}

// A server that a command starts keeps running after tok has exited.
func TestProgramsLeftInTheBackground(t *testing.T) {
	program, err := filepath.Abs(os.Args[0])
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	alive := filepath.Join(dir, "alive")
	start := time.Now()
	out, err := command(dir, program, "start-server", alive).CombinedOutput()
	if err != nil || string(out) != "started\n" || time.Since(start) > 10*time.Second {
		t.Fatalf("%v after %v:\n%s", err, time.Since(start), out)
	}
	for time.Since(start) < 20*time.Second {
		if b, _ := os.ReadFile(alive); string(b) == "still there" {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	b, _ := os.ReadFile(filepath.Join(dir, "error.log"))
	t.Errorf("the server is gone\n%s", b)
}

func TestParseGlobalFlags(t *testing.T) {
	f, rest := parseGlobalFlags([]string{"-u", "--no-cache", "--exit-zero", "git", "status"})
	if !f.ultra || !f.noCache || !f.exitZero {
		t.Errorf("flags = %+v", f)
	}
	if strings.Join(rest, " ") != "git status" {
		t.Errorf("rest = %v", rest)
	}
	if f2, _ := parseGlobalFlags([]string{"-vv"}); f2.verbose != 2 {
		t.Errorf("verbose = %d", f2.verbose)
	}

	// Flags after the command name belong to the real command, never to tok.
	cases := map[string]string{
		"grep -v import main.go":     "grep -v import main.go",
		"ls -l -h":                   "ls -l -h",
		"git --version":              "git --version",
		"docker build --no-cache .":  "docker build --no-cache .",
		"npm test -- -u":             "npm test -- -u",
		"-- -weird-cmd --no-track":   "-weird-cmd --no-track",
		"-v --no-track git log -v":   "git log -v",
		"--help-not-a-flag whatever": "--help-not-a-flag whatever",
	}
	for in, want := range cases {
		f, rest := parseGlobalFlags(strings.Fields(in))
		if got := strings.Join(rest, " "); got != want {
			t.Errorf("parseGlobalFlags(%q) rest = %q, want %q", in, got, want)
		}
		if in == "grep -v import main.go" && (f.verbose != 0 || f.showHelp) {
			t.Errorf("grep's -v was taken as a tok flag: %+v", f)
		}
		if in == "ls -l -h" && f.showHelp {
			t.Error("ls's -h was taken as tok --help")
		}
		if in == "docker build --no-cache ." && f.noCache {
			t.Error("docker's --no-cache was taken as a tok flag")
		}
	}
}

func TestParseWindowFlags(t *testing.T) {
	cases := []struct {
		in, rest   string
		head, tail int
		bad        bool
	}{
		{in: "--head 20 grep -rn x .", rest: "grep -rn x .", head: 20},
		{in: "--no-stderr --head=5 rg x", rest: "rg x", head: 5},
		{in: "--tail 3 grep x f", rest: "grep x f", tail: 3},
		{in: "--heading grep x", rest: "--heading grep x"}, // not a tok flag
		{in: "grep --head 5 x", rest: "grep --head 5 x"},   // grep's own argument
		{in: "--head 0 grep x", bad: true},
		{in: "--head grep x", bad: true},
		{in: "--tail=-2 grep x", bad: true},
		{in: "--head", bad: true},
	}
	for _, c := range cases {
		f, rest := parseGlobalFlags(strings.Fields(c.in))
		if c.bad {
			if f.flagErr == "" {
				t.Errorf("parseGlobalFlags(%q) accepted a bad count: %+v", c.in, f)
			}
			continue
		}
		if f.flagErr != "" || f.head != c.head || f.tail != c.tail || strings.Join(rest, " ") != c.rest {
			t.Errorf("parseGlobalFlags(%q) = %+v, rest %v", c.in, f, rest)
		}
	}
	if got := windowArgs(globalFlags{tail: 4}); strings.Join(got, " ") != "--tail 4" {
		t.Errorf("windowArgs = %v", got)
	}
	if got := windowArgs(globalFlags{}); got != nil {
		t.Errorf("windowArgs without a window = %v", got)
	}
}

func TestKwargHelpers(t *testing.T) {
	args := []string{"--model", "opus", "--export=csv", "stats"}
	if v, ok := getKwarg(args, "model"); !ok || v != "opus" {
		t.Errorf("model = %q %v", v, ok)
	}
	if v, ok := getKwarg(args, "export"); !ok || v != "csv" {
		t.Errorf("export = %q %v", v, ok)
	}
	if _, ok := getKwarg(args, "missing"); ok {
		t.Error("missing should be absent")
	}
	if !hasFlag([]string{"--graph"}, "graph") {
		t.Error("hasFlag graph")
	}
	for in, want := range map[string]string{
		"":                 "",
		"--daily":          "",
		"--export json":    "json",
		"--export=csv":     "csv",
		"--export xml":     "bad",
		"--export":         "bad",
		"--export=":        "bad",
		"--export --daily": "bad",
	} {
		got, ok := oneOf(strings.Fields(in), "export", "json", "csv")
		if ok != (want != "bad") || ok && got != want {
			t.Errorf("oneOf(%q) = %q, %v", in, got, ok)
		}
	}
}

func TestHelpText(t *testing.T) {
	h := helpText()
	for _, want := range []string{"PROXY COMMANDS", "ANALYTICS COMMANDS", "usage ingest", "hook claude"} {
		if !strings.Contains(h, want) {
			t.Errorf("help missing %q", want)
		}
	}
}

func TestParseInitArgs(t *testing.T) {
	for _, tc := range []struct {
		args string
		want install.InitOptions
	}{
		{"", install.InitOptions{}},
		{"--claude", install.InitOptions{Tools: []string{"claude"}}},
		{"--cursor --windsurf --enforce", install.InitOptions{Tools: []string{"cursor", "windsurf"}, Enforce: true}},
		{"--copilot --gemini --cline --antigravity", install.InitOptions{Tools: []string{"copilot", "gemini", "cline", "antigravity"}}},
		{"--show", install.InitOptions{Show: true}},
		{"--uninstall", install.InitOptions{Uninstall: true}},
		{"--uninstall --claude", install.InitOptions{Uninstall: true, Tools: []string{"claude"}}},
	} {
		if got, unknown := parseInitArgs(strings.Fields(tc.args)); !reflect.DeepEqual(got, tc.want) || unknown != "" {
			t.Errorf("init %s = %+v, unknown %q", tc.args, got, unknown)
		}
	}
}

// home gives the test a home folder of its own with Claude Code in it, and returns the path
// of its settings.
func home(t *testing.T) (settings string) {
	dir := t.TempDir()
	for _, name := range []string{"HOME", "USERPROFILE", "APPDATA", "LOCALAPPDATA"} {
		t.Setenv(name, dir)
	}
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	t.Setenv("TOK_HOME", filepath.Join(dir, ".tok"))
	if err := os.Mkdir(filepath.Join(dir, ".claude"), 0o755); err != nil {
		t.Fatal(err)
	}
	return filepath.Join(dir, ".claude", "settings.json")
}

func tok(args ...string) (out string, code int) {
	_, _, out, code = dispatch(store.Open(), config.Load(), globalFlags{}, args[0], args[1:])
	return out, code
}

// A report or a record is never made from an option that tok can't read.
func TestBadOptions(t *testing.T) {
	home(t)
	for args, want := range map[string]string{
		"gain --format csv":     "usage: tok gain",
		"stats --export xml":    "usage: tok stats",
		"stats --model":         "usage: tok stats",
		"stats --model --daily": "usage: tok stats",
		"econ --export":         "usage: tok econ",
		"usage ingest":          "usage: tok usage ingest",

		"usage ingest --claude-code --since monday": "--since wants a day",
		"usage ingest --claude-code --since":        "usage: tok usage ingest",
		"usage log --input 5":                       "usage: tok usage log",
		"usage log --model --input=5":               "usage: tok usage log",
		"usage log --model m --input 5k":            "not a number: --input 5k",
		"usage log --model m --output -3":           "not a number: --output -3",
		"usage log --model m --cost $5":             "not a number: --cost $5",
		"usage log --model m --cost NaN":            "not a number: --cost NaN",
		"usage log --model m --input":               "not a number: --input\n",
		"discover --days 0":                         "usage: tok discover",
		"discover --days":                           "usage: tok discover",
		"gain --dayly":                              "unknown option --dayly",
		"gain --graph=x":                            "unknown option --graph=x",
		"cache clear":                               "unknown option clear",
		"show 1 2":                                  "unknown option 2",
		"doctor --fix":                              "unknown option --fix",
		"usage ingest --claude-code --day 1":        "unknown option --day",
	} {
		if out, code := tok(strings.Fields(args)...); code != 2 || !strings.Contains(out, want) {
			t.Errorf("tok %s: exit %d, want %q:\n%s", args, code, want, out)
		}
	}
	for _, args := range []string{"gain --help", "econ -h", "show --list", "stats --model opus --daily", "gain --format=json"} {
		if out, code := tok(strings.Fields(args)...); code != 0 {
			t.Errorf("tok %s: exit %d:\n%s", args, code, out)
		}
	}
	if n := len(store.Open().ReadAIUsage()); n != 0 {
		t.Errorf("%d records from bad options", n)
	}
	if out, code := tok("usage", "log", "--model", "m", "--input", "5", "--output=7", "--cost", "0.25"); code != 0 || out != "Logged: m | 5 in + 7 out | $0.25" {
		t.Errorf("usage log: exit %d: %s", code, out)
	}
}

func TestDataFilesThatCantBeUsed(t *testing.T) {
	home(t)
	dir := store.Open().Dir
	for _, name := range []string{"commands.ndjson", "ai_usage.ndjson"} {
		if err := os.MkdirAll(filepath.Join(dir, name), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for _, args := range []string{"gain", "stats --daily", "econ", "session", "usage models", "version", "gain --format json"} {
		if out, code := tok(strings.Fields(args)...); code != 1 || !strings.Contains(out, "Can't read the data files: ") {
			t.Errorf("tok %s: exit %d\n%s", args, code, out)
		}
	}
	if out, code := tok("usage", "log", "--model", "m", "--input", "5"); code != 1 || !strings.Contains(out, "Nothing was logged: ") {
		t.Errorf("usage log: exit %d\n%s", code, out)
	}
}

func TestHelpCommand(t *testing.T) {
	for _, arg := range []string{"help", "--help", "-h"} {
		if out, _ := runTok(t, arg); out != helpText() {
			t.Errorf("tok %s:\n%s", arg, out)
		}
	}
}

func TestInitExitCode(t *testing.T) {
	settings := home(t)
	if err := os.WriteFile(settings, []byte("{,}"), 0o644); err != nil {
		t.Fatal(err)
	}
	if out, code := tok("init", "--claude"); code != 1 || !strings.Contains(out, "line 1 is not valid JSON") {
		t.Errorf("init on broken settings: exit %d:\n%s", code, out)
	}
	if out, code := tok("init", "--show"); code != 0 || !strings.Contains(out, "FAIL  Claude Code") {
		t.Errorf("init --show on broken settings: exit %d:\n%s", code, out)
	}
	if out, code := tok("init", "--uninstall"); code != 1 || !strings.Contains(out, "Could not remove tok from:") {
		t.Errorf("uninstall on broken settings: exit %d:\n%s", code, out)
	}
	if b, _ := os.ReadFile(settings); string(b) != "{,}" {
		t.Errorf("broken settings changed to %q", b)
	}
}

func TestInitChangesNothingOnHelpOrUnknownOption(t *testing.T) {
	settings := home(t)
	for _, tc := range []struct {
		args string
		code int
	}{
		{"--help", 0}, {"-h", 0}, {"--claude --help", 0}, {"--uninstall -h", 0},
		{"--claud", 2}, {"claude", 2}, {"--claude=true", 2}, {"--claude --nope", 2}, {"-help", 2},
	} {
		_, _, out, code := dispatch(store.Open(), config.Load(), globalFlags{}, "init", strings.Fields(tc.args))
		if code != tc.code || !strings.Contains(out, "usage: tok init") {
			t.Errorf("init %s: exit %d, want %d:\n%s", tc.args, code, tc.code, out)
		}
		if _, err := os.Stat(settings); !os.IsNotExist(err) {
			t.Fatalf("init %s wrote %s", tc.args, settings)
		}
	}
	if _, _, _, code := dispatch(store.Open(), config.Load(), globalFlags{}, "init", []string{"--claude"}); code != 0 {
		t.Errorf("init --claude: exit %d", code)
	}
	if _, err := os.Stat(settings); err != nil {
		t.Errorf("init --claude wrote no settings: %v", err)
	}
}

func TestNeverBigger(t *testing.T) {
	if got := neverBigger("a long expanded summary", "short"); got != "short" {
		t.Errorf("bigger summary should fall back to raw, got %q", got)
	}
	if got := neverBigger("3 files", "a much longer raw output here"); got != "3 files" {
		t.Errorf("smaller summary should stay, got %q", got)
	}
	if got := neverBigger("ok", ""); got != "ok" {
		t.Errorf("empty raw keeps the status word, got %q", got)
	}
}

func TestResolveLauncher(t *testing.T) {
	cases := []struct {
		in, tool, args, launcher string // launcher "" means none registered
	}{
		{"git status", "git", "status", ""},
		{"pnpm test", "pnpm", "test", ""},
		{"npx create-react-app foo", "npx", "create-react-app foo", ""},
		{"npx tsc --noEmit", "tsc", "--noEmit", "npx tsc"},
		{"npx -y jest --ci", "jest", "--ci", "npx -y jest"},
		{"bunx vitest run", "vitest", "run", "bunx vitest"},
		{"pnpm exec eslint .", "eslint", ".", "pnpm exec eslint"},
		{"pnpm prettier --check .", "prettier", "--check .", "pnpm prettier"},
		{"yarn dlx prisma generate", "prisma", "generate", "yarn dlx prisma"},
		{"npm exec -- tsc -p .", "tsc", "-p .", "npm exec -- tsc"},
		{"npx playwright test", "playwright", "test", "npx playwright"},
		{"python -m pytest -q", "pytest", "-q", "python -m pytest"},
		{"python3.12 -m pip list", "pip", "list", "python3.12 -m pip"},
		{"python script.py", "python", "script.py", ""},
		{"uv run pytest -x", "pytest", "-x", "uv run pytest"},
		{"uv run python -m pytest", "pytest", "", "uv run python -m pytest"},
		{"uv run python manage.py test", "uv", "run python manage.py test", ""},
		{"uv pip install x", "uv", "pip install x", ""},
		{"poetry run ruff check .", "ruff", "check .", "poetry run ruff"},
		{"uvx ruff check", "ruff", "check", "uvx ruff"},
		{"bundle exec rspec spec/a_spec.rb", "rspec", "spec/a_spec.rb", "bundle exec rspec"},
		{"bundle install", "bundle", "install", ""},
		{"/mingw64/bin/git log -1", "git", "log -1", "/mingw64/bin/git"},
		{"C:/Git/cmd/git.exe status", "git", "status", "C:/Git/cmd/git.exe"},
		{"node_modules/.bin/jest --ci", "jest", "--ci", "node_modules/.bin/jest"},
		{".venv/bin/python -m pytest", "pytest", "", ".venv/bin/python -m pytest"},
	}
	for _, c := range cases {
		argv := strings.Fields(c.in)
		tool, args := resolveLauncher(argv[0], argv[1:])
		if tool != c.tool || strings.Join(args, " ") != c.args {
			t.Errorf("resolveLauncher(%q) = %q %q, want %q %q", c.in, tool, args, c.tool, c.args)
		}
		if got := strings.Join(run.Launcher(tool), " "); c.launcher != "" && got != c.launcher {
			t.Errorf("resolveLauncher(%q) launcher = %q, want %q", c.in, got, c.launcher)
		}
	}
}
