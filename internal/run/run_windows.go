//go:build windows

package run

import (
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
)

// buildCmd starts a real executable (.exe/.com found on PATH) directly, skipping a cmd.exe
// process per call. Everything else goes through cmd.exe: the .cmd/.bat shims that npm, pnpm
// and yarn install, shell built-ins like dir, and unknown commands (so the "not recognized"
// message reads the way users expect).
func buildCmd(cmd string, args []string) *exec.Cmd {
	if p, err := exec.LookPath(cmd); err == nil {
		switch strings.ToLower(filepath.Ext(p)) {
		case ".exe", ".com":
			return exec.Command(p, args...)
		}
	}
	parts := make([]string, 0, len(args)+1)
	parts = append(parts, quoteWinArg(cmd))
	for _, a := range args {
		parts = append(parts, quoteWinArg(a))
	}
	// /s with one outer pair of quotes: cmd.exe strips exactly that pair and runs the rest
	// verbatim, so a quoted program path ("C:/Program Files/...") survives intact. The raw
	// command line is set via SysProcAttr so Go's own quoting doesn't touch it.
	c := exec.Command("cmd")
	c.SysProcAttr = &syscall.SysProcAttr{CmdLine: `cmd /d /s /c "` + strings.Join(parts, " ") + `"`}
	return c
}

func quoteWinArg(a string) string {
	if a == "" {
		return `""`
	}
	if !strings.ContainsAny(a, " \t\"&<>|^()") {
		return a
	}
	return `"` + strings.ReplaceAll(a, `"`, `""`) + `"`
}
