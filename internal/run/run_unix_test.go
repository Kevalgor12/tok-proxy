//go:build !windows

package run

import (
	"strings"
	"syscall"
	"testing"
	"time"
)

// A signal sent to tok alone (not its process group) is passed on to the command, and the
// output printed before it stopped is kept.
func TestRunKeepsOutputWhenInterrupted(t *testing.T) {
	t.Setenv("TOK_HOME", t.TempDir())
	Interrupted = false
	defer func() { Interrupted = false }()
	go func() {
		time.Sleep(300 * time.Millisecond)
		_ = syscall.Kill(syscall.Getpid(), syscall.SIGTERM)
	}()
	start := time.Now()
	r := Run("sh", []string{"-c", "echo started; exec sleep 10"})
	if !Interrupted {
		t.Fatal("Interrupted not set")
	}
	if !strings.Contains(r.Stdout, "started") {
		t.Errorf("stdout = %q", r.Stdout)
	}
	if time.Since(start) > 5*time.Second {
		t.Error("the command was not stopped")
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
