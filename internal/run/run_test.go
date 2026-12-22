package run

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/Kevalgor12/tok-proxy/internal/config"
	"github.com/Kevalgor12/tok-proxy/internal/util"
)

func TestRunEcho(t *testing.T) {
	t.Setenv("TOK_HOME", t.TempDir())
	r := Run("echo", []string{"hello"})
	if r.ExitCode != 0 {
		t.Fatalf("exit = %d, want 0 (stderr: %q)", r.ExitCode, r.Stderr)
	}
	if !strings.Contains(r.Stdout, "hello") {
		t.Errorf("stdout = %q, want to contain %q", r.Stdout, "hello")
	}
}

func TestRunUnknownIsNonZero(t *testing.T) {
	t.Setenv("TOK_HOME", t.TempDir())
	if r := Run("tok-nonexistent-cmd-xyz", nil); r.ExitCode == 0 {
		t.Error("unknown command should exit non-zero")
	}
}

func TestRunRealExecutable(t *testing.T) {
	t.Setenv("TOK_HOME", t.TempDir())
	r := Run("go", []string{"env", "GOOS"})
	if r.ExitCode != 0 || !strings.Contains(r.Stdout, runtime.GOOS) {
		t.Fatalf("go env GOOS = %q (exit %d, stderr %q), want %q", r.Stdout, r.ExitCode, r.Stderr, runtime.GOOS)
	}
}

func TestMaybeTee(t *testing.T) {
	t.Setenv("TOK_HOME", t.TempDir())
	cfg := config.Defaults().Tee
	raw := strings.Repeat("a long line of real output\n", 100)

	// A failing command whose output was shortened gets saved, with a pointer.
	out := MaybeTee(cfg, "npm test", 1, "3 failed", raw)
	if !strings.Contains(out, "[Full output: ") {
		t.Fatalf("failure not saved: %q", out)
	}
	saved, code := ShowTee(1, false)
	if code != 0 || saved != raw {
		t.Errorf("tok show did not return the full output (code %d, %d bytes)", code, len(saved))
	}

	// A successful output that tok cut short is saved too.
	if out := MaybeTee(cfg, "git diff", 0, "diff...\n[+80 more lines]", raw); !strings.Contains(out, "[Full output: ") {
		t.Errorf("truncated success not saved: %q", out)
	}
	// A successful summary that dropped nothing the caller asked for is not.
	if out := MaybeTee(cfg, "npm install", 0, "✓ Installed 12 packages", raw); out != "✓ Installed 12 packages" {
		t.Errorf("summary should not be saved: %q", out)
	}
	// Small trims never get a pointer: it would cost about as much as it saves.
	if out := MaybeTee(cfg, "git push", 1, "rejected", "rejected (non-fast-forward)"); out != "rejected" {
		t.Errorf("small trim should not be saved: %q", out)
	}
	off := cfg
	off.Mode = "never"
	if out := MaybeTee(off, "npm test", 1, "3 failed", raw); out != "3 failed" {
		t.Errorf("mode never should not save: %q", out)
	}

	list, _ := ShowTee(0, true)
	if !strings.Contains(list, "npm-test") || !strings.Contains(list, "git-diff") {
		t.Errorf("tok show --list = %q", list)
	}
	if _, code := ShowTee(99, false); code == 0 {
		t.Error("a missing entry should fail")
	}
}

func TestCleanOldTeeFilesKeepsNewest(t *testing.T) {
	t.Setenv("TOK_HOME", t.TempDir())
	util.EnsureDir(teeDir())
	for i := 0; i < teeKeepFiles+5; i++ {
		p := filepath.Join(teeDir(), fmt.Sprintf("%d_x.log", i))
		if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
		mod := time.Now().Add(time.Duration(i-teeKeepFiles-5) * time.Minute)
		_ = os.Chtimes(p, mod, mod)
	}
	old := filepath.Join(teeDir(), "old_x.log")
	_ = os.WriteFile(old, []byte("x"), 0o644)
	ancient := time.Now().Add(-48 * time.Hour)
	_ = os.Chtimes(old, ancient, ancient)

	CleanOldTeeFiles()
	if n := len(teeFiles()); n != teeKeepFiles {
		t.Errorf("kept %d files, want %d", n, teeKeepFiles)
	}
	if util.FileExists(old) {
		t.Error("a file older than a day should be removed")
	}
}
