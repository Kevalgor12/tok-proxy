// Package run executes the real shell command behind a tok proxy call and captures its
// output, plus the tee (save the full output when tok had to drop part of it) and the
// hook-version check.
package run

import (
	"bytes"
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
	"sync/atomic"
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

// resolve returns the program that stands for cmd and its arguments, or a result that says why tok
// can't run it.
func resolve(cmd string, args []string) (string, []string, *Result) {
	if p, ok := launchers[cmd]; ok {
		cmd, args = p[0], append(append([]string(nil), p[1:]...), args...)
	}
	if !found(cmd) {
		r := notFound(cmd)
		return "", nil, &r
	}
	if why := refusal(cmd, args); why != "" {
		return "", nil, &Result{Stderr: "tok: " + why, ExitCode: 126}
	}
	return cmd, args, nil
}

// Run executes the command and captures stdout/stderr/exit code.
func Run(cmd string, args []string) Result {
	cmd, args, problem := resolve(cmd, args)
	if problem != nil {
		return *problem
	}
	begin := time.Now()
	// What is piped into tok is for the command. From a terminal it gets nothing, since tok
	// shows a question that it asks only after it exits.
	var in *os.File
	if info, err := os.Stdin.Stat(); err == nil && (info.Mode().IsRegular() || info.Mode()&fs.ModeNamedPipe != 0) {
		in = os.Stdin
	}
	outPipe, err := newPipe()
	if err != nil {
		return notStarted(err)
	}
	errPipe, err := newPipe()
	if err != nil {
		return notStarted(err)
	}
	errOut := errPipe.w
	if DropStderr {
		errOut = nil
	}
	sigs := stopSignals()
	defer signal.Stop(sigs)
	c, err := start(cmd, args, in, outPipe.w, errOut)
	outPipe.w.Close()
	errPipe.w.Close()
	if err != nil {
		return notStarted(err)
	}

	all := &output{}
	head := &lineLimit{w: stream{all, &all.out, os.Stdout}, max: HeadLines, stop: func() { _ = c.Process.Kill() }}
	go outPipe.passTo(head)
	go errPipe.passTo(stream{all, &all.err, os.Stderr})

	// When tok is told to stop, it keeps waiting for the command, so the output so far is not
	// lost. The command normally gets the same signal from the terminal or from `timeout`. If it
	// is still running half a second later, the signal is passed on, and a second signal kills it.
	exitCode := wait(c, sigs, func(s os.Signal) {
		if Interrupted {
			_ = c.Process.Kill()
			return
		}
		Interrupted = true
		time.AfterFunc(500*time.Millisecond, func() { _ = c.Process.Signal(s) })
	})
	open := stillOpen(outPipe, errPipe)
	stdout, stderr := all.take()
	stopped := head.reached.Load()
	if stopped {
		exitCode = 0
	} else {
		for _, p := range open {
			keepReading(p)
		}
	}
	if TailLines > 0 {
		stdout = lastLines(stdout, TailLines)
	}
	return Result{Stdout: stdout, Stderr: stderr, ExitCode: exitCode, ExecMs: int(time.Since(begin).Milliseconds()), Stopped: stopped}
}

// Attached runs the command with the stdin, stdout, and stderr of tok itself, so it works as it
// does without tok. The result has no output, except for the reason why the command didn't start.
func Attached(cmd string, args []string) Result {
	cmd, args, problem := resolve(cmd, args)
	if problem != nil {
		return *problem
	}
	begin := time.Now()
	errOut := os.Stderr
	if DropStderr {
		errOut = nil
	}
	sigs := stopSignals()
	defer signal.Stop(sigs)
	c, err := start(cmd, args, os.Stdin, os.Stdout, errOut)
	if err != nil {
		return notStarted(err)
	}
	exitCode := wait(c, sigs, func(s os.Signal) {
		if s != os.Interrupt { // a terminal sends Ctrl+C to the command as well
			_ = c.Process.Signal(s)
		}
	})
	return Result{ExitCode: exitCode, ExecMs: int(time.Since(begin).Milliseconds())}
}

// start starts the command with these files as its standard streams. Without a file, a stream is
// empty.
func start(cmd string, args []string, in, out, errOut *os.File) (*exec.Cmd, error) {
	with := func(c *exec.Cmd) *exec.Cmd {
		if in != nil {
			c.Stdin = in
		}
		if out != nil {
			c.Stdout = out
		}
		if errOut != nil {
			c.Stderr = errOut
		}
		return c
	}
	c := with(buildCmd(cmd, args))
	err := c.Start()
	if errors.Is(err, syscall.ENOEXEC) && isText(c.Path) { // a script without a #! line, which a shell runs itself
		c = with(exec.Command("/bin/sh", append([]string{c.Path}, args...)...))
		err = c.Start()
	}
	return c, err
}

// isText reports whether a file starts like a script. A program for another kind of computer has
// zero bytes there.
func isText(path string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	start := make([]byte, 80)
	n, _ := io.ReadFull(f, start)
	return !bytes.Contains(start[:n], []byte{0})
}

// stopSignals returns a channel for the signals that ask tok to stop. One that tok was started to
// ignore, as with nohup, stays ignored.
func stopSignals() chan os.Signal {
	sigs := make(chan os.Signal, 2)
	for _, s := range []os.Signal{os.Interrupt, syscall.SIGTERM, syscall.SIGHUP} {
		if !signal.Ignored(s) {
			signal.Notify(sigs, s)
		}
	}
	return sigs
}

// wait waits for the command to end and returns its exit code. It calls told for each signal.
func wait(c *exec.Cmd, sigs <-chan os.Signal, told func(os.Signal)) int {
	done := make(chan error, 1)
	go func() { done <- c.Wait() }()
	for {
		select {
		case err := <-done:
			if c.ProcessState == nil {
				util.AppendErrorLog("run.wait", err)
				return 1
			}
			return exitStatus(c.ProcessState)
		case s := <-sigs:
			told(s)
		}
	}
}

// notStarted is the result of a command that the system refused to start.
func notStarted(err error) Result {
	util.AppendErrorLog("run.start", err)
	return Result{Stderr: "tok: " + err.Error(), ExitCode: 126}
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
// drops everything after. With a max of 0 there is no limit.
type lineLimit struct {
	w       io.Writer
	max     int
	lines   int
	reached atomic.Bool
	stop    func()
}

func (l *lineLimit) Write(p []byte) (int, error) {
	switch {
	case l.max == 0:
		return l.w.Write(p)
	case l.reached.Load():
		return len(p), nil
	}
	for i, b := range p {
		if b != '\n' {
			continue
		}
		if l.lines++; l.lines == l.max {
			_, _ = l.w.Write(p[:i+1])
			l.reached.Store(true)
			l.stop()
			return len(p), nil
		}
	}
	return l.w.Write(p)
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
