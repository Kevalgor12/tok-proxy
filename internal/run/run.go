// Package run executes the real shell command behind a tok proxy call and captures its
// output, plus the tee (save the full output when tok had to drop part of it) and the
// hook-version check.
package run

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"syscall"
	"time"

	"github.com/Kevalgor12/tok-proxy/internal/config"
	"github.com/Kevalgor12/tok-proxy/internal/constants"
	"github.com/Kevalgor12/tok-proxy/internal/store"
	"github.com/Kevalgor12/tok-proxy/internal/util"
)

type Result struct {
	Stdout   string
	Stderr   string
	ExitCode int
	ExecMs   int
	Stopped  bool // HeadLines was reached and tok stopped the command
}

// launchers maps a tool name to the argv prefix that actually starts it: "jest" to
// ["npx", "jest"], "pytest" to ["python", "-m", "pytest"], or "git" to the path the caller
// typed. Handlers keep calling Run("jest", args) and get the launcher for free.
var launchers = map[string][]string{}

// SetLauncher makes every later Run(tool, args) execute prefix followed by args.
func SetLauncher(tool string, prefix []string) {
	if len(prefix) > 0 {
		launchers[tool] = append([]string(nil), prefix...)
	}
}

// Launcher returns the argv prefix registered for tool, or nil.
func Launcher(tool string) []string { return launchers[tool] }

// DropStderr discards the command's stderr, for commands the caller ran with 2>/dev/null.
var DropStderr bool

// Interrupted reports whether a command was stopped by Ctrl+C or a termination signal, such
// as the one `timeout` sends. The output captured up to then is still returned.
var Interrupted bool

// HeadLines, when above zero, stops the command as soon as it has written that many lines to
// stdout, which is what a following `| head -N` does to it. The lines up to then are kept,
// Result.Stopped is set, and the exit code is 0, the status the shell reports for such a pipe.
// TailLines, when above zero, keeps only the last that many lines of stdout, like `| tail -N`.
var HeadLines, TailLines int

// Run executes the command and captures stdout/stderr/exit code.
func Run(cmd string, args []string) Result {
	if p, ok := launchers[cmd]; ok {
		cmd, args = p[0], append(append([]string(nil), p[1:]...), args...)
	}
	if !found(cmd) {
		return notFound(cmd)
	}
	if why := refusal(cmd, args); why != "" {
		return Result{Stderr: "tok: " + why, ExitCode: 126}
	}
	start := time.Now()
	c := buildCmd(cmd, args)
	// What is piped into tok is for the command. From a terminal it gets nothing, since tok
	// shows a question that it asks only after it exits.
	if in, err := os.Stdin.Stat(); err == nil && (in.Mode().IsRegular() || in.Mode()&fs.ModeNamedPipe != 0) {
		c.Stdin = os.Stdin
	}
	var stdout, stderr strings.Builder
	c.Stdout = &stdout
	var head *lineLimit
	if HeadLines > 0 {
		head = &lineLimit{w: &stdout, max: HeadLines, stop: func() { _ = c.Process.Kill() }}
		c.Stdout = head
	}
	if !DropStderr {
		c.Stderr = &stderr
	}
	// A background process the command left running can hold its output open long after it
	// exits; stop waiting for that output shortly after the command itself is done.
	c.WaitDelay = 2 * time.Second
	err := runInterruptible(c)
	execMs := int(time.Since(start).Milliseconds())

	stopped := head != nil && head.reached
	exitCode := 0
	if err != nil && !stopped {
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			exitCode = exitStatus(ee.ProcessState)
		} else if errors.Is(err, exec.ErrWaitDelay) && c.ProcessState != nil {
			exitCode = exitStatus(c.ProcessState)
		} else {
			// The program could not be started.
			util.AppendErrorLog("runner.spawn", err)
			exitCode = 1
			if stderr.Len() == 0 {
				stderr.WriteString(err.Error())
			}
		}
	}
	out := stdout.String()
	if TailLines > 0 {
		out = lastLines(out, TailLines)
	}
	return Result{Stdout: out, Stderr: stderr.String(), ExitCode: exitCode, ExecMs: execMs, Stopped: stopped}
}

// plainName matches the name of a program, and not a path or a whole command in quotes.
var plainName = regexp.MustCompile(`^[A-Za-z0-9_.+-]+$`)

// missingFor is how long tok remembers that it could not find a program.
const missingFor = 7 * 24 * time.Hour

// notFound is the result of a command whose program tok can't find. A shell may still know the
// name, as a function or an alias, so the hook leaves the command alone from then on.
func notFound(cmd string) Result {
	msg := "tok: command not found: " + cmd
	if plainName.MatchString(cmd) {
		store.Open().SetMeta("missing:"+cmd, util.NowIso())
		msg += "\nIf it is a shell function or an alias, run the same command again: tok now leaves it alone."
	}
	return Result{Stderr: msg, ExitCode: 127}
}

// Unfit reports whether tok can't start a program with these arguments the way the shell does.
func Unfit(program string, args []string) bool {
	return missing(program) || onlyForShell(program, args)
}

// missing reports whether tok could not find a program lately, and still can't.
func missing(program string) bool {
	seen, ok := store.Open().GetMeta("missing:" + program)
	if !ok {
		return false
	}
	at, ok := util.ParseTime(seen)
	return ok && time.Since(at) < missingFor && !found(program)
}

// lineLimit passes writes through until max lines have gone by, then calls stop once and
// drops everything after. It runs on the goroutine that copies the command's stdout.
type lineLimit struct {
	w       io.Writer
	max     int
	lines   int
	reached bool
	stop    func()
}

func (l *lineLimit) Write(p []byte) (int, error) {
	if l.reached {
		return len(p), nil
	}
	for i, b := range p {
		if b != '\n' {
			continue
		}
		if l.lines++; l.lines == l.max {
			_, _ = l.w.Write(p[:i+1])
			l.reached = true
			l.stop()
			return len(p), nil
		}
	}
	_, _ = l.w.Write(p)
	return len(p), nil
}

// lastLines returns the last n lines of s. A final newline ends the last line rather than
// starting an empty one, as with tail.
func lastLines(s string, n int) string {
	end := len(s)
	if end > 0 && s[end-1] == '\n' {
		end--
	}
	i := end
	for count := 0; i > 0; i-- {
		if s[i-1] == '\n' {
			if count++; count == n {
				break
			}
		}
	}
	return s[i:]
}

// runInterruptible runs c, and when tok is told to stop it keeps waiting for the command so
// the output so far is not lost. The command normally gets the same signal from the terminal
// or from `timeout`; if it is still running half a second later the signal is passed on, and
// a second signal kills it.
func runInterruptible(c *exec.Cmd) error {
	sigs := make(chan os.Signal, 2)
	signal.Notify(sigs, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(sigs)
	if err := c.Start(); err != nil {
		return err
	}
	done := make(chan error, 1)
	go func() { done <- c.Wait() }()
	var forward <-chan time.Time
	var got os.Signal
	for {
		select {
		case err := <-done:
			return err
		case s := <-sigs:
			if got != nil {
				_ = c.Process.Kill()
				continue
			}
			Interrupted, got = true, s
			forward = time.After(500 * time.Millisecond)
		case <-forward:
			_ = c.Process.Signal(got)
		}
	}
}

func teeDir() string { return filepath.Join(util.DataDir(), "tee") }

var unsafeName = regexp.MustCompile(`[^A-Za-z0-9._-]+`)

const (
	teeMinDropped = 200 // below this, the pointer would cost about as much as it saves
	teeKeepFiles  = 50
	teeMaxAge     = 24 * time.Hour
)

// MaybeTee saves the full output to ~/.tok/tee when tok dropped part of it and the caller may
// need the rest, and appends a pointer to the saved file. It saves when a failing command's
// output was shortened, when a successful output was cut (tee.truncated), or always (tee.mode
// "always"). Small trims are never saved: the pointer would cost as much as it saves.
func MaybeTee(cfg config.TeeConfig, cmdType string, exitCode int, shown, raw string) string {
	if !cfg.Enabled || cfg.Mode == "never" || len(raw)-len(shown) < teeMinDropped {
		return shown
	}
	save := cfg.Mode == "always" || exitCode != 0 || (cfg.Truncated && util.WasTruncated(shown))
	if !save {
		return shown
	}
	util.EnsureDir(teeDir())
	_ = os.Chmod(teeDir(), 0o700) // earlier versions let other users in
	name := fmt.Sprintf("%d_%s.log", time.Now().UnixNano(), unsafeName.ReplaceAllString(cmdType, "-"))
	teePath := filepath.Join(teeDir(), name)
	if err := os.WriteFile(teePath, []byte(raw), 0o600); err != nil {
		util.AppendErrorLog("maybeTee", err)
		return shown
	}
	return fmt.Sprintf("%s\n[Full output: %s]", strings.TrimRight(shown, "\n"), teePath)
}

type teeFile struct {
	path string
	mod  time.Time
}

// teeFiles lists the saved outputs, newest first.
func teeFiles() []teeFile {
	entries, err := os.ReadDir(teeDir())
	if err != nil {
		return nil
	}
	var files []teeFile
	for _, e := range entries {
		info, err := e.Info()
		if err != nil || !info.Mode().IsRegular() {
			continue
		}
		files = append(files, teeFile{filepath.Join(teeDir(), e.Name()), info.ModTime()})
	}
	sort.Slice(files, func(i, j int) bool { return files[i].mod.After(files[j].mod) })
	return files
}

// CleanOldTeeFiles removes saved outputs older than a day and keeps at most the newest 50.
func CleanOldTeeFiles() {
	cutoff := time.Now().Add(-teeMaxAge)
	for i, f := range teeFiles() {
		if i >= teeKeepFiles || f.mod.Before(cutoff) {
			_ = os.Remove(f.path)
		}
	}
}

// ShowTee backs `tok show`: the full text of the nth most recent saved output (1 = latest),
// or a listing of what is saved.
func ShowTee(n int, list bool) (string, int) {
	files := teeFiles()
	if len(files) == 0 {
		return "No saved outputs. tok saves the full output when it has to shorten a failing or long result.", 0
	}
	if list {
		lines := []string{"Saved full outputs (newest first):"}
		for i, f := range files {
			name := filepath.Base(f.path)
			if j := strings.IndexByte(name, '_'); j >= 0 {
				name = name[j+1:]
			}
			lines = append(lines, fmt.Sprintf("  %2d  %s  %s", i+1, util.Pad(strings.TrimSuffix(name, ".log"), 24, false), util.RelativeTime(f.mod.UTC().Format(time.RFC3339))))
		}
		lines = append(lines, "", "Print one: tok show <n>")
		return strings.Join(lines, "\n"), 0
	}
	if n < 1 || n > len(files) {
		return fmt.Sprintf("No saved output #%d (have %d). List them: tok show --list", n, len(files)), 1
	}
	b, err := os.ReadFile(files[n-1].path)
	if err != nil {
		return "cannot read " + files[n-1].path, 1
	}
	return string(b), 0
}

// CheckHookVersion warns once a day if the installed hooks predate this build.
func CheckHookVersion(s *store.Store) {
	if last, ok := s.GetMeta("last_hook_check"); ok {
		if t, err := time.Parse(time.RFC3339Nano, last); err == nil && time.Since(t) < 24*time.Hour {
			return
		}
	}
	s.SetMeta("last_hook_check", util.NowIso())

	hookV, ok := s.GetMeta("hook_version")
	if !ok || hookV == "" {
		return
	}
	if hookV != constants.Version {
		fmt.Fprintf(os.Stderr, "tok: hooks are outdated (v%s -> v%s). Run: tok init\n", hookV, constants.Version)
	}
}
