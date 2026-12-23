// Package run executes the real shell command behind a tok proxy call and captures its
// output, plus the tee (save the full output when tok had to drop part of it) and the
// hook-version check.
package run

import (
	"errors"
	"fmt"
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

// Run executes the command and captures stdout/stderr/exit code.
func Run(cmd string, args []string) Result {
	if p, ok := launchers[cmd]; ok {
		cmd, args = p[0], append(append([]string(nil), p[1:]...), args...)
	}
	start := time.Now()
	c := buildCmd(cmd, args)
	var stdout, stderr strings.Builder
	c.Stdout = &stdout
	if !DropStderr {
		c.Stderr = &stderr
	}
	// A background process the command left running can hold its output open long after it
	// exits; stop waiting for that output shortly after the command itself is done.
	c.WaitDelay = 2 * time.Second
	err := runInterruptible(c)
	execMs := int(time.Since(start).Milliseconds())

	exitCode := 0
	if err != nil {
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			exitCode = ee.ExitCode()
		} else if errors.Is(err, exec.ErrWaitDelay) && c.ProcessState != nil {
			exitCode = c.ProcessState.ExitCode()
		} else {
			// spawn error (command not found, etc.)
			util.AppendErrorLog("runner.spawn", err)
			exitCode = 1
			if stderr.Len() == 0 {
				stderr.WriteString(err.Error())
			}
		}
	}
	return Result{Stdout: stdout.String(), Stderr: stderr.String(), ExitCode: exitCode, ExecMs: execMs}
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
	name := fmt.Sprintf("%d_%s.log", time.Now().UnixNano(), unsafeName.ReplaceAllString(cmdType, "-"))
	teePath := filepath.Join(teeDir(), name)
	if err := os.WriteFile(teePath, []byte(raw), 0o644); err != nil {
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
