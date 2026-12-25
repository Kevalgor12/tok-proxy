package util

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// SelfPath is the full path of the running program, written for a shell. The hooks are set up
// with it, since an AI tool may run them with a PATH that lacks tok's folder.
func SelfPath() string {
	exe, err := os.Executable()
	if err != nil {
		return "tok"
	}
	return shellPath(exe)
}

// SelfName is what a command line calls tok by: "tok" when the PATH leads to the running
// program, and its full path when the PATH has no tok or another one. It is a variable for tests.
var SelfName = func() string {
	exe, err := os.Executable()
	if err != nil {
		return "tok"
	}
	return nameOf(exe)
}

func nameOf(exe string) string {
	if found, err := exec.LookPath("tok"); err == nil {
		a, errA := os.Stat(exe)
		b, errB := os.Stat(found)
		if errA == nil && errB == nil && os.SameFile(a, b) {
			return "tok"
		}
	}
	return shellPath(exe)
}

var inQuotes = strings.NewReplacer("$", `\$`, "`", "\\`", `"`, `\"`)

// shellPath writes a path for a shell, with forward slashes, which Git Bash and Windows both
// take, and in quotes if it has a character that means something to a shell.
func shellPath(path string) string {
	path = filepath.ToSlash(path)
	if strings.ContainsAny(path, " \t'\"`$&;()[]{}<>|*?!#") {
		return `"` + inQuotes.Replace(path) + `"`
	}
	return path
}
