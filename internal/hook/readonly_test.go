package hook

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// makeRepo gives a folder what tok needs to see in a git repository.
func makeRepo(t *testing.T, dir string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(dir, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".git", "HEAD"), []byte("ref: refs/heads/main\n"), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestRunsUnasked(t *testing.T) {
	root := t.TempDir()
	makeRepo(t, root)
	slash := filepath.ToSlash(root)
	reads := []string{
		"git status", "git status -sb", "git diff --stat HEAD~1 -- src/a.go", "git log --oneline -20",
		"git log --format='%h %s' -n 5", "git show HEAD:src/a.go", "git log main..dev", "git branch -a",
		"git branch --list 'feat*'", "git tag", "git tag -l 'v1*'", "git remote -v", "git stash list",
		"git config --get user.name", "git rev-parse --short HEAD",
		"ls", "ls -la src", "ls *.go", "ls " + slash + "/src", "cat a.txt | head -5",
		"grep -rn 'func (r *Rule)' .", "grep -rn /api/v1 src", "grep -A5 -e /api/ src", "grep x --include=*.go -r .",
		"rg -n 'foo|bar' -g '*.go' src", "find . -name '*.go' -maxdepth 2", `find . \( -name a -o -name b \)`,
		"diff a.txt b.txt", "gh pr view 12 --json title", "gh run list -L 5", "docker ps -a", "docker logs --tail 50 web",
		"echo '=== status ===' && git status", "cd src && ls", "cd " + slash + " && git status", "cd . && git log",
		"git status 2>&1", "git status 2>/dev/null; git diff", "pwd",
		"git grep -n /api/ src", "git grep -e /api/ -- src", "git rev-list --count HEAD", "git describe --tags --abbrev=0",
		"git for-each-ref --format='%(refname:short)' refs/heads", "git cat-file -p HEAD:src/a.go", "git shortlog -sn HEAD",
		"sed -n '10,20p' src/a.go", "sed -n '1,5p;9p' a.txt b.txt", "git diff | head -5; sed -n 3p a.txt",
		"grep --color KEY a.txt", "grep --color=never -rn KEY src", "grep x .g*/a.txt b", "git diff -- . ':!dist'",
		"git log --pretty=oneline -3", "ls -R src", "du -sh .", "wc -l a.txt", "diff -u a.txt b.txt",
	}
	for _, cmd := range reads {
		if !runsUnasked(cmd, root, root, nil) {
			t.Errorf("should count as read-only: %s", cmd)
		}
	}
	others := []string{
		// Commands that write, run programs, or reach other hosts.
		"git push", "git commit -m x", "git diff --output=x", "git diff --outp=x", "git diff --ext-diff",
		"git -c core.pager=x log", "git branch new", "git branch -D old", "git branch new --list", "git tag v1",
		"git remote add x y", "git stash", "git stash pop", "git reflog expire", "git reflog write a b c d",
		"git config user.name x", "git log --format=%G?", "git log --format=mine", "git grep -O x",
		"git grep x /etc/passwd", "git grep --open-files-in-pager=./x foo", "git cat-file --textconv HEAD:a", "git for-each-ref --format=x",
		"sed -i s/a/b/ x", "sed -n 5p -i a.txt", "sed -n 5p *", "sed -n '1w out' a.txt", "sed -n '1e rm x' a.txt", "sed -n '5p;w out' a.txt",
		"sed -n 5p /etc/passwd", "sed -n -f script a.txt", "sed 5p a.txt",
		"find . -delete", "find . -name x -exec rm {} ;", "find . -name *.go", "rg --pre ./x foo", "rg foo *",
		"gh pr view --web", "gh api repos/x/y", "gh pr view https://example.com/a/b/pull/1", "gh pr list -R evil.com/a/b",
		"gh auth status --show-token", "docker run x", "docker inspect -f '{{.Env}}' web",
		"npm test", "go test ./...", "curl https://example.com", "rm x", "sort -o a b", "tok git status",
		// Files outside the project.
		"cat /etc/passwd", "ls ..", "ls ../other", "ls src/../../x", "cat ~/.ssh/id_rsa", `cat C:\Users\x`, "cat C:/Users/x",
		"grep x /etc/passwd", "grep -f/etc/passwd x", "grep -e x /etc/passwd", "grep -r x ..", "find / -name x",
		"diff a //server/share", "wc --files0-from=/etc/x",
		// An option whose value may be left out must not swallow the pattern, or a file.
		"grep --color KEY ../a.txt", "grep --context KEY ../a.txt", "grep -r --color KEY ../other", "grep -e5 ../a.txt",
		"rg -e5 ../a.txt", "git status --untracked-files ../other", "git log --pretty ../a.txt",
		// Links inside a folder, lists of files, and names that stand for the folder above.
		"grep -R KEY .", "find -L . -name x", "find . -follow", "ls -LR src", "ls --deref src", "du -aL src", "diff -r src other",
		"diff --recursive src other", "wc --files0-from=list", "wc --files0=list", "du --files0-from=list",
		"ls .*", "cat .*/a.txt", "cat .?/a.txt", "grep -r KEY .*", "git grep KEY :/", "git log -p -- ':(top)'", "git log -- ':!../x'",
		// Programs that a read may start, and a find that may be another program.
		"git for-each-ref --sort=signature", "git for-each-ref --sort signature:key", "find . -name '*.log' -rm",
		// Shell syntax that hides what runs.
		"ls $HOME", "echo $(rm x)", "git status > out", "git status &", "git status\nrm x", "FOO=1 git status",
		"PAGER=x git log", `"git" status`, "echo a > b", "ls {a,b}", "timeout 5 git status",
		// Combinations.
		"rm x && git status", "git status; npm test", "cd src && git status", "cd .. && git status", "cd src && cd a && ls",
		"cd && ls", "cd - && ls",
		// Ways to the home folder, or to another command's path.
		"cd -P && cat .ssh/id_rsa", "cd -L; ls", "cd -- && ls", "cd -1 && ls", "cd ~ && ls", "command cd /etc && ls", "cat =ls",
		"cd \".\r.\" && ls", "echo 'a\rb'",
	}
	for _, cmd := range others {
		if runsUnasked(cmd, root, root, nil) {
			t.Errorf("should not count as read-only: %s", cmd)
		}
	}
	if runsUnasked("git status", filepath.Dir(root), root, nil) || runsUnasked("git status", root, "", nil) {
		t.Error("a command outside the project, or with no known project, should not count")
	}
	if share := "//server/share/app"; runsUnasked("ls", share, share, nil) {
		t.Error("a project on a network path should not count, as tok can't look for links there")
	}
	if err := os.WriteFile(filepath.Join(root, "HEAD"), []byte("ref: refs/heads/main\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if runsUnasked("git status", root, root, nil) || !runsUnasked("ls", root, root, nil) {
		t.Error("only git should be refused in a folder that is laid out like a repository")
	}
}

// link makes name a link to the folder target. Windows allows a junction where it refuses a
// symlink.
func link(t *testing.T, target, name string) {
	t.Helper()
	err := os.Symlink(target, name)
	if err != nil && runtime.GOOS == "windows" {
		err = exec.Command("cmd", "/c", "mklink", "/J", name, target).Run()
	}
	if err != nil {
		t.Skip("can't make a link: ", err)
	}
}

func TestRunsUnaskedFollowsPaths(t *testing.T) {
	root, outside := t.TempDir(), t.TempDir()
	src := filepath.Join(root, "src", "deep")
	if err := os.MkdirAll(src, 0o755); err != nil {
		t.Fatal(err)
	}
	link(t, outside, filepath.Join(root, "link"))
	link(t, outside, filepath.Join(root, "donn\u00e9es"))
	link(t, root, filepath.Join(outside, "back"))
	cases := []struct {
		cwd, cmd string
		want     bool
	}{
		{src, "cat ../a.txt", true},
		{src, "cat ../../a.txt", true},
		{src, "cat ../../../a.txt", false},
		{src, "cd .. && ls", true},
		{src, "cd ../../.. && ls", false},
		{root, "cat src/../a.txt", false},
		{root, "cat link", false},
		{root, "cat link/id_rsa", false},
		{root, "cat link/../a.txt", false},
		{root, "cat donn\u00e9es/id_rsa", false},
		{root, "cd link && cat id_rsa", false},
		{root, "cd link; ls", false},
		{root, "grep -r x link", false},
		{root, "git diff link/a link/b", false},
		{root, "ls missing/id_rsa", true},
		{filepath.Join(root, "link"), "ls", false},
		{filepath.Join(outside, "back"), "ls", false},
	}
	for _, c := range cases {
		if got := runsUnasked(c.cmd, c.cwd, root, nil); got != c.want {
			t.Errorf("in %s, %s = %v, want %v", c.cwd, c.cmd, got, c.want)
		}
	}
}

func TestOrdinaryRepo(t *testing.T) {
	base := t.TempDir()
	mk := func(p string) string {
		dir := filepath.Join(base, filepath.FromSlash(p))
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		return dir
	}
	write := func(dir, name, content string) {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	mk("repo/.git/worktrees/wt")
	sub := mk("repo/src")
	if ordinaryRepo(sub) {
		t.Error("git passes over a .git folder that holds no repository")
	}
	makeRepo(t, filepath.Join(base, "repo"))
	if !ordinaryRepo(sub) {
		t.Error("a folder of a normal repository was refused")
	}

	// A folder with a HEAD file may be a repository of its own, with hooks and config.
	bare := mk("repo/bare")
	write(bare, "HEAD", "ref: refs/heads/main\n")
	if ordinaryRepo(bare) || ordinaryRepo(mk("repo/bare/x")) {
		t.Error("a folder laid out like a repository was accepted")
	}

	// Git also accepts a HEAD that is a link to a branch without commits.
	if dangling := mk("repo/dangling"); os.Symlink("refs/heads/none", filepath.Join(dangling, "HEAD")) == nil && ordinaryRepo(dangling) {
		t.Error("a folder with a dangling HEAD link was accepted")
	}

	// A worktree is fine only when its repository links back to it.
	wt := mk("wt")
	admin := filepath.Join(base, "repo", ".git", "worktrees", "wt")
	write(wt, ".git", "gitdir: "+filepath.ToSlash(admin)+"\n")
	if ordinaryRepo(wt) {
		t.Error("a .git file without a link back was accepted")
	}
	write(admin, "gitdir", filepath.ToSlash(filepath.Join(wt, ".git"))+"\n")
	if !ordinaryRepo(wt) {
		t.Error("a linked worktree was refused")
	}
	other := mk("other")
	write(other, ".git", "gitdir: ../repo/.git/worktrees/wt\n")
	if ordinaryRepo(other) {
		t.Error("a .git file that borrows another worktree's data was accepted")
	}
	write(other, ".git", "gitdir: //server/share/.git/worktrees/wt\n")
	if worktreeData(filepath.Join(other, ".git")) != "" {
		t.Error("a .git file may not point to another computer")
	}
}

// Every option takes part in a lookup by name, so a typo would only show as a lost approval.
func TestReadersAreWellFormed(t *testing.T) {
	for name, r := range readers {
		seen := map[string]bool{}
		for _, o := range strings.Fields(r.options) {
			opt := strings.TrimSuffix(strings.TrimSuffix(o, "[=]"), "=")
			if !strings.HasPrefix(opt, "-") || seen[opt] {
				t.Errorf("%s: bad or repeated option %q", name, o)
			}
			seen[opt] = true
		}
	}
}
