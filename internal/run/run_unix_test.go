//go:build !windows

package run

import (
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// A signal sent to tok alone (not its process group) is passed on to the command, and the
// output printed before it stopped is kept.
func TestRunKeepsOutputWhenInterrupted(t *testing.T) {
	t.Setenv("TOK_HOME", t.TempDir())
	defer func() { Interrupted = false }()
	for _, sig := range []syscall.Signal{syscall.SIGTERM, syscall.SIGHUP} {
		Interrupted = false
		time.AfterFunc(300*time.Millisecond, func() { _ = syscall.Kill(syscall.Getpid(), sig) })
		start := time.Now()
		r := Run("sh", []string{"-c", "echo started; exec sleep 10"})
		if !Interrupted || !strings.Contains(r.Stdout, "started") || r.ExitCode != 128+int(sig) {
			t.Errorf("%v: interrupted %v, result %+v", sig, Interrupted, r)
		}
		if time.Since(start) > 5*time.Second {
			t.Errorf("%v: the command was not stopped", sig)
		}
	}
}

// A command that runs on tok's own streams gets the signal as well.
func TestAttachedPassesSignalsOn(t *testing.T) {
	t.Setenv("TOK_HOME", t.TempDir())
	time.AfterFunc(300*time.Millisecond, func() { _ = syscall.Kill(syscall.Getpid(), syscall.SIGTERM) })
	start := time.Now()
	if r := Attached("sleep", []string{"10"}); r.ExitCode != 128+int(syscall.SIGTERM) || Interrupted || time.Since(start) > 5*time.Second {
		t.Errorf("result %+v after %v", r, time.Since(start))
	}
}

// With nohup, tok goes on when the terminal closes.
func TestIgnoredSignalsStayIgnored(t *testing.T) {
	signal.Ignore(syscall.SIGHUP)
	defer signal.Reset(syscall.SIGHUP)
	sigs := stopSignals()
	defer signal.Stop(sigs)
	_ = syscall.Kill(syscall.Getpid(), syscall.SIGHUP)
	select {
	case s := <-sigs:
		t.Errorf("got %v", s)
	case <-time.After(200 * time.Millisecond):
	}
}

// A shell runs a script without a #! line itself.
func TestRunScriptWithoutShebang(t *testing.T) {
	t.Setenv("TOK_HOME", t.TempDir())
	script := filepath.Join(t.TempDir(), "hello")
	if err := os.WriteFile(script, []byte("echo \"hi $1\"\nexit 3\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if r := Run(script, []string{"a b"}); r.Stdout != "hi a b\n" || r.ExitCode != 3 {
		t.Errorf("result = %+v", r)
	}
	if err := os.WriteFile(script, []byte("\x7fELF\x02\x01\x01\x00echo hi\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if r := Run(script, nil); r.Stdout != "" || r.ExitCode != 126 {
		t.Errorf("a program for another computer: %+v", r)
	}
}

// When nobody reads tok's output any more, the command notices it, as it would without tok.
func TestRunStopsWithItsReader(t *testing.T) {
	defer func(n int, f *os.File) { maxHeld, Streamed, os.Stdout = n, 0, f }(maxHeld, os.Stdout)
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	r.Close()
	defer w.Close()
	maxHeld, os.Stdout = 1000, w
	start := time.Now()
	if runWriter(t, "endless"); time.Since(start) > 5*time.Second {
		t.Errorf("the command went on for %v", time.Since(start))
	}
}

func TestRunReportsSignalsLikeAShell(t *testing.T) {
	t.Setenv("TOK_HOME", t.TempDir())
	if r := Run("sh", []string{"-c", "kill -9 $$"}); r.ExitCode != 137 {
		t.Errorf("exit = %d, want 137", r.ExitCode)
	}
}

// A background process that keeps the output pipe open must not keep tok waiting.
func TestRunDoesNotWaitForBackgroundChildren(t *testing.T) {
	t.Setenv("TOK_HOME", t.TempDir())
	start := time.Now()
	r := Run("sh", []string{"-c", "sleep 10 & echo done"})
	if r.ExitCode != 0 || !strings.Contains(r.Stdout, "done") {
		t.Errorf("result = %+v", r)
	}
	if time.Since(start) > 6*time.Second {
		t.Errorf("waited %v for a background child", time.Since(start))
	}
}
