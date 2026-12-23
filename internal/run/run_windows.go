//go:build windows

package run

import (
	"os"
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
			c := exec.Command(p, args...)
			if posixRuntime(p) {
				c.SysProcAttr = &syscall.SysProcAttr{CmdLine: posixCommandLine(p, args)}
			}
			return c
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

// posixRuntime reports whether exe is built on the MSYS2 or Cygwin runtime, like the grep,
// find and ls that come with Git for Windows. Started by a native program such as tok,
// these parse their own command line: they expand wildcards, braces and ~ in unquoted
// arguments, so a grep pattern like run* or a{2,3} would turn into file names.
func posixRuntime(exe string) bool {
	dir := filepath.Dir(exe)
	for _, dll := range []string{"msys-2.0.dll", "cygwin1.dll"} {
		if _, err := os.Stat(filepath.Join(dir, dll)); err == nil {
			return true
		}
	}
	return false
}

// posixCommandLine puts every argument in double quotes, which such a runtime leaves
// unexpanded; the shell already expanded what it meant to. Inside quotes the runtime reads
// \\ as \ and \" as ", so a backslash before another backslash, a quote or the closing
// quote is doubled, and a quote is escaped.
func posixCommandLine(exe string, args []string) string {
	var b strings.Builder
	b.WriteString(syscall.EscapeArg(exe))
	for _, a := range args {
		b.WriteString(` "`)
		for i := 0; i < len(a); i++ {
			if a[i] == '"' || (a[i] == '\\' && (i+1 == len(a) || a[i+1] == '\\' || a[i+1] == '"')) {
				b.WriteByte('\\')
			}
			b.WriteByte(a[i])
		}
		b.WriteByte('"')
	}
	return b.String()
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
