//go:build !windows

package run

import "os/exec"

// buildCmd execs the command directly, without a shell.
func buildCmd(cmd string, args []string) *exec.Cmd {
	return exec.Command(cmd, args...)
}
