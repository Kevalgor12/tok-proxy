package util

import (
	"fmt"
	"os"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"
)

// Every helper here that drops lines leaves a marker line in the text ("[+N more ...]" or
// "[... N lines omitted ...]"). WasTruncated recognizes those markers, so the caller can tell
// a reformatted output apart from one that lost content, and save the full text when needed.

var omitMarkerRe = regexp.MustCompile(`(?m)^\s*\[(\+\d+ more|\.\.\. \d+ lines? omitted)|\[\+\d+ chars\]`)

// WasTruncated reports whether s carries a marker left by a line-dropping helper.
func WasTruncated(s string) bool { return omitMarkerRe.MatchString(s) }

func omitted(n int) string {
	if n == 1 {
		return "[... 1 line omitted ...]"
	}
	return fmt.Sprintf("[... %d lines omitted ...]", n)
}

// HeadTail keeps the first head lines and the last (maxLines - head) lines of text, replacing
// the middle with an omission marker. Text that already fits is returned unchanged.
func HeadTail(text string, maxLines, head int) string {
	lines := strings.Split(strings.TrimRight(text, "\n"), "\n")
	if maxLines <= 0 || len(lines) <= maxLines {
		return text
	}
	head = min(max(head, 0), maxLines)
	tailN := maxLines - head
	out := append([]string{}, lines[:head]...)
	out = append(out, omitted(len(lines)-head-tailN))
	out = append(out, lines[len(lines)-tailN:]...)
	return strings.Join(out, "\n")
}

// errorLineRe matches a line that looks like an error, also in a name such as TypeError.
var errorLineRe = regexp.MustCompile(`(?i)(errors?\b|\berr!|\bfail(ed|ure|ures|ing)?\b|exceptions?\b|\bfatal\b|\bpanic\b|traceback|\bassert|\bexpected\b|\breceived\b` +
	`|undefined reference|segmentation fault|✗|×|✘|✕|●)`)

// errorStarts holds, by their first byte, the starts of what errorLineRe looks for.
var errorStarts = starts("err", "fail", "exception", "fatal", "panic", "traceback", "assert", "expected", "received",
	"undefined reference", "segmentation fault", "✗", "×", "✘", "✕", "●")

func starts(words ...string) (byFirst [256][]string) {
	for _, w := range words {
		for _, c := range []byte{w[0], strings.ToUpper(w[:1])[0]} {
			if !slices.Contains(byFirst[c], w) {
				byFirst[c] = append(byFirst[c], w)
			}
		}
	}
	return byFirst
}

// looksLikeError reports whether errorLineRe matches a line. Most lines have none of its words,
// and looking for these first is many times faster in an output of some megabytes.
func looksLikeError(line string) bool {
	for i := 0; i < len(line); i++ {
		for _, w := range errorStarts[line[i]] {
			if len(line)-i >= len(w) && strings.EqualFold(line[i:i+len(w)], w) {
				return errorLineRe.MatchString(line)
			}
		}
	}
	return false
}

// FocusLines shortens long output to about maxLines lines while keeping what matters when
// something went wrong: the first few lines, every line that looks like an error (plus the
// line after it), and the end of the output, where tools print their summary.
func FocusLines(text string, maxLines int) string { return FocusOn(looksLikeError, text, maxLines) }

// FocusOn is FocusLines for text in which other lines matter than those of an error.
func FocusOn(matters func(line string) bool, text string, maxLines int) string {
	lines := strings.Split(strings.TrimRight(text, "\n"), "\n")
	if maxLines <= 0 || len(lines) <= maxLines {
		return text
	}
	head := min(5, maxLines/5)
	tailN := maxLines / 2
	keep := make([]bool, len(lines))
	for i := 0; i < head; i++ {
		keep[i] = true
	}
	for i := len(lines) - tailN; i < len(lines); i++ {
		keep[i] = true
	}
	budget := maxLines - head - tailN
	for i := head; i < len(lines)-tailN && budget > 0; i++ {
		if !matters(lines[i]) {
			continue
		}
		for j := i; j <= i+1 && j < len(lines) && budget > 0; j++ {
			if !keep[j] {
				keep[j] = true
				budget--
			}
		}
	}
	out := make([]string, 0, maxLines+8)
	gap := 0
	for i, l := range lines {
		if !keep[i] {
			gap++
			continue
		}
		if gap > 0 {
			out = append(out, omitted(gap))
			gap = 0
		}
		out = append(out, l)
	}
	return strings.Join(out, "\n")
}

// ClipLine shortens one line to at most n runes, marking the cut. Minified files and long
// generated lines are the usual reason a single grep or diff line runs to kilobytes.
func ClipLine(s string, n int) string { return ClipAround(s, 0, n) }

// ClipAround is ClipLine for a line in which the byte at an index matters, so that the part around
// it stays.
func ClipAround(s string, at, n int) string {
	if n <= 0 || len(s) <= n {
		return s
	}
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	start := 0
	if seen := utf8.RuneCountInString(s[:at]); seen > n*2/3 {
		start = min(seen-n/3, len(r)-n)
	}
	text := string(r[start : start+n])
	if start > 0 {
		text = fmt.Sprintf("[+%d chars]... ", start) + text
	}
	if left := len(r) - start - n; left > 0 {
		text += fmt.Sprintf(" ...[+%d chars]", left)
	}
	return text
}

// ClipMiddle shortens a long line to its first head and its last tail runes, and marks the cut.
func ClipMiddle(s string, head, tail int) string {
	if len(s) <= head+tail {
		return s
	}
	r := []rune(s)
	left := len(r) - head - tail
	if left <= 0 {
		return s
	}
	return fmt.Sprintf("%s ...[+%d chars]... %s", string(r[:head]), left, string(r[len(r)-tail:]))
}

// RotateIfLarge renames path to path+".1" (replacing an older rotation) once it grows past
// maxBytes, so append-only logs stay bounded.
func RotateIfLarge(path string, maxBytes int64) {
	info, err := os.Stat(path)
	if err != nil || info.Size() <= maxBytes {
		return
	}
	_ = os.Remove(path + ".1")
	_ = os.Rename(path, path+".1")
}
