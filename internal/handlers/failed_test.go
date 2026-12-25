package handlers

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Kevalgor12/tok-proxy/internal/config"
)

// A file that holds nothing but comments is shown, or it would look empty.
func TestCatShowsAFileOfComments(t *testing.T) {
	file := filepath.Join(t.TempDir(), "__init__.py")
	if err := os.WriteFile(file, []byte("# Licence: MIT\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := HandleCat([]string{file}, false, config.Defaults()); got.Filtered != "# Licence: MIT" && got.Filtered != "# Licence: MIT\n" {
		t.Errorf("cat = %q", got.Filtered)
	}
}

// A git command that fails shows what git said, never a summary that sounds like success.
func TestFailedGitCommandsShowTheirMessage(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	dir := t.TempDir()
	if out, err := exec.Command("git", "init", dir).CombinedOutput(); err != nil {
		t.Fatalf("git init: %v\n%s", err, out)
	}
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("a\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{
		{"push", "nowhere", "main"},
		{"pull", "nowhere", "main"},
		{"fetch", "nowhere"},
		{"commit", "-m", "nothing staged"},
		{"branch", "-d", "nosuchbranch"},
	} {
		res := HandleGit(append([]string{"-C", dir}, args...), false, config.Defaults())
		if res.Exit == 0 || strings.HasPrefix(res.Filtered, "ok") || strings.HasPrefix(res.Filtered, "current:") || len(res.Filtered) < 15 {
			t.Errorf("git %s: exit %d, shown as %q", strings.Join(args, " "), res.Exit, res.Filtered)
		}
	}
}
