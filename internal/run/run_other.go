//go:build !windows

package run

import (
	"errors"
	"os"
	"os/exec"
	"syscall"
)

// buildCmd execs the command directly, without a shell.
func buildCmd(cmd string, args []string) *exec.Cmd {
	c := exec.Command(cmd, args...)
	if errors.Is(c.Err, exec.ErrDot) {
		c.Err = nil // see found
	}
	return c
}

// found reports whether there is a program to start for cmd. Like a shell, it also takes one from
// a relative folder on the PATH, such as ./node_modules/.bin, for which Go returns ErrDot.
func found(cmd string) bool {
	_, err := exec.LookPath(cmd)
	return err == nil || errors.Is(err, exec.ErrDot)
}

// inBackground takes a program out of the terminal and the process group that tok runs in.
var inBackground = &syscall.SysProcAttr{Setsid: true}

// exitStatus returns the exit code of a command as a shell reports it: 128 plus the signal for
// one that a signal ended.
func exitStatus(state *os.ProcessState) int {
	if ws, ok := state.Sys().(syscall.WaitStatus); ok && ws.Signaled() {
		return 128 + int(ws.Signal())
	}
	return state.ExitCode()
}

func refusal(string, []string) string { return "" }

func onlyForShell(string, []string) bool { return false }
