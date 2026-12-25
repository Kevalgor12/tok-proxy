package util

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func numbered(n int) string {
	lines := make([]string, n)
	for i := range lines {
		lines[i] = fmt.Sprintf("line %d", i+1)
	}
	return strings.Join(lines, "\n")
}

func TestHeadTail(t *testing.T) {
	if got := HeadTail("a\nb", 5, 2); got != "a\nb" {
		t.Errorf("short text changed: %q", got)
	}
	got := HeadTail(numbered(100), 10, 3)
	lines := strings.Split(got, "\n")
	if len(lines) != 11 || lines[0] != "line 1" || lines[2] != "line 3" || lines[10] != "line 100" {
		t.Fatalf("HeadTail = %q", got)
	}
	if lines[3] != "[... 90 lines omitted ...]" || !WasTruncated(got) {
		t.Errorf("missing omission marker: %q", lines[3])
	}
}

func TestFocusLinesKeepsErrorsAndEnd(t *testing.T) {
	lines := strings.Split(numbered(300), "\n")
	lines[150] = "Error: connection refused"
	lines[151] = "    at db.connect (db.js:12)"
	got := FocusLines(strings.Join(lines, "\n"), 40)
	for _, want := range []string{"line 1", "Error: connection refused", "at db.connect", "line 300"} {
		if !strings.Contains(got, want) {
			t.Errorf("FocusLines dropped %q", want)
		}
	}
	if strings.Contains(got, "line 100\n") || !WasTruncated(got) {
		t.Error("FocusLines should drop the uninteresting middle and mark it")
	}
	if n := len(strings.Split(got, "\n")); n > 50 {
		t.Errorf("FocusLines kept %d lines, want about 40", n)
	}
	if got := FocusLines("ok\ndone", 40); got != "ok\ndone" {
		t.Errorf("short text changed: %q", got)
	}
}

func TestWasTruncated(t *testing.T) {
	for _, s := range []string{"x\n[+12 more lines]", "[+3 more matches]", "a\n[... 4 lines omitted ...]\nb"} {
		if !WasTruncated(s) {
			t.Errorf("WasTruncated(%q) = false", s)
		}
	}
	for _, s := range []string{"all good", "added [+3 more] inline", "2 files changed"} {
		if WasTruncated(s) {
			t.Errorf("WasTruncated(%q) = true", s)
		}
	}
}

func TestClipLine(t *testing.T) {
	if got := ClipLine("short", 10); got != "short" {
		t.Errorf("ClipLine short = %q", got)
	}
	got := ClipLine(strings.Repeat("x", 50), 10)
	if !strings.HasPrefix(got, "xxxxxxxxxx ") || !strings.Contains(got, "+40 chars") {
		t.Errorf("ClipLine long = %q", got)
	}
}

func TestRotateIfLarge(t *testing.T) {
	p := filepath.Join(t.TempDir(), "hook.log")
	if err := os.WriteFile(p, []byte(strings.Repeat("x", 100)), 0o644); err != nil {
		t.Fatal(err)
	}
	RotateIfLarge(p, 1000)
	if !FileExists(p) {
		t.Fatal("small log should stay in place")
	}
	RotateIfLarge(p, 50)
	if FileExists(p) || !FileExists(p+".1") {
		t.Error("large log should move to .1")
	}
}

// Tools name an error in many ways.
func TestFocusLinesKnowsErrors(t *testing.T) {
	for _, line := range []string{
		"TypeError: x is not a function", "KeyError: 'id'", "Caused by: java.lang.NullPointerException", "fatal: bad object HEAD",
		"found 3 errors", "2 unhandled exceptions", "a.c:(.text+0x5): undefined reference to `main'", "Segmentation fault",
	} {
		lines := strings.Split(numbered(300), "\n")
		lines[150] = line
		if got := FocusLines(strings.Join(lines, "\n"), 40); !strings.Contains(got, line) {
			t.Errorf("FocusLines dropped %q", line)
		}
	}
}
