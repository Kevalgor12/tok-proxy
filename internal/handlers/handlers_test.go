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

	for _, c := range []struct{ name, in, want string }{
		{"cherry-pick", "On branch main\nCherry-pick currently in progress.\n  (run \"git cherry-pick --continue\" to continue)\n\nnothing to commit, working tree clean\n",
			"## main\nCherry-pick currently in progress\nnothing to commit, working tree clean"},
		{"revert", "On branch main\nYou are currently reverting commit 1a2b3c4.\n  (fix conflicts and run \"git revert --continue\")\n\nUnmerged paths:\n\tboth modified:   a.txt\n\nno changes added to commit (use \"git add\" and/or \"git commit -a\")\n",
			"## main\nreverting commit 1a2b3c4\nUU a.txt"},
		{"rebase", "interactive rebase in progress; onto 5d6e7f8\nLast command done (1 command done):\n   pick 1a2b3c4 First\nNext commands to do (2 remaining commands):\n   pick 2b3c4d5 Second\n   squash 3c4d5e6 Third\n  (use \"git rebase --edit-todo\" to view and edit)\n" +
			"You are currently rebasing branch 'x' on '5d6e7f8'.\n  (fix conflicts and then run \"git rebase --continue\")\n\nUnmerged paths:\n\tboth modified:   a.txt\n\nno changes added to commit (use \"git add\" and/or \"git commit -a\")\n",
			"interactive rebase in progress; onto 5d6e7f8\nLast command done (1 command done):\n   pick 1a2b3c4 First\nNext commands to do (2 remaining commands):\n   pick 2b3c4d5 Second\n   squash 3c4d5e6 Third\nrebasing branch 'x' on '5d6e7f8'\nUU a.txt"},
		{"without untracked files", "On branch main\nChanges not staged for commit:\n\tmodified:   a.txt\n\nUntracked files not listed (use -u option to show untracked files)\nno changes added to commit (use \"git add\" and/or \"git commit -a\")\n",
			"## main\nUntracked files not listed (use -u option to show untracked files)\n M a.txt"},
		{"stash", "On branch main\nnothing to commit, working tree clean\nYour stash currently has 2 entries\n", "## main\nYour stash currently has 2 entries\nnothing to commit, working tree clean"},
		{"only untracked", "On branch main\nUntracked files:\n\ta.txt\n\nnothing added to commit but untracked files present (use \"git add\" to track)\n", "## main\n?? a.txt"},
		{"unknown change", "On branch main\nChanges not staged for commit:\n\tunmerged:   a.txt\n", "On branch main\nChanges not staged for commit:\n\tunmerged:   a.txt"},
	} {
		if got := formatGitStatus(c.in, false, 150); got != c.want {
			t.Errorf("%s =\n%s\nwant\n%s", c.name, got, c.want)
		}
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

func TestGroupGrepMatches(t *testing.T) {
	raw := "src/a.go:3:\tfoo := 1\nsrc/a.go:9:\treturn foo\nb.go:1:foo()\nBinary file c.bin matches\n"
	got := groupGrepMatches(raw, false, 100, nil)
	want := "src/a.go\n  3: foo := 1\n  9: return foo\nb.go\n  1: foo()\nBinary file c.bin matches"
	if got != want {
		t.Errorf("grouped =\n%s\nwant\n%s", got, want)
	}
	if s := groupGrepMatches("", false, 100, nil); s != "" {
		t.Errorf("no matches = %q, want empty so the caller shows raw output", s)
	}
	// Windows paths keep their drive colon.
	if s := groupGrepMatches(`C:\repo\a.go:12:x`, false, 100, nil); s != "C:\\repo\\a.go\n  12: x" {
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

func TestFileCommands(t *testing.T) {
	dir := t.TempDir()
	write := func(name, content string) string {
		f := filepath.Join(dir, name)
		if err := os.WriteFile(f, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
		return f
	}
	empty, one, two := write("empty.txt", ""), write("one.md", "# Title\n\n\n\n#fff\n"), write("two.json", "\ufeff{\"a\": 1}")
	broken, gone := write("broken.json", "{\"a\": secret"), filepath.Join(dir, "gone")
	cfg := config.Defaults()
	for _, c := range []struct {
		name string
		got  Result
		want string
		exit int
	}{
		{"empty file", HandleCat([]string{empty}, false, cfg), "(empty file)", 0},
		{"markdown", HandleCat([]string{one}, false, cfg), "# Title\n\n\n\n#fff", 0},
		{"missing file", HandleCat([]string{gone}, false, cfg), "cannot read: " + gone, 1},
		{"no file", HandleCat(nil, false, cfg), "usage: tok cat <file>...", 2},
		{"two files", HandleCat([]string{empty, one}, false, cfg), "==> " + empty + " <==\n(empty file)\n==> " + one + " <==\n# Title\n\n\n\n#fff", 0},
		{"json with a byte order mark", HandleJson([]string{two}), "{\n  \"a\": \"number\"\n}", 0},
		{"broken json", HandleJson([]string{broken}), "invalid JSON: " + broken, 1},
		{"smart on an empty file", HandleSmart([]string{empty}), "(empty file)", 0},
	} {
		if c.got.Filtered != c.want || c.got.Exit != c.exit {
			t.Errorf("%s: exit %d, %q, want %q", c.name, c.got.Exit, c.got.Filtered, c.want)
		}
	}
	if !HandleJson([]string{broken}).Private {
		t.Error("the values of a broken JSON file may be shown")
	}
}
