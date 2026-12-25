//go:build !windows

package run

import (
	"os"
	"os/exec"
	"syscall"
)

// buildCmd execs the command directly, without a shell.
func buildCmd(cmd string, args []string) *exec.Cmd {
	return exec.Command(cmd, args...)
}

// found reports whether there is a program to start for cmd.
func found(cmd string) bool {
	_, err := exec.LookPath(cmd)
	return err == nil
}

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
