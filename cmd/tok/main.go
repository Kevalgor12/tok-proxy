// Command tok is a CLI proxy that runs a developer command, shortens its output, and
// records the token savings locally. It also serves the PreToolUse hook that AI coding
// tools fire to rewrite Bash commands through tok automatically.
package main

import (
	"fmt"
	"io"
	"os"
	"os/signal"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/Kevalgor12/tok-proxy/internal/analytics"
	"github.com/Kevalgor12/tok-proxy/internal/cache"
	"github.com/Kevalgor12/tok-proxy/internal/config"
	"github.com/Kevalgor12/tok-proxy/internal/constants"
	"github.com/Kevalgor12/tok-proxy/internal/doctor"
	"github.com/Kevalgor12/tok-proxy/internal/handlers"
	"github.com/Kevalgor12/tok-proxy/internal/hook"
	"github.com/Kevalgor12/tok-proxy/internal/install"
	"github.com/Kevalgor12/tok-proxy/internal/registry"
	"github.com/Kevalgor12/tok-proxy/internal/run"
	"github.com/Kevalgor12/tok-proxy/internal/store"
	"github.com/Kevalgor12/tok-proxy/internal/usage"
	"github.com/Kevalgor12/tok-proxy/internal/util"
)

type globalFlags struct {
	ultra       bool
	verbose     int
	noTrack     bool
	noCache     bool
	noStderr    bool
	exitZero    bool // --exit-zero: exit with 0 when the command exits with 1
	head        int  // --head N: keep the first N lines, for a following `| head -N`
	tail        int  // --tail N: keep the last N lines, for a following `| tail -N`
	flagErr     string
	showHelp    bool
	showVersion bool
}

// parseGlobalFlags reads tok's own flags from the front of argv and stops at the command name,
// so everything after it reaches the real command untouched: `tok grep -v x` keeps grep's -v,
// `tok docker build --no-cache .` keeps docker's --no-cache. A bare "--" also ends tok's flags.
func parseGlobalFlags(argv []string) (globalFlags, []string) {
	var f globalFlags
	i := 0
flags:
	for ; i < len(argv); i++ {
		switch argv[i] {
		case "-u", "--ultra-compact":
			f.ultra = true
		case "-v":
			f.verbose = max(f.verbose, 1)
		case "-vv":
			f.verbose = max(f.verbose, 2)
		case "-vvv":
			f.verbose = max(f.verbose, 3)
		case "--no-track":
			f.noTrack = true
		case "--no-cache":
			f.noCache = true
		case "--no-stderr":
			f.noStderr = true
		case "--exit-zero":
			f.exitZero = true
		case "--version":
			f.showVersion = true
		case "--help", "-h":
			f.showHelp = true
		case "--":
			i++
			break flags
		default:
			name, value, hasValue := strings.Cut(argv[i], "=")
			if name != "--head" && name != "--tail" {
				break flags
			}
			if !hasValue && i+1 < len(argv) {
				i++
				value = argv[i]
			}
			n, err := strconv.Atoi(value)
			if err != nil || n <= 0 {
				f.flagErr = name + " needs a line count above zero"
				break flags
			}
			if name == "--head" {
				f.head = n
			} else {
				f.tail = n
			}
		}
	}
	rest := append([]string(nil), argv[i:]...)
	if os.Getenv("TOK_ULTRA_COMPACT") == "1" {
		f.ultra = true
	}
	if os.Getenv("TOK_NO_TRACK") == "1" {
		f.noTrack = true
	}
	return f, rest
}

// readStdin reads the whole hook payload. It returns "" when stdin is a terminal (no pipe),
// and is bounded by a timeout so `tok hook` can never hang if stdin is left open.
func readStdin() string {
	stat, err := os.Stdin.Stat()
	if err != nil || (stat.Mode()&os.ModeCharDevice) != 0 {
		return ""
	}
	ch := make(chan string, 1)
	go func() {
		b, _ := io.ReadAll(os.Stdin)
		ch <- string(b)
	}()
	select {
	case s := <-ch:
		// Strip a leading UTF-8 BOM: some Windows hosts (PowerShell) prepend one when
		// piping to a native command, which would otherwise break JSON parsing.
		return strings.TrimPrefix(s, "\ufeff")
	case <-time.After(2 * time.Second):
		return ""
	}
}

func getKwarg(args []string, name string) (string, bool) {
	flag := "--" + name
	for i, a := range args {
		if a == flag && i < len(args)-1 {
			return args[i+1], true
		}
	}
	prefix := flag + "="
	for _, a := range args {
		if strings.HasPrefix(a, prefix) {
			return a[len(prefix):], true
		}
	}
	return "", false
}

func hasFlag(args []string, name string) bool {
	flag := "--" + name
	for _, a := range args {
		if a == flag {
			return true
		}
	}
	return false
}

func main() {
	flags, rest := parseGlobalFlags(os.Args[1:])

	if flags.showVersion {
		fmt.Printf("tok %s\n", constants.Version)
		os.Exit(0)
	}
	if flags.flagErr != "" {
		fmt.Fprintln(os.Stderr, "tok: "+flags.flagErr)
		os.Exit(2)
	}
	if flags.showHelp || len(rest) == 0 || len(rest) == 1 && rest[0] == "help" {
		fmt.Print(helpText())
		os.Exit(0)
	}

	// Hot path: the PreToolUse hook Claude Code fires on every Bash tool call.
	// Read the tool-call JSON on stdin, print the rewrite decision - no config, no DB.
	if rest[0] == "hook" {
		agent := ""
		if len(rest) > 1 {
			agent = rest[1]
		}
		if agent == "drain" { // see run.Drain
			_, _ = io.Copy(io.Discard, os.Stdin)
			os.Exit(0)
		}
		payload := readStdin()
		// Cursor / Antigravity / Windsurf can't rewrite a command, so these are deny-and-retry
		// guards: block a recognized command and tell the agent to re-run it as tok.
		switch agent {
		case "cursor":
			out := hook.BuildCursorHookOutput(payload)
			hook.DebugLogAgent("cursor", payload, !strings.Contains(out, `"allow"`))
			fmt.Print(out)
			os.Exit(0)
		case "antigravity":
			out := hook.BuildAntigravityHookOutput(payload)
			hook.DebugLogAgent("antigravity", payload, out != "{}")
			fmt.Print(out)
			os.Exit(0)
		case "session-start":
			// Claude Code's SessionStart event. It must print nothing: its output would be
			// added to the model's context.
			cache.HandleSessionStart(payload, store.Open())
			os.Exit(0)
		case "windsurf":
			msg, block := hook.BuildWindsurfGuard(payload)
			hook.DebugLogAgent("windsurf", payload, block)
			if block {
				fmt.Fprintln(os.Stderr, msg)
				os.Exit(2)
			}
			os.Exit(0)
		}
		// Claude Code: the transparent rewrite hook.
		out, ok := hook.BuildClaudeHookOutput(payload)
		hook.DebugLog(payload, ok) // no-op unless ~/.tok/hook-debug exists
		if payload != "" && ok {
			fmt.Print(out)
		}
		os.Exit(0)
	}

	// Hot path: the rewrite decision on its own. Exit codes are the protocol.
	if rest[0] == "rewrite" {
		rewritten, ok := registry.Rewrite(strings.Join(rest[1:], " "), registry.Options{Unfit: run.Unfit, Excluded: config.Excluded()})
		if !ok {
			os.Exit(constants.ExitNoRewrite)
		}
		fmt.Print(rewritten)
		os.Exit(constants.ExitAsk)
	}

	// With `| head`, the reader may go away before tok finishes printing. Catching SIGPIPE
	// turns that into a write error tok can shrug off, so the run is still recorded. Ignoring
	// it would make the programs tok starts ignore it too.
	signal.Notify(make(chan os.Signal, 1), syscall.SIGPIPE)
	run.DropStderr = flags.noStderr
	run.HeadLines, run.TailLines = flags.head, flags.tail
	if self, err := os.Executable(); err == nil {
		run.Drain = []string{self, "hook", "drain"}
	}
	run.CleanOldTeeFiles()
	cfg := config.Load()
	if cfg.Filters.UltraCompact {
		flags.ultra = true
	}
	db := store.Open()
	exit := func(code int) {
		if flags.exitZero && code == 1 {
			code = 0
		}
		os.Exit(code)
	}

	command := rest[0]
	cmdArgs := rest[1:]

	// Excluded commands run raw and untouched, by the name of the tool or of its launcher.
	launcher := registry.ProgramName(command)
	command, cmdArgs = resolveLauncher(command, cmdArgs)
	if slices.Contains(cfg.ExcludeCommands, launcher) || slices.Contains(cfg.ExcludeCommands, command) {
		start := run.Attached
		if flags.head > 0 || flags.tail > 0 {
			start = run.Run
		}
		r := start(command, cmdArgs)
		fmt.Print(r.Stdout)
		printLine(os.Stderr, r.Stderr)
		exit(r.ExitCode)
	}

	if (flags.head > 0 || flags.tail > 0) && command != "grep" && command != "rg" {
		// Other handlers summarize a whole run; a run cut short would make them report
		// the wrong thing, like a passing test suite that never finished.
		fmt.Fprintln(os.Stderr, "tok: --head and --tail work with grep and rg only")
		os.Exit(2)
	}
	if flags.head > 0 && flags.tail > 0 {
		fmt.Fprintln(os.Stderr, "tok: use --head or --tail, not both")
		os.Exit(2)
	}
	handler, isHandler, plain, plainExit := dispatch(db, cfg, flags, command, cmdArgs)

	if !isHandler {
		printLine(os.Stdout, plain)
		os.Exit(plainExit)
	}
	if run.Interrupted && handler.Exit <= 0 {
		handler.Exit = 130
	}

	raw := handler.Raw
	if handler.Private {
		raw = handler.Filtered
	}
	filtered := neverBigger(handler.Filtered, raw)
	if run.Interrupted {
		// The handler's summary would describe a run that never finished; show what the
		// command printed before it was stopped instead.
		filtered = strings.TrimSpace(util.FocusLines(util.StripAnsi(raw), 200)) + "\n[interrupted]"
	}

	// Output cache: swap an identical idempotent repeat for a compact marker. One that also
	// wrote to stderr has no marker, since that part goes out in any case.
	effective := filtered
	if !flags.noCache && !config.ShouldSkipCache() && handler.Stderr == "" && run.Streamed == 0 && cache.Direct() {
		cwd, _ := os.Getwd()
		effective = cache.Consult(db, cfg, handler.CmdType, append(windowArgs(flags), cmdArgs...), cwd, filtered, raw, handler.Exit).Output
	}

	// A pipe after tok cuts by lines, so an extra pointer line would push out a kept one, and
	// a run cut short has no full output to save.
	final := effective
	if len(windowArgs(flags)) == 0 {
		final = run.MaybeTee(cfg.Tee, handler.CmdType, handler.Exit, effective, raw)
	}
	if run.Streamed > 0 {
		final = "" // everything is out already
	}
	// First, as the command's own unbuffered stderr would usually come before the first block of
	// its piped stdout.
	printLine(os.Stderr, handler.Stderr)
	printLine(os.Stdout, final)

	// Savings are the raw bytes minus everything tok printed, the tee pointer included. They
	// are negative when tok made the output longer, and are recorded that way.
	inBytes := len(handler.Raw) + len(handler.Stderr)
	outBytes := len(final) + len(handler.Stderr)
	if run.Streamed > 0 {
		inBytes, outBytes = run.Streamed, run.Streamed
	}
	saved := inBytes - outBytes
	pct := 0.0
	if inBytes > 0 {
		pct = float64(saved) / float64(inBytes) * 100
	}

	if flags.verbose >= 1 {
		fmt.Fprintf(os.Stderr, "\n[tok] %s | %.0f%% saved (%d → %d bytes) in %dms\n", handler.CmdType, pct, inBytes, outBytes, handler.ExecMs)
	}
	if flags.verbose >= 2 {
		fmt.Fprintf(os.Stderr, "\n[tok raw output]\n%s\n", raw)
	}
	if flags.verbose >= 3 {
		fmt.Fprintf(os.Stderr, "\n[tok debug] tokens saved (est): %d\n", util.BytesToTokens(saved))
	}

	if !flags.noTrack && !config.ShouldSkipTracking() {
		db.AppendCommand(store.CommandRow{
			Timestamp:  util.NowIso(),
			CmdType:    handler.CmdType,
			InputBytes: inBytes,
			OutBytes:   outBytes,
			SavedBytes: saved,
			SavingsPct: pct,
			ExecMs:     handler.ExecMs,
		})
	}

	run.CheckHookVersion(db)
	exit(handler.Exit)
}

// dispatch routes a command to its handler. It returns either a handler Result (isHandler
// true - the proxy path that gets cached, teed, and tracked) or a plain string plus exit
// code (analytics, maintenance, and info commands).
func dispatch(db *store.Store, cfg config.Config, flags globalFlags, command string, cmdArgs []string) (handlers.Result, bool, string, int) {
	u := flags.ultra
	h := func(r handlers.Result) (handlers.Result, bool, string, int) { return r, true, "", 0 }
	p := func(s string, code int) (handlers.Result, bool, string, int) {
		return handlers.Result{}, false, s, code
	}

	if r, ok := reports[command]; ok {
		if hasFlag(cmdArgs, "help") || slices.Contains(cmdArgs, "-h") {
			return p(r.usage, 0)
		}
		if bad := unknownArg(command, cmdArgs, strings.Fields(r.options)); bad != "" {
			return p("tok "+command+": unknown option "+bad+"\n"+r.usage, 2)
		}
	}

	switch command {
	case "gain", "stats", "econ", "session":
		if _, err := db.RowCounts(); err != nil {
			return p(cantRead+err.Error(), 1)
		}
	}

	switch command {
	case "git":
		return h(handlers.HandleGit(cmdArgs, u, cfg))
	case "npm", "pnpm", "yarn":
		return h(handlers.HandleNode(command, cmdArgs, u))
	case "tsc":
		return h(handlers.HandleTsc(cmdArgs, u))
	case "jest", "vitest", "mocha":
		return h(handlers.HandleJsTests(command, cmdArgs, u))
	case "eslint", "biome", "prettier":
		return h(handlers.HandleLint(command, cmdArgs, u))
	case "ls":
		return h(handlers.HandleLs(cmdArgs, u, cfg))
	case "tree":
		return h(handlers.HandleTree(cmdArgs, u, cfg))
	case "cat", "read":
		return h(handlers.HandleCat(cmdArgs, u, cfg))
	case "smart":
		return h(handlers.HandleSmart(cmdArgs))
	case "grep", "rg":
		return h(handlers.HandleGrep(command, cmdArgs, u, cfg))
	case "find":
		return h(handlers.HandleFind(cmdArgs, u))
	case "diff":
		return h(handlers.HandleDiff(cmdArgs, u, cfg))
	case "json":
		return h(handlers.HandleJson(cmdArgs))
	case "docker":
		return h(handlers.HandleDocker(cmdArgs, u))
	case "kubectl":
		return h(handlers.HandleKubectl(cmdArgs, u))
	case "gh":
		return h(handlers.HandleGh(cmdArgs, u))
	case "pytest", "rspec", "rake", "playwright":
		return h(handlers.HandleTests(command, cmdArgs, u))
	case "go":
		return h(handlers.HandleGo(cmdArgs, u))
	case "cargo":
		return h(handlers.HandleCargo(cmdArgs, u))
	case "ruff":
		return h(handlers.HandleRuff(cmdArgs, u))
	case "golangci-lint":
		return h(handlers.HandleGolangciLint(cmdArgs, u))
	case "rubocop":
		return h(handlers.HandleRubocop(cmdArgs, u))
	case "next":
		return h(handlers.HandleNext(cmdArgs, u))
	case "pip", "pip3":
		return h(handlers.HandlePip(command, cmdArgs, u))
	case "uv":
		return h(handlers.HandleUv(cmdArgs, u))
	case "bundle":
		return h(handlers.HandleBundle(cmdArgs, u))
	case "prisma":
		return h(handlers.HandlePrisma(cmdArgs, u))
	case "gem":
		return h(handlers.HandleGem(cmdArgs, u))
	case "pulumi":
		return h(handlers.HandlePulumi(cmdArgs, u))
	case "terraform":
		return h(handlers.HandleTerraform(cmdArgs, u))
	case "curl":
		return h(handlers.HandleCurl(cmdArgs, u))
	case "wget":
		return h(handlers.HandleWget(cmdArgs, u))
	case "env", "printenv":
		return h(handlers.HandleEnv(command, cmdArgs, u))

	case "err":
		if len(cmdArgs) == 0 {
			return p("usage: tok err <cmd> [args]", 2)
		}
		return h(handlers.HandleErr(cmdArgs[0], cmdArgs[1:]))
	case "proxy":
		if len(cmdArgs) == 0 {
			return p("usage: tok proxy <cmd> [args]", 2)
		}
		return h(handlers.HandleProxy(cmdArgs[0], cmdArgs[1:]))
	case "summary":
		if len(cmdArgs) == 0 {
			return p("usage: tok summary <cmd> [args]", 2)
		}
		return h(handlers.HandleSummary(cmdArgs[0], cmdArgs[1:]))

	case "gain":
		format, ok := oneOf(cmdArgs, "format", "json")
		if !ok {
			return p(reports[command].usage, 2)
		}
		return p(analytics.RunGain(db, cfg, analytics.GainArgs{
			Graph: hasFlag(cmdArgs, "graph"), History: hasFlag(cmdArgs, "history"),
			Daily: hasFlag(cmdArgs, "daily"), JSON: format == "json",
		}), 0)
	case "stats":
		export, ok := oneOf(cmdArgs, "export", "json", "csv")
		model, named := option(cmdArgs, "model")
		if !ok || !named {
			return p(reports[command].usage, 2)
		}
		return p(analytics.RunStats(db, analytics.StatsArgs{
			Model: model, Daily: hasFlag(cmdArgs, "daily"), Weekly: hasFlag(cmdArgs, "weekly"),
			Monthly: hasFlag(cmdArgs, "monthly"), Graph: hasFlag(cmdArgs, "graph"), Export: export,
		}), 0)
	case "econ":
		export, ok := oneOf(cmdArgs, "export", "json", "csv")
		if !ok {
			return p(reports[command].usage, 2)
		}
		return p(analytics.RunEcon(db, cfg, analytics.EconArgs{
			Daily: hasFlag(cmdArgs, "daily"), Weekly: hasFlag(cmdArgs, "weekly"),
			Monthly: hasFlag(cmdArgs, "monthly"), Export: export,
		}), 0)
	case "session":
		return p(analytics.RunSession(db), 0)
	case "discover":
		v, ok := option(cmdArgs, "days")
		days, err := strconv.Atoi(v)
		if v != "" && (err != nil || days <= 0) || !ok {
			return p(reports[command].usage, 2)
		}
		return p(analytics.RunDiscover(db, cfg, analytics.DiscoverArgs{Days: days}), 0)
	case "cache":
		return p(cache.RunCache(db, cfg, hasFlag(cmdArgs, "clear"), hasFlag(cmdArgs, "list")), 0)
	case "show":
		n := 1
		if len(cmdArgs) > 0 {
			if v, err := strconv.Atoi(cmdArgs[0]); err == nil {
				n = v
			}
		}
		return p(run.ShowTee(n, hasFlag(cmdArgs, "list")))

	case "usage":
		return dispatchUsage(db, cfg, cmdArgs)

	case "doctor":
		return p(doctor.RunDoctor(db, cfg), 0)
	case "verify":
		return p(doctor.RunVerify(db), 0)
	case "hook-test":
		return p(doctor.RunHookTest())
	case "init":
		if slices.Contains(cmdArgs, "--help") || slices.Contains(cmdArgs, "-h") {
			return p(initUsage, 0)
		}
		opts, unknown := parseInitArgs(cmdArgs)
		if unknown != "" {
			return p("tok init: unknown option "+unknown+", nothing was changed\n\n"+initUsage, 2)
		}
		if opts.Show {
			return p(doctor.RunVerify(db), 0)
		}
		return p(install.RunInit(db, opts))
	case "version":
		c, err := db.RowCounts()
		if err != nil {
			return p("tok "+constants.Version+"\n"+cantRead+err.Error(), 1)
		}
		return p(strings.Join([]string{
			"tok " + constants.Version,
			fmt.Sprintf("Commands logged:    %d", c.Commands),
			fmt.Sprintf("AI usage records:   %d", c.AIUsage),
		}, "\n"), 0)

	default:
		return h(handlers.HandleOther(command, cmdArgs, u, cfg.Filters.MaxOutputLines))
	}
}

const cantRead = "Can't read the data files: "

// reports are the commands that only print something, with their options. A trailing = marks an
// option that takes a value.
var reports = map[string]struct{ options, usage string }{
	"gain":      {"--graph --history --daily --format=", "usage: tok gain [--graph|--history|--daily|--format json]"},
	"stats":     {"--model= --daily --weekly --monthly --graph --export=", "usage: tok stats [--model NAME] [--daily|--weekly|--monthly|--graph|--export json|csv]"},
	"econ":      {"--daily --weekly --monthly --export=", "usage: tok econ [--daily|--weekly|--monthly|--export json|csv]"},
	"session":   {"", "usage: tok session"},
	"discover":  {"--days=", "usage: tok discover [--days N]"},
	"cache":     {"--list --clear", "usage: tok cache [--list|--clear]"},
	"show":      {"--list", "usage: tok show [N] [--list]"},
	"doctor":    {"", "usage: tok doctor"},
	"verify":    {"", "usage: tok verify"},
	"hook-test": {"", "usage: tok hook-test"},
	"version":   {"", "usage: tok version"},
}

// unknownArg returns the first argument that isn't one of a report's options, or "".
func unknownArg(command string, args, options []string) string {
	for i := 0; i < len(args); i++ {
		name, _, given := strings.Cut(args[i], "=")
		switch {
		case slices.Contains(options, name+"="):
			if !given {
				i++ // its value
			}
		case given || !slices.Contains(options, name):
			if _, err := strconv.Atoi(args[i]); err != nil || command != "show" || i > 0 {
				return args[i]
			}
		}
	}
	return ""
}

const initUsage = `usage: tok init [options]

With no options, sets up every AI tool it finds on this machine.

  --claude, --cursor, --copilot, --gemini, --windsurf, --cline, --antigravity
                 Only the tools named, found or not (--windsurf: also Devin Desktop,
                 --cline: also Roo Code)
  --enforce      For Cursor and Windsurf: block the plain command, so the agent runs it
                 again through tok (experimental)
  --show         Show what is set up, like tok verify
  --uninstall    Remove tok from the tools named, or from every tool
  -h, --help     Print this help`

// parseInitArgs reads the options of tok init. It returns the first argument it doesn't know,
// because init without a tool named sets up all of them.
func parseInitArgs(args []string) (opts install.InitOptions, unknown string) {
	for _, a := range args {
		switch a {
		case "--claude", "--cursor", "--copilot", "--gemini", "--windsurf", "--cline", "--antigravity":
			opts.Tools = append(opts.Tools, strings.TrimPrefix(a, "--"))
		case "--enforce":
			opts.Enforce = true
		case "--uninstall":
			opts.Uninstall = true
		case "--show":
			opts.Show = true
		default:
			return install.InitOptions{}, a
		}
	}
	return opts, ""
}

func dispatchUsage(db *store.Store, cfg config.Config, cmdArgs []string) (handlers.Result, bool, string, int) {
	p := func(s string, code int) (handlers.Result, bool, string, int) {
		return handlers.Result{}, false, s, code
	}
	sub := ""
	if len(cmdArgs) > 0 {
		sub = cmdArgs[0]
	}
	options := map[string]string{
		"ingest": "--claude-code --ccusage --since=",
		"log":    "--model= --input= --output= --cache-write= --cache-read= --cost=",
		"models": "",
	}
	if known, ok := options[sub]; ok {
		if bad := unknownArg("usage", cmdArgs[1:], strings.Fields(known)); bad != "" {
			return p("tok usage "+sub+": unknown option "+bad, 2)
		}
	}
	switch sub {
	case "ingest":
		since, ok := option(cmdArgs, "since")
		source := ""
		if hasFlag(cmdArgs, "claude-code") {
			source = store.FromClaudeCode
		} else if hasFlag(cmdArgs, "ccusage") {
			source = store.FromCcusage
		}
		if !ok || source == "" {
			return p("usage: tok usage ingest --claude-code|--ccusage [--since YYYY-MM-DD]", 2)
		}
		return p(usage.RunUsageIngest(db, cfg, usage.IngestArgs{Source: source, Since: since}))
	case "log":
		var bad []string
		number := func(name string) float64 {
			v, ok := option(cmdArgs, name)
			if v == "" && ok {
				return 0
			}
			n, err := strconv.ParseFloat(v, 64)
			if err != nil || !(n >= 0 && n <= 1e15) {
				bad = append(bad, strings.TrimSpace("--"+name+" "+v))
				return 0
			}
			return n
		}
		args := usage.ManualLogArgs{Input: int(number("input")), Output: int(number("output")),
			CacheWrite: int(number("cache-write")), CacheRead: int(number("cache-read")), Cost: number("cost")}
		model, ok := option(cmdArgs, "model")
		args.Model = model
		if !ok || model == "" || len(bad) > 0 {
			msg := "usage: tok usage log --model NAME --input N --output N [--cache-write N] [--cache-read N] [--cost USD]"
			if len(bad) > 0 {
				msg = "tok usage log: not a number: " + strings.Join(bad, ", ") + "\n" + msg
			}
			return p(msg, 2)
		}
		return p(usage.RunUsageLog(db, args))
	case "models":
		if _, err := db.RowCounts(); err != nil {
			return p(cantRead+err.Error(), 1)
		}
		return p(usage.RunUsageModels(db), 0)
	default:
		return p("usage: tok usage ingest|log|models", 2)
	}
}

// option returns the value of an option, or "" without it. It isn't ok when the option has no
// value.
func option(args []string, name string) (v string, ok bool) {
	v, given := getKwarg(args, name)
	if !given {
		return "", !hasFlag(args, name)
	}
	return v, v != "" && !strings.HasPrefix(v, "--")
}

// oneOf is option for a value that has to be one of those allowed.
func oneOf(args []string, name string, allowed ...string) (string, bool) {
	v, ok := option(args, name)
	return v, ok && (v == "" || slices.Contains(allowed, v))
}

// resolveLauncher finds the tool behind a path or a launcher such as npx, so the tool's own
// handler runs. It registers the argv that starts the tool with run.SetLauncher and returns the
// tool's name and arguments.
func resolveLauncher(command string, args []string) (string, []string) {
	argv := append([]string{command}, args...)
	i := registry.ToolIndex(argv)
	tool := registry.ProgramName(argv[i])
	if i > 0 || tool != argv[i] {
		run.SetLauncher(tool, argv[:i+1])
	}
	return tool, argv[i+1:]
}

// windowArgs returns the --head or --tail flag the run used, so the cache keeps a cut-down
// run apart from a full one.
func windowArgs(f globalFlags) []string {
	switch {
	case f.head > 0:
		return []string{"--head", strconv.Itoa(f.head)}
	case f.tail > 0:
		return []string{"--tail", strconv.Itoa(f.tail)}
	}
	return nil
}

// neverBigger returns the raw output whenever the shortened form came out longer: a summary
// that costs more tokens than what the command printed defeats the purpose.
func neverBigger(filtered, raw string) string {
	if raw != "" && len(filtered) > len(raw) {
		return raw
	}
	return filtered
}

// printLine writes s to w, ensuring a single trailing newline, and prints nothing for an empty
// string.
func printLine(w io.Writer, s string) {
	if s != "" && !strings.HasSuffix(s, "\n") {
		s += "\n"
	}
	fmt.Fprint(w, s)
}

func helpText() string {
	return "tok " + constants.Version + ` - runs commands for AI coding tools and trims what they print

USAGE
  tok <command> [args...]

GLOBAL FLAGS (put them before the command; flags after it go to the command)
  -u, --ultra-compact     Show fewer lines
  -v, -vv, -vvv           Verbose output (filter info, raw, debug)
  --no-track              Skip the local savings write for this invocation
  --no-cache              Always print the output, never "unchanged"
  --no-stderr             Discard the command's stderr (what 2>/dev/null becomes)
  --exit-zero             Exit with 0 when the command exits with 1, which only means "no
                          match" for grep and "different" for diff
  --head N, --tail N      grep and rg only: keep the first or last N lines, for a following
                          | head -N or | tail -N; --head stops the search there, like head
  --version               Print version and exit
  --help                  Print this help and exit

PROXY COMMANDS
  git                     Short status, log, and diffs; no transfer progress
  npm | pnpm | yarn       No progress, funding, or notice lines
  pip | uv | bundle | gem | prisma  No download or resolver lines
  tsc                     Errors grouped by file
  jest | vitest | mocha | pytest | rspec | rake test | playwright test
                          Failures and the summary, without the passing tests
  go | cargo              Failures and compiler messages, without the passing tests
  eslint | biome | prettier | ruff | golangci-lint | rubocop
                          The issues, without code frames where tok knows the format
  next build              Warnings, errors, and routes, without the progress lines
  gh <pr|issue|run> ...   One short line for each row
  docker | kubectl        Narrow tables, logs without repeated lines, no build progress
  pulumi | terraform      What will change, without unchanged attributes
  curl | wget             No progress; large bodies shortened
  env                     Variable names only (values redacted)
  ls | cat | grep | find | diff | json | smart  File commands
  tree [dir]              Compact project overview (noise folders skipped)
  err <cmd> [args]        Run a command and show only its stderr
  proxy <cmd> [args]      Run a command as if tok were not there
  summary <cmd> [args]    Run a command and show 30 lines of its output at most

ANALYTICS COMMANDS
  gain [--graph|--history|--daily] [--format json]
  stats [--model NAME] [--daily|--weekly|--monthly|--graph] [--export json|csv]
  econ [--daily|--weekly|--monthly] [--export json|csv]
  cache [--list|--clear]  Output-cache stats (unchanged-detection)
  show [n] [--list]       Print a full output tok saved when it shortened a result
  session                 Share of commands tok shortened, per session
  discover [--days N]     Show which commands in recent Claude Code sessions tok doesn't handle
  doctor                  Checks the program, the data folder, the config, and every AI tool
  verify                  Shows which AI tools are set up and tries the hook
  hook-test               Sends test commands to the installed hook and checks its answers

INTERNAL (invoked by the AI tool's hook; not for direct use)
  hook claude | antigravity   Rewrites the command in the payload on stdin, prints JSON
  hook session-start      Claude Code session start: tags the session for the output cache
  hook drain              Reads what a program in the background still prints
  hook cursor | windsurf  Guard that blocks the plain command (init --enforce only)
  rewrite "<cmd>"         Print the rewritten command and exit with 3, or with 1 if there is none

USAGE INGESTION
  usage ingest --claude-code [--since YYYY-MM-DD]
  usage ingest --ccusage [--since YYYY-MM-DD]
  usage log --model NAME --input N --output N [--cache-write N] [--cache-read N] [--cost USD]
  usage models

MAINTENANCE
  init [--claude|--cursor|--copilot|--gemini|--windsurf|--cline|--antigravity]
  init [--cursor|--windsurf] --enforce   block the plain command (experimental)
  init --uninstall [--claude|--cursor|...]   only the tools named, or every tool
  init --show             Same as verify
  version
`
}
