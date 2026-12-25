package handlers

import (
	"fmt"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/Kevalgor12/tok-proxy/internal/util"
)

// ---- unified diff compaction ----------------------------------------------------

const (
	patchContext  = 1   // context lines kept around each change, unless the caller asks for more
	patchClipLine = 200 // characters kept of a long diff line
)

type patchHunk struct {
	oldStart, newStart int
	oldLeft, newLeft   int      // lines still to come on each side while parsing
	section            string   // the text after the closing @@, usually the enclosing function
	lines              []string // body lines, each starting with ' ', '+', '-', or '\'
}

type patchFile struct {
	name             string
	tags             []string
	added, removed   int
	hunks            []patchHunk
	hidden           bool // lock or generated file: counts only
	sameText         bool // only the line endings changed
	binary           bool
	renamedFrom      string
	copied           bool // from renamedFrom, which is still there
	sawDiffHeader    bool
	unnamed          bool // the first line of the file doesn't say its name for certain
	sawPlusMinusPair bool
}

// patchItem is a commit header line (git show / log -p) or a file's changes, in order.
type patchItem struct {
	text string
	file *patchFile
}

var (
	diffCmdRe     = regexp.MustCompile(`^diff (?:-\S+\s+)*\S+\s+(\S+)$`)
	hunkHeaderRe  = regexp.MustCompile(`^@@ -(\d+)(?:,(\d+))? \+(\d+)(?:,(\d+))? @@ ?(.*)$`)
	binaryRe      = regexp.MustCompile(`^Binary files (.+) and (.+) differ$`)
	contextDiffRe = regexp.MustCompile(`(?m)^\*{15}`)
	mergeDiffRe   = regexp.MustCompile(`(?m)^diff --(?:cc|combined) `)
	patchCommitRe = regexp.MustCompile(`^commit ([0-9a-f]{7,40})(.*)$`)
	lockFileRe    = regexp.MustCompile(`(?i)(^|/)(package-lock\.json|npm-shrinkwrap\.json|yarn\.lock|pnpm-lock\.yaml|bun\.lockb?|go\.sum|Cargo\.lock|Gemfile\.lock|poetry\.lock|composer\.lock|Pipfile\.lock|uv\.lock)$`)
	generatedRe   = regexp.MustCompile(`(?i)\.(min\.js|min\.css|map)$`)
)

// compactPatch shortens unified diff output (git diff, git show, git log -p, diff -u) while
// keeping every changed line. Each change keeps a few lines of context, with hunk headers
// recomputed so line numbers stay right; the diff/index/---/+++ lines become one header per
// file; lock and generated files show counts only; long lines are clipped. Output stops at
// maxLines, listing the files that did not fit. It returns "" when raw holds no patch.
func compactPatch(raw string, maxLines, context int) string {
	clean := util.StripCodes(raw) // a changed line may hold a carriage return
	if strings.Count(clean, "\r\n") == strings.Count(clean, "\n") {
		clean = strings.ReplaceAll(clean, "\r\n", "\n") // the line endings are those of the tool
	}
	if mergeDiffRe.MatchString(clean) || contextDiffRe.MatchString(clean) {
		return "" // merge and context diffs have other prefixes; show them as they are
	}
	items, files := parsePatch(clean)
	if len(files) == 0 {
		return ""
	}
	if maxLines <= 0 {
		maxLines = 100
	}

	var out []string
	hasCommits := false
	for _, it := range items {
		if it.file == nil {
			hasCommits = true
			break
		}
	}
	if len(files) > 1 && !hasCommits {
		added, removed := 0, 0
		for _, f := range files {
			added, removed = added+f.added, removed+f.removed
		}
		out = append(out, fmt.Sprintf("%d files changed, +%d -%d", len(files), added, removed))
	}

	for idx, it := range items {
		if it.file == nil {
			if len(out) >= maxLines {
				if rest := patchRemainder(items[idx:], context); rest != "" {
					out = append(out, rest)
				}
				return strings.Join(out, "\n")
			}
			out = append(out, it.text)
			continue
		}
		f := it.file
		block := renderPatchFile(f, context)
		if len(out)+len(block) > maxLines {
			room := maxLines - len(out)
			if room >= 3 {
				// Show what fits of this file, then account for the rest.
				out = append(out, block[:room]...)
				shownBody := room - 1
				rest := patchRemainder(items[idx+1:], context)
				note := fmt.Sprintf("[+%d more lines in %s]", len(block)-1-shownBody, f.name)
				if rest != "" {
					note = fmt.Sprintf("[+%d more lines in %s; %s]", len(block)-1-shownBody, f.name, strings.Trim(rest, "[]"))
				}
				out = append(out, note)
			} else if rest := patchRemainder(items[idx:], context); rest != "" {
				out = append(out, rest)
			}
			return strings.Join(out, "\n")
		}
		out = append(out, block...)
	}
	return strings.Join(out, "\n")
}

// parsePatch splits diff output into commit header lines and per-file changes.
func parsePatch(clean string) ([]patchItem, []*patchFile) {
	var items []patchItem
	var files []*patchFile
	var cur *patchFile
	var hunk *patchHunk
	inBinaryPatch := false

	startFile := func(name string) {
		cur = &patchFile{name: name}
		hunk = nil
		inBinaryPatch = false
		files = append(files, cur)
		items = append(items, patchItem{file: cur})
	}
	for _, line := range strings.Split(clean, "\n") {
		if hunk != nil && (hunk.oldLeft > 0 || hunk.newLeft > 0 || strings.HasPrefix(line, "\\")) {
			if line == "" || line == "\r" {
				line = " " + line // git can leave out the space of an empty line
			}
			switch line[0] {
			case '+':
				cur.added++
				hunk.newLeft--
			case '-':
				cur.removed++
				hunk.oldLeft--
			case ' ':
				hunk.oldLeft--
				hunk.newLeft--
			}
			hunk.lines = append(hunk.lines, line)
			continue
		}
		hunk = nil
		line = strings.TrimRight(line, "\r")

		if paths, ok := strings.CutPrefix(line, "diff --git "); ok {
			name, sure := gitPathName(paths)
			startFile(name)
			cur.sawDiffHeader, cur.unnamed = true, !sure
			continue
		}
		if m := hunkHeaderRe.FindStringSubmatch(line); m != nil && cur != nil {
			// Track the next line number on each side. An empty range ("-0,0") names the
			// line before it, so its next line is one further on.
			oldStart, _ := strconv.Atoi(m[1])
			newStart, _ := strconv.Atoi(m[3])
			if m[2] == "0" {
				oldStart++
			}
			if m[4] == "0" {
				newStart++
			}
			cur.hunks = append(cur.hunks, patchHunk{oldStart: oldStart, newStart: newStart, section: m[5],
				oldLeft: hunkSize(m[2]), newLeft: hunkSize(m[4])})
			hunk = &cur.hunks[len(cur.hunks)-1]
			continue
		}
		// A plain `diff -u` has no "diff --git" line: the ---/+++ pair starts the file.
		if strings.HasPrefix(line, "--- ") && (cur == nil || cur.sawPlusMinusPair || !cur.sawDiffHeader) {
			if cur == nil || cur.sawPlusMinusPair || len(cur.hunks) > 0 {
				startFile("")
			}
			if cur.name == "" {
				cur.name = patchPathName(strings.TrimPrefix(line, "--- "))
			}
			continue
		}
		if name := patchPathName(strings.TrimPrefix(line, "--- ")); strings.HasPrefix(line, "--- ") && cur.unnamed && name != "/dev/null" {
			cur.name = name
		}
		if strings.HasPrefix(line, "+++ ") && cur != nil && !cur.sawPlusMinusPair {
			cur.sawPlusMinusPair = true
			if name := patchPathName(strings.TrimPrefix(line, "+++ ")); (!cur.sawDiffHeader || cur.unnamed) && name != "/dev/null" {
				cur.name = name
			}
			continue
		}
		if strings.HasPrefix(line, "--- ") && cur != nil && cur.sawDiffHeader {
			continue
		}
		if m := diffCmdRe.FindStringSubmatch(line); m != nil && strings.HasPrefix(line, "diff -") {
			startFile(patchPathName(m[1]))
			continue
		}

		// Without git, a binary file has only this line.
		if m := binaryRe.FindStringSubmatch(line); m != nil && (cur == nil || !cur.sawDiffHeader || cur.binary || len(cur.hunks) > 0) {
			startFile(patchPathName(m[2]))
			cur.tags = append(cur.tags, "binary files differ")
			continue
		}

		if cur != nil {
			switch {
			case strings.HasPrefix(line, "new file mode"):
				cur.tags = append(cur.tags, "new")
				continue
			case strings.HasPrefix(line, "deleted file mode"):
				cur.tags = append(cur.tags, "deleted")
				continue
			case strings.HasPrefix(line, "old mode"), strings.HasPrefix(line, "new mode"):
				if !slices.Contains(cur.tags, "mode change") {
					cur.tags = append(cur.tags, "mode change")
				}
				continue
			case strings.HasPrefix(line, "rename from "):
				cur.renamedFrom = strings.Trim(strings.TrimPrefix(line, "rename from "), `"`)
				continue
			case strings.HasPrefix(line, "copy from "):
				cur.renamedFrom, cur.copied = strings.Trim(strings.TrimPrefix(line, "copy from "), `"`), true
				continue
			case strings.HasPrefix(line, "rename to "), strings.HasPrefix(line, "copy to "):
				_, name, _ := strings.Cut(line, " to ")
				cur.name, cur.unnamed = strings.Trim(name, `"`), false
				continue
			case strings.HasPrefix(line, "index "), strings.HasPrefix(line, "similarity index"),
				strings.HasPrefix(line, "dissimilarity index"):
				continue
			case strings.HasPrefix(line, "Binary files "), line == "GIT binary patch":
				cur.binary = true
				inBinaryPatch = line == "GIT binary patch"
				continue
			case inBinaryPatch:
				continue
			}
		}

		// Anything else is commit metadata (git show / log -p) or a stray line.
		if strings.TrimSpace(line) == "" {
			continue
		}
		cur = nil
		if m := patchCommitRe.FindStringSubmatch(line); m != nil {
			line = "commit " + shortHash7(m[1]) + m[2]
		} else if strings.HasPrefix(line, "    ") {
			line = strings.TrimSpace(line)
		}
		items = append(items, patchItem{text: line})
	}
	for _, f := range files {
		if lockFileRe.MatchString(f.name) || generatedRe.MatchString(f.name) {
			f.hidden = true
		}
		f.settleLineEndings()
	}
	return items, files
}

// settleLineEndings takes the carriage return off the end of each line. Where only some of the
// changed lines have one, it is part of the change, and it becomes ^M, as git shows it.
func (f *patchFile) settleLineEndings() {
	with, without := 0, 0
	same := true
	for _, h := range f.hunks {
		var removed, added []string // of the changes since the last line of context
		compare := func() {
			same = same && slices.Equal(removed, added)
			removed, added = nil, nil
		}
		for _, l := range h.lines {
			text, cr := strings.CutSuffix(l[1:], "\r")
			switch l[0] {
			case '-':
				removed = append(removed, text)
			case '+':
				added = append(added, text)
			case '\\':
				continue
			default:
				compare()
				continue
			}
			if cr {
				with++
			} else {
				without++
			}
		}
		compare()
	}
	mixed := with > 0 && without > 0
	f.sameText = mixed && same
	for _, h := range f.hunks {
		for i, l := range h.lines {
			text, cr := strings.CutSuffix(l, "\r")
			if cr && mixed && l[0] != ' ' {
				text += "^M"
			}
			h.lines[i] = text
		}
	}
}

// gitPathName returns the path from a "diff --git" line, which has it twice, with prefixes such as
// a/ and b/ or without any. It isn't sure when the two differ, as after a rename, which other lines
// describe.
func gitPathName(paths string) (name string, sure bool) {
	half := len(paths) / 2
	if len(paths)%2 == 0 || paths[half] != ' ' {
		return paths, false
	}
	first, second := strings.Trim(paths[:half], `"`), strings.Trim(paths[half+1:], `"`)
	switch {
	case first == second:
		return second, true
	case len(first) > 2 && first[1] == '/' && first[1:] == second[1:]:
		return second[2:], true
	}
	return paths, false
}

// hunkSize reads a line count of a hunk header, which leaves out a count of one.
func hunkSize(count string) int {
	if count == "" {
		return 1
	}
	n, _ := strconv.Atoi(count)
	return n
}

// patchPathName cleans a ---/+++ or diff-command path: drops a/ b/ prefixes and timestamps.
func patchPathName(p string) string {
	if i := strings.IndexByte(p, '\t'); i >= 0 {
		p = p[:i]
	}
	p = strings.Trim(p, `"`)
	if strings.HasPrefix(p, "a/") || strings.HasPrefix(p, "b/") {
		p = p[2:]
	}
	return p
}

// contextLines returns how many lines of context the arguments of git or diff ask for.
func contextLines(args []string) int {
	for i, a := range args {
		if a == "-W" || a == "--function-context" {
			return 1 << 20
		}
		n, ok := strings.CutPrefix(a, "--unified=")
		if !ok {
			n, ok = strings.CutPrefix(a, "-U")
		}
		if ok && n == "" && i+1 < len(args) {
			n = args[i+1]
		}
		if count, err := strconv.Atoi(n); ok && err == nil {
			return count
		}
	}
	return patchContext
}

// renderPatchFile renders one file: a header line, then its hunks trimmed to context.
func renderPatchFile(f *patchFile, context int) []string {
	var tags []string
	if f.copied {
		tags = append(tags, "copied from "+f.renamedFrom)
	} else if f.renamedFrom != "" && f.renamedFrom != f.name {
		tags = append(tags, "renamed from "+f.renamedFrom)
	}
	tags = append(tags, f.tags...)
	if f.binary {
		tags = append(tags, "binary")
	}
	counts := ""
	switch {
	case f.added > 0 && f.removed > 0:
		counts = fmt.Sprintf("+%d -%d", f.added, f.removed)
	case f.added > 0:
		counts = fmt.Sprintf("+%d", f.added)
	case f.removed > 0:
		counts = fmt.Sprintf("-%d", f.removed)
	}
	if counts != "" {
		tags = append([]string{counts}, tags...)
	}
	if f.hidden && len(f.hunks) > 0 {
		kind := "lock file"
		if generatedRe.MatchString(f.name) {
			kind = "generated"
		}
		tags = append(tags, kind+", changes hidden")
	} else if f.sameText {
		tags = append(tags, "only the line endings changed")
	}
	header := f.name
	if len(tags) > 0 {
		header += " (" + strings.Join(tags, ", ") + ")"
	}
	out := []string{header}
	if f.hidden || f.sameText {
		return out
	}
	for _, h := range f.hunks {
		out = append(out, trimHunk(h, context)...)
	}
	return out
}

// trimHunk keeps the changed lines of a hunk plus context lines around each run of
// changes, splitting it where context was dropped and giving each piece a correct header.
func trimHunk(h patchHunk, context int) []string {
	n := len(h.lines)
	keep := make([]bool, n)
	for i, l := range h.lines {
		if l[0] != '+' && l[0] != '-' {
			continue
		}
		for j := max(0, i-context); j <= min(n-1, i+context); j++ {
			keep[j] = true
		}
	}
	// "\ No newline at end of file" belongs to the line before it.
	for i, l := range h.lines {
		if l[0] == '\\' {
			keep[i] = i > 0 && keep[i-1]
		}
	}

	var out []string
	differs := firstDifferences(h.lines)
	oldNo, newNo := h.oldStart, h.newStart
	for i := 0; i < n; {
		if !keep[i] {
			oldNo, newNo = advanceLine(h.lines[i], oldNo, newNo)
			i++
			continue
		}
		j := i
		blockOld, blockNew := oldNo, newNo
		oldCount, newCount := 0, 0
		var body []string
		for ; j < n && keep[j]; j++ {
			l := h.lines[j]
			switch l[0] {
			case ' ':
				oldCount++
				newCount++
			case '-':
				oldCount++
			case '+':
				newCount++
			}
			oldNo, newNo = advanceLine(l, oldNo, newNo)
			body = append(body, l[:1]+util.ClipAround(l[1:], differs[j], patchClipLine))
		}
		out = append(out, hunkHeader(blockOld, oldCount, blockNew, newCount, h.section))
		out = append(out, body...)
		i = j
	}
	return out
}

// firstDifferences returns where each removed line starts to differ from the added line that takes
// its place, and the other way around. It is 0 for the other lines.
func firstDifferences(lines []string) []int {
	at := make([]int, len(lines))
	var removed []int // those that no added line has taken the place of
	last := byte(' ')
	for i, l := range lines {
		switch l[0] {
		case '-':
			if last != '-' {
				removed = nil
			}
			removed = append(removed, i)
		case '+':
			if len(removed) > 0 {
				old := removed[0]
				removed = removed[1:]
				a, b := lines[old][1:], l[1:]
				n := 0
				for n < min(len(a), len(b)) && a[n] == b[n] {
					n++
				}
				at[old], at[i] = n, n
			}
		case '\\':
			continue // "No newline at end of file"
		default:
			removed = nil
		}
		last = l[0]
	}
	return at
}

func advanceLine(l string, oldNo, newNo int) (int, int) {
	switch l[0] {
	case ' ':
		return oldNo + 1, newNo + 1
	case '-':
		return oldNo + 1, newNo
	case '+':
		return oldNo, newNo + 1
	}
	return oldNo, newNo
}

// hunkHeader formats "@@ -a,b +c,d @@ section" the way git does: a count of 1 is omitted,
// and an empty range points at the line before it.
func hunkHeader(oldStart, oldCount, newStart, newCount int, section string) string {
	rng := func(start, count int) string {
		switch count {
		case 0:
			return fmt.Sprintf("%d,0", start-1)
		case 1:
			return strconv.Itoa(start)
		default:
			return fmt.Sprintf("%d,%d", start, count)
		}
	}
	h := fmt.Sprintf("@@ -%s +%s @@", rng(oldStart, oldCount), rng(newStart, newCount))
	if section != "" {
		h += " " + section
	}
	return h
}

// patchRemainder summarizes what of items was not shown: line count and files.
func patchRemainder(items []patchItem, context int) string {
	lines, nfiles := 0, 0
	var parts []string
	for _, it := range items {
		if it.file == nil {
			lines++
			continue
		}
		f := it.file
		nfiles++
		lines += len(renderPatchFile(f, context))
		if len(parts) < 8 {
			parts = append(parts, fmt.Sprintf("%s (+%d -%d)", path.Base(f.name), f.added, f.removed))
		}
	}
	switch {
	case lines == 0:
		return ""
	case nfiles == 0:
		return fmt.Sprintf("[+%d more lines]", lines)
	}
	if nfiles > len(parts) {
		parts = append(parts, fmt.Sprintf("+%d more", nfiles-len(parts)))
	}
	return fmt.Sprintf("[+%d more lines in %d %s: %s]", lines, nfiles, plural(nfiles, "file", "files"), strings.Join(parts, ", "))
}
