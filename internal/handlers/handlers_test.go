package handlers

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Kevalgor12/tok-proxy/internal/config"
)

func TestFormatGitStatus(t *testing.T) {
	long := `On branch main
Your branch is ahead of 'origin/main' by 2 commits.
  (use "git push" to publish your local commits)

Changes to be committed:
  (use "git restore --staged <file>..." to unstage)
	modified:   src/a.go
	new file:   src/b.go
	renamed:    old.go -> new.go

Changes not staged for commit:
  (use "git add <file>..." to update what will be committed)
	modified:   src/a.go
	deleted:    gone.txt

Untracked files:
  (use "git add <file>..." to include in what will be committed)
	notes.md
	tmp/

`
	want := "## main...origin/main [ahead 2]\nMM src/a.go\nA  src/b.go\nR  old.go -> new.go\n D gone.txt\n?? notes.md\n?? tmp/"
	if got := formatGitStatus(long, false, 150); got != want {
		t.Errorf("long form =\n%s\nwant\n%s", got, want)
	}

	clean := "On branch main\nYour branch is up to date with 'origin/main'.\n\nnothing to commit, working tree clean\n"
	if got := formatGitStatus(clean, false, 150); got != "## main...origin/main\nnothing to commit, working tree clean" {
		t.Errorf("clean = %q", got)
	}

	conflict := "On branch feat\nYou have unmerged paths.\n  (fix conflicts and run \"git commit\")\n\nUnmerged paths:\n  (use \"git add <file>...\" to mark resolution)\n\tboth modified:   x.go\n\n"
	if got := formatGitStatus(conflict, false, 150); got != "## feat\nYou have unmerged paths\nUU x.go" {
		t.Errorf("conflict = %q", got)
	}

	diverged := "On branch dev\nYour branch and 'origin/dev' have diverged,\nand have 1 and 3 different commits each, respectively.\n\nnothing to commit, working tree clean\n"
	if got := formatGitStatus(diverged, false, 150); !strings.HasPrefix(got, "## dev...origin/dev [ahead 1, behind 3]") {
		t.Errorf("diverged = %q", got)
	}
	if got := formatGitStatus("HEAD detached at 1a2b3c4\nnothing to commit, working tree clean\n", false, 150); !strings.HasPrefix(got, "## HEAD (detached at 1a2b3c4)") {
		t.Errorf("detached = %q", got)
	}

	// Short and porcelain output is already compact: it passes through.
	short := "## main...origin/main\n M a.go\n?? new.txt\n D old.go"
	if got := formatGitStatus(short+"\n", false, 150); got != short {
		t.Errorf("short form = %q", got)
	}
	// Output tok can't read is shown as is, never reported as clean.
	german := "Auf Branch main\nÄnderungen, die nicht zum Commit vorgemerkt sind:\n\tgeändert:       a.go\n"
	if got := formatGitStatus(german, false, 150); !strings.Contains(got, "a.go") {
		t.Errorf("unrecognized output was hidden: %q", got)
	}
	// Ultra mode keeps the counts.
	if s := formatGitStatus(" M a\n", true, 150); s != "1M" {
		t.Errorf("ultra = %q, want 1M", s)
	}
}

func TestFormatGitStatusCapsEntries(t *testing.T) {
	var b strings.Builder
	b.WriteString("On branch main\nUntracked files:\n")
	for i := 0; i < 75; i++ {
		fmt.Fprintf(&b, "\tf%02d.txt\n", i)
	}
	got := formatGitStatus(b.String(), false, 150)
	if !strings.Contains(got, "?? f59.txt") || strings.Contains(got, "?? f60.txt") || !strings.HasSuffix(got, "[+15 more files: 15 ??]") {
		t.Errorf("cap not applied:\n%s", got[len(got)-120:])
	}
}

func TestGroupTscErrors(t *testing.T) {
	raw := "src/a.ts(1,2): error TS2304: Cannot find name 'x'.\nsrc/a.ts(5,1): error TS2304: Cannot find name 'y'.\n"
	got := groupTscErrors(raw, false)
	if !strings.Contains(got, "src/a.ts: 2 errors") || !strings.Contains(got, "TS2304 (×2)") {
		t.Errorf("tsc = %q", got)
	}
	if s := groupTscErrors("", false); s != "✓ no errors" {
		t.Errorf("no errors = %q", s)
	}
}

func TestGroupGrepMatches(t *testing.T) {
	raw := "src/a.go:3:\tfoo := 1\nsrc/a.go:9:\treturn foo\nb.go:1:foo()\nBinary file c.bin matches\n"
	got := groupGrepMatches(raw, false, 100)
	want := "src/a.go\n  3: foo := 1\n  9: return foo\nb.go\n  1: foo()\nBinary file c.bin matches"
	if got != want {
		t.Errorf("grouped =\n%s\nwant\n%s", got, want)
	}
	if s := groupGrepMatches("", false, 100); s != "" {
		t.Errorf("no matches = %q, want empty so the caller shows raw output", s)
	}
	// Windows paths keep their drive colon.
	if s := groupGrepMatches(`C:\repo\a.go:12:x`, false, 100); s != "C:\\repo\\a.go\n  12: x" {
		t.Errorf("windows path = %q", s)
	}
}

func TestHandleCatStripsComments(t *testing.T) {
	f := filepath.Join(t.TempDir(), "x.go")
	if err := os.WriteFile(f, []byte("// header comment\npackage x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	res := HandleCat([]string{f}, false, config.Defaults())
	if strings.Contains(res.Filtered, "header comment") {
		t.Errorf("comment not stripped: %q", res.Filtered)
	}
	if !strings.Contains(res.Filtered, "package x") {
		t.Errorf("code dropped: %q", res.Filtered)
	}
}
