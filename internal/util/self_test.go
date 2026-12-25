package util

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestSelfName(t *testing.T) {
	name := "tok"
	if runtime.GOOS == "windows" {
		name = "tok.exe"
	}
	exe := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(exe, []byte("tok"), 0o755); err != nil {
		t.Fatal(err)
	}
	full := shellPath(exe)

	t.Setenv("PATH", t.TempDir())
	if got := nameOf(exe); got != full {
		t.Errorf("with no tok on the PATH: %q, want %q", got, full)
	}

	other := t.TempDir()
	if err := os.WriteFile(filepath.Join(other, name), []byte("another program"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", other)
	if got := nameOf(exe); got != full {
		t.Errorf("with another tok on the PATH: %q, want %q", got, full)
	}

	same := t.TempDir()
	if err := os.Link(exe, filepath.Join(same, name)); err != nil {
		t.Skip("can't link a file: ", err)
	}
	t.Setenv("PATH", same)
	if got := nameOf(exe); got != "tok" {
		t.Errorf("with this program on the PATH: %q, want tok", got)
	}
}

func TestShellPath(t *testing.T) {
	for path, want := range map[string]string{
		"/home/me/.local/bin/tok":      "/home/me/.local/bin/tok",
		"/Users/Jo Doe/bin/tok":        `"/Users/Jo Doe/bin/tok"`,
		"/home/o'brien/.local/bin/x":   `"/home/o'brien/.local/bin/x"`,
		"/srv/$team/tok":               `"/srv/\$team/tok"`,
		"C:/Users/KEVALG~1/tok.exe":    "C:/Users/KEVALG~1/tok.exe",
		"/home/josé/.local/bin/tok":    "/home/josé/.local/bin/tok",
		"C:/Program Files (x86)/t.exe": `"C:/Program Files (x86)/t.exe"`,
	} {
		if got := shellPath(path); got != want {
			t.Errorf("shellPath(%q) = %q, want %q", path, got, want)
		}
	}
}
