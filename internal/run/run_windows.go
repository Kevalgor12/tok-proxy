//go:build windows

package run

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
)

// buildCmd starts a real executable (.exe/.com found on PATH) directly, skipping a cmd.exe
// process per call. Everything else goes through cmd.exe: the .cmd/.bat shims that npm, pnpm
// and yarn install, and built-ins like dir.
func buildCmd(cmd string, args []string) *exec.Cmd {
	p, err := lookPath(cmd)
	if err == nil {
		switch strings.ToLower(filepath.Ext(p)) {
		case ".exe", ".com":
			c := exec.Command(p, args...)
			if posixRuntime(p) {
				c.SysProcAttr = &syscall.SysProcAttr{CmdLine: posixCommandLine(p, args)}
			}
			return c
		}
		cmd = filepath.FromSlash(p)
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
	c.SysProcAttr = &syscall.SysProcAttr{CmdLine: `cmd /e:on /v:off /d /s /c "` + strings.Join(parts, " ") + `"`}
	if err != nil {
		c.Env = append(os.Environ(), notCurrentDir+"=1")
	}
	return c
}

// builtins are the commands of cmd.exe itself.
var builtins = strings.Fields("assoc break call cd chdir cls color copy date del dir echo endlocal erase exit for ftype " +
	"goto if md mkdir mklink move path pause popd prompt pushd rd rem ren rename rmdir set setlocal shift start time title type ver verify vol")

// found reports whether there is a program or a built-in to start for cmd.
func found(cmd string) bool {
	_, err := lookPath(cmd)
	return err == nil || slices.Contains(builtins, strings.ToLower(cmd))
}

// refusal says why tok can't run a program with these arguments, or "". Batch files and built-ins
// go through cmd.exe, which takes a line break for the end of the command.
func refusal(cmd string, args []string) string {
	p, err := lookPath(cmd)
	ext := strings.ToLower(filepath.Ext(p))
	if (err == nil && (ext == ".exe" || ext == ".com")) || !slices.ContainsFunc(args, func(a string) bool { return strings.ContainsAny(a, "\r\n") }) {
		return ""
	}
	return "Windows can't pass " + cmd + " an argument with a line break. Run it without tok."
}

// onlyForShell reports whether Git Bash can run something that Windows itself can't: a script
// without an extension, or a line break in an argument of one that has a batch file as well.
func onlyForShell(program string, args []string) bool {
	if strings.ContainsAny(program, `/\`) && !found(program) {
		return true
	}
	return refusal(program, args) != ""
}

func exitStatus(state *os.ProcessState) int { return state.ExitCode() }

// notCurrentDir is the variable that stops Windows from looking for a program in the current
// folder before PATH. Git Bash and PowerShell never look there, so a git.bat that came with a
// project must not run in place of git.
const notCurrentDir = "NoDefaultCurrentDirectoryInExePath"

// lookPath is exec.LookPath without the current folder. The variable is set only for the
// lookup, since the scripts a command runs may count on the usual behavior.
func lookPath(name string) (string, error) {
	if _, set := os.LookupEnv(notCurrentDir); !set {
		os.Setenv(notCurrentDir, "1")
		defer os.Unsetenv(notCurrentDir)
	}
	p, err := exec.LookPath(name)
	if errors.Is(err, exec.ErrDot) { // it is in a relative folder on the PATH, where a shell looks too
		return filepath.Abs(p)
	}
	return p, err
}

// inBackground takes a program out of the console and the process group that tok runs in.
var inBackground = &syscall.SysProcAttr{CreationFlags: detachedProcess | syscall.CREATE_NEW_PROCESS_GROUP}

const detachedProcess = 0x8 // DETACHED_PROCESS of the Windows API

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

// quoteWinArg quotes an argument for cmd.exe and for the program it starts. cmd.exe expands
// %NAME% even inside quotes, and a value with a quote in it would let the rest run as a
// command, so each % is followed by %cd:~,%, which is always empty: that leaves a plain %.
// The program reads a backslash before a quote as an escape, so those are doubled.
func quoteWinArg(a string) string {
	if a != "" && !strings.ContainsAny(a, " \t\"&<>|^()%") {
		return a
	}
	var b strings.Builder
	b.WriteByte('"')
	slashes := 0
	for i := 0; i < len(a); i++ {
		switch a[i] {
		case '\\':
			slashes++
		case '"':
			b.WriteString(strings.Repeat(`\`, slashes) + `"`)
			slashes = 0
		case '%':
			b.WriteString("%%cd:~,")
			slashes = 0
		default:
			slashes = 0
		}
		b.WriteByte(a[i])
	}
	b.WriteString(strings.Repeat(`\`, slashes) + `"`)
	return b.String()
}
