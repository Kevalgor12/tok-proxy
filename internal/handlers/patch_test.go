package handlers

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

var sectionRe = regexp.MustCompile(`^(@@ [^@]+ @@).*$`)

// hunksOnly keeps the hunk headers (without the section text) and body lines.
func hunksOnly(s string) []string {
	var out []string
	inHunk := false
	for _, l := range strings.Split(strings.ReplaceAll(s, "\r\n", "\n"), "\n") {
		switch {
		case strings.HasPrefix(l, "@@ "):
			out = append(out, sectionRe.ReplaceAllString(l, "$1"))
			inHunk = true
		case inHunk && l != "" && strings.ContainsRune(" +-\\", rune(l[0])) && !strings.HasPrefix(l, "+++ ") && !strings.HasPrefix(l, "--- "):
			out = append(out, l)
		default:
			inHunk = false
		}
	}
	return out
}

// Trimming a normal diff to one line of context must give exactly what git prints with -U1:
// the same kept lines, split at the same places, under the same hunk headers.
func TestCompactPatchMatchesGitU1(t *testing.T) {
	git, err := exec.LookPath("git")
	if err != nil {
		t.Skip("git not installed")
	}
	dir := t.TempDir()
	var oldLines []string
	for i := 1; i <= 80; i++ {
		oldLines = append(oldLines, fmt.Sprintf("line %d", i))
	}
	newLines := append([]string(nil), oldLines...)
	newLines[0] = "line 1 changed"                                                                      // change on the first line
	newLines[9] = "line 10 changed"                                                                     // two changes 2 lines apart
	newLines[12] = "line 13 changed"                                                                    //
	newLines[30] = "line 31 changed"                                                                    // two changes 3 lines apart
	newLines[34] = "line 35 changed"                                                                    //
	newLines = append(newLines[:50], append([]string{"inserted a", "inserted b"}, newLines[50:]...)...) // pure insertion
	newLines = append(newLines[:62], newLines[65:]...)                                                  // pure deletion
	newLines[len(newLines)-1] = "last line changed"                                                     // change on the last line
	write := func(name string, lines []string) {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(strings.Join(lines, "\n")+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("a.txt", oldLines)
	write("b.txt", newLines)
	diff := func(ctx string) string {
		c := exec.Command(git, "-c", "core.autocrlf=false", "diff", "--no-index", "--no-color", ctx, "a.txt", "b.txt")
		c.Dir = dir
		out, _ := c.Output() // exit 1 means "files differ"
		return string(out)
	}
	u3, u1 := diff("-U3"), diff("-U1")
	if !strings.Contains(u3, "@@") {
		t.Fatalf("git produced no diff:\n%s", u3)
	}
	got := hunksOnly(compactPatch(u3, 1000, patchContext))
	want := hunksOnly(u1)
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("trimmed -U3 differs from git -U1\n--- got ---\n%s\n--- want ---\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

const sampleGitDiff = `diff --git a/src/app.go b/src/app.go
index 1111111..2222222 100644
--- a/src/app.go
+++ b/src/app.go
@@ -10,7 +10,7 @@ func run() {
 	a := 1
 	b := 2
 	c := 3
-	return a + b
+	return a + b + c
 	d := 4
 	e := 5
 	f := 6
diff --git a/docs/new.md b/docs/new.md
new file mode 100644
index 0000000..3333333
--- /dev/null
+++ b/docs/new.md
@@ -0,0 +1,2 @@
+# New
+text
diff --git a/old.txt b/old.txt
deleted file mode 100644
index 4444444..0000000
--- a/old.txt
+++ /dev/null
@@ -1 +0,0 @@
-gone
diff --git a/a.go b/b.go
similarity index 90%
rename from a.go
rename to b.go
index 5555555..6666666 100644
--- a/a.go
+++ b/b.go
@@ -1,2 +1,2 @@
-package a
+package b
 func x() {}
diff --git a/logo.png b/logo.png
index 7777777..8888888 100644
Binary files a/logo.png and b/logo.png differ
diff --git a/package-lock.json b/package-lock.json
index 9999999..aaaaaaa 100644
--- a/package-lock.json
+++ b/package-lock.json
@@ -1,3 +1,3 @@
 {
-  "version": "1.0.0"
+  "version": "1.0.1"
 }
`

func TestCompactPatchFormat(t *testing.T) {
	got := compactPatch(sampleGitDiff, 100, patchContext)
	want := strings.Join([]string{
		"6 files changed, +5 -4",
		"src/app.go (+1 -1)",
		"@@ -12,3 +12,3 @@ func run() {",
		"\tc := 3",
		"-\treturn a + b",
		"+\treturn a + b + c",
		"\td := 4",
		"docs/new.md (+2, new)",
		"@@ -0,0 +1,2 @@",
		"+# New",
		"+text",
		"old.txt (-1, deleted)",
		"@@ -1 +0,0 @@",
		"-gone",
		"b.go (+1 -1, renamed from a.go)",
		"@@ -1,2 +1,2 @@",
		"-package a",
		"+package b",
		" func x() {}",
		"logo.png (binary)",
		"package-lock.json (+1 -1, lock file, changes hidden)",
	}, "\n")
	// Context lines keep their leading space; compare with that restored.
	want = strings.ReplaceAll(want, "\n\t", "\n \t")
	if got != want {
		t.Errorf("compactPatch =\n%s\n\nwant\n%s", got, want)
	}
	if len(got) >= len(sampleGitDiff) {
		t.Errorf("not smaller: %d -> %d bytes", len(sampleGitDiff), len(got))
	}
}

func TestCompactPatchBudget(t *testing.T) {
	var b strings.Builder
	for f := 0; f < 6; f++ {
		fmt.Fprintf(&b, "diff --git a/f%d.go b/f%d.go\nindex 1..2 100644\n--- a/f%d.go\n+++ b/f%d.go\n@@ -1,20 +1,20 @@\n", f, f, f, f)
		for i := 0; i < 20; i++ {
			fmt.Fprintf(&b, "-old %d\n+new %d\n", i, i)
		}
	}
	got := compactPatch(b.String(), 50, patchContext)
	lines := strings.Split(got, "\n")
	if len(lines) > 52 {
		t.Errorf("budget exceeded: %d lines", len(lines))
	}
	last := lines[len(lines)-1]
	if !strings.HasPrefix(last, "[+") || !strings.Contains(last, "f1.go") || !strings.Contains(last, "f5.go (+20 -20)") {
		t.Errorf("remainder line = %q", last)
	}
}

func TestCompactPatchShowAndPlainDiff(t *testing.T) {
	show := "commit 0123456789abcdef0123456789abcdef01234567\nAuthor: A <a@b.c>\nDate:   Mon Jan 1 00:00:00 2026 +0000\n\n    Fix the thing\n\n" +
		"diff --git a/x.go b/x.go\nindex 1..2 100644\n--- a/x.go\n+++ b/x.go\n@@ -1 +1 @@\n-a\n+b\n"
	got := compactPatch(show, 100, patchContext)
	want := "commit 0123456\nAuthor: A <a@b.c>\nDate:   Mon Jan 1 00:00:00 2026 +0000\nFix the thing\nx.go (+1 -1)\n@@ -1 +1 @@\n-a\n+b"
	if got != want {
		t.Errorf("git show =\n%s\nwant\n%s", got, want)
	}

	plain := "--- old.txt\t2026-01-01 00:00:00.000000000 +0000\n+++ new.txt\t2026-01-02 00:00:00.000000000 +0000\n@@ -1,2 +1,2 @@\n-a\n+b\n c\n"
	if got := compactPatch(plain, 100, patchContext); got != "new.txt (+1 -1)\n@@ -1,2 +1,2 @@\n-a\n+b\n c" {
		t.Errorf("diff -u =\n%s", got)
	}

	for _, notPatch := range []string{"", " a.go | 2 +-\n 1 file changed\n", "3c3\n< a\n---\n> b\n", "package main\n"} {
		if got := compactPatch(notPatch, 100, patchContext); got != "" {
			t.Errorf("compactPatch(%q) = %q, want empty", notPatch, got)
		}
	}
	if got := compactPatch("diff --cc f.go\nindex 1,2..3\n@@@ -1,1 -1,1 +1,1 @@@\n- a\n +b\n", 100, patchContext); got != "" {
		t.Errorf("merge diff should pass through, got %q", got)
	}
}

func TestGitSubcommand(t *testing.T) {
	cases := map[string]string{
		"status -s":                "status",
		"-C ../repo log --oneline": "log",
		"-c color.ui=never diff":   "diff",
		"--no-pager show HEAD":     "show",
		"--version":                "",
		"":                         "",
	}
	for in, want := range cases {
		if got, _ := gitSubcommand(strings.Fields(in)); got != want {
			t.Errorf("gitSubcommand(%q) = %q, want %q", in, got, want)
		}
	}
	if !gitLogShowsPatch([]string{"-p", "-3"}) || gitLogShowsPatch([]string{"--oneline"}) {
		t.Error("gitLogShowsPatch")
	}
	if !gitLogHasDetail([]string{"--stat"}) || !gitLogHasDetail([]string{"--pretty=format:%h %s"}) || gitLogHasDetail([]string{"-5"}) {
		t.Error("gitLogHasDetail")
	}
}

func TestCompactLogText(t *testing.T) {
	raw := "commit 0123456789abcdef0123456789abcdef01234567\nAuthor: A <a@b.c>\n\n    Subject line\n\n src/a.go | 2 +-\n 1 file changed, 1 insertion(+), 1 deletion(-)\n"
	want := "commit 0123456\nAuthor: A <a@b.c>\nSubject line\n src/a.go | 2 +-\n 1 file changed, 1 insertion(+), 1 deletion(-)"
	if got := compactLogText(raw); got != want {
		t.Errorf("compactLogText =\n%s\nwant\n%s", got, want)
	}
}
