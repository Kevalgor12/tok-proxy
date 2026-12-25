package handlers

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/Kevalgor12/tok-proxy/internal/config"
	"github.com/Kevalgor12/tok-proxy/internal/registry"
	"github.com/Kevalgor12/tok-proxy/internal/run"
	"github.com/Kevalgor12/tok-proxy/internal/util"
)

// ---- grep / rg -------------------------------------------------------------

const (
	grepPerFile  = 10  // matches shown per file when several files match
	grepClipLine = 160 // characters kept of a matched line
)

// HandleGrep runs grep or rg (whichever was asked for) and groups the matches by file:
// each path once, then its matched lines with indentation trimmed and long lines clipped.
// Output modes that are not file:line:content (counts, file lists, context lines, quiet
// mode) pass through as they are, capped. Errors are always shown, never "0 matches".
//
// Behind a `| head -N` or `| tail -N` (run.HeadLines or run.TailLines set), tok keeps the
// same lines the pipe would, prints exactly one line per match so the pipe cuts nothing
// tok printed, and sends the command's stderr to its own stderr, past the pipe.
func HandleGrep(tool string, args []string, ultra bool, cfg config.Config) Result {
	passthrough := grepPassthrough(tool, args)
	useArgs := args
	if !passthrough {
		useArgs = append(grepLineFlags(tool, args), args...)
	}
	r := execute(tool, useArgs)
	raw, out := combined(r), r.Stdout
	window := run.HeadLines > 0 || run.TailLines > 0
	errOut := ""
	if window {
		raw, errOut = r.Stdout, r.Stderr
	}

	var filtered string
	switch {
	case strings.TrimSpace(raw) == "" && r.ExitCode == 1:
		filtered = "0 matches"
		if ultra {
			filtered = "0"
		}
	case passthrough && window:
		filtered = strings.TrimRight(util.StripColors(out), "\n")
	case passthrough:
		filtered = util.HeadTail(strings.TrimRight(util.StripColors(out), "\n"), cfg.Filters.MaxOutputLines, cfg.Filters.MaxOutputLines/3)
	case window && !ultra:
		filtered = grepLines(out, grepPattern(tool, args))
	default:
		filtered = groupGrepMatches(out, ultra, cfg.Filters.Grep.MaxMatches, grepPattern(tool, args))
		if filtered == "" {
			// Nothing parsed as a match, so it is a format tok doesn't know. Show it.
			filtered = util.FocusLines(strings.TrimRight(util.StripColors(out), "\n"), cfg.Filters.MaxOutputLines)
		}
	}
	if notes := tidy(r.Stderr); notes != "" && !window {
		filtered = strings.TrimLeft(filtered+"\n"+util.FocusLines(notes, lines(successLines, ultra)), "\n")
	}
	return Result{Filtered: filtered, Exit: r.ExitCode, Raw: raw, CmdType: tool, ExecMs: r.ExecMs, Stderr: errOut}
}

// grepLines prints path:line:content matches one per line, in their order, for output that a
// pipe after tok cuts by lines. A file's path is written on its first line only, and every
// line stays a line, so whatever lines the pipe keeps, each match still shows its file:
// the first line tok prints always carries a path.
func grepLines(raw string, pattern *regexp.Regexp) string {
	var out []string
	current := ""
	for _, line := range strings.Split(strings.TrimRight(util.StripColors(raw), "\n"), "\n") {
		line = strings.TrimRight(line, "\r")
		m := grepLineRe.FindStringSubmatch(line)
		if m == nil {
			out = append(out, line) // "Binary file x matches" and the like, kept in place
			current = ""
			continue
		}
		content := clipMatch(strings.TrimSpace(m[3]), pattern)
		if m[1] == current {
			out = append(out, fmt.Sprintf("  %s: %s", m[2], content))
			continue
		}
		current = m[1]
		out = append(out, fmt.Sprintf("%s:%s: %s", m[1], m[2], content))
	}
	return strings.Join(out, "\n")
}

// clipMatch shortens a long line to the part around its match.
func clipMatch(line string, pattern *regexp.Regexp) string {
	at := 0
	if pattern != nil && len(line) > grepClipLine {
		if loc := pattern.FindStringIndex(line); loc != nil {
			at = loc[0]
		}
	}
	return util.ClipAround(line, at, grepClipLine)
}

// grepPattern returns what grep or rg looks for, or nil for a pattern that Go can't read. It only
// says which part of a long line to show.
func grepPattern(tool string, args []string) *regexp.Regexp {
	valueFlags := grepValueFlags(tool) + "ABC"
	pattern, given, flags := "", false, ""
	extended, fixed := tool == "rg", false
	is := func(text string) { // the first one counts
		if !given {
			pattern, given = text, true
		}
	}
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "--":
			if i+1 < len(args) {
				is(args[i+1])
			}
			i = len(args)
		case strings.HasPrefix(a, "--regexp="):
			is(a[len("--regexp="):])
		case strings.HasPrefix(a, "--"):
			extended = extended || a == "--extended-regexp" || a == "--perl-regexp"
			fixed = fixed || a == "--fixed-strings"
			if a == "--ignore-case" {
				flags = "(?i)"
			}
			if registry.TakesValue(tool, a) && i+1 < len(args) {
				i++
				if a == "--regexp" {
					is(args[i])
				}
			}
		case len(a) > 1 && a[0] == '-':
			for j, ch := range a[1:] {
				if !strings.ContainsRune(valueFlags, ch) || ch == 'E' {
					extended = extended || ch == 'E' || ch == 'P'
					fixed = fixed || ch == 'F'
					if ch == 'i' {
						flags = "(?i)"
					}
					continue
				}
				value := a[j+2:]
				if value == "" && i+1 < len(args) {
					i++
					value = args[i]
				}
				if ch == 'e' {
					is(value)
				}
				break
			}
		default:
			is(a)
		}
	}
	if fixed {
		pattern = regexp.QuoteMeta(pattern)
	} else if !extended {
		pattern = basicRe.ReplaceAllStringFunc(pattern, func(s string) string {
			if s[0] == '\\' {
				return s[1:]
			}
			return "\\" + s
		})
	}
	re, err := regexp.Compile(flags + pattern)
	if err != nil || !given {
		return nil
	}
	return re
}

// basicRe matches the signs that mean the opposite with a backslash in grep's basic patterns.
var basicRe = regexp.MustCompile(`\\?[|(){}+?]`)

// grepValueFlags are the short options that take a value (the rest of the cluster or the next
// argument), so the letters after them are not options. They differ: rg's -r is --replace.
func grepValueFlags(tool string) string {
	if tool == "rg" {
		return "efmgtTdrEjM"
	}
	return "efmdD"
}

// grepPassthrough reports whether the arguments ask for output that isn't one match per
// line: counts (-c), file lists (-l, -L, --files), quiet mode (-q), context (-A/-B/-C, -NUM),
// no file names (-h, -I), no line numbers (-N), null separators (-Z, and -z for grep), or JSON.
func grepPassthrough(tool string, args []string) bool {
	valueFlags := grepValueFlags(tool)
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			break
		}
		if strings.HasPrefix(a, "--") {
			switch strings.SplitN(a[2:], "=", 2)[0] {
			case "count", "count-matches", "files-with-matches", "files-without-match", "files",
				"quiet", "silent", "context", "after-context", "before-context", "json",
				"null", "null-data", "no-filename", "no-line-number", "type-list", "help", "version":
				return true
			}
			continue
		}
		if len(a) < 2 || a[0] != '-' {
			continue
		}
		for j, ch := range a[1:] {
			if strings.ContainsRune("clLqZABChIN0123456789", ch) || ch == 'z' && tool == "grep" {
				return true
			}
			if strings.ContainsRune(valueFlags, ch) {
				if j == len(a)-2 {
					i++
				}
				break
			}
		}
	}
	return false
}

// grepLineFlags returns the flags that make every match print as path:line:content.
func grepLineFlags(tool string, args []string) []string {
	valueFlags := grepValueFlags(tool)
	has := func(short rune, long string) bool {
		for _, a := range args {
			if a == "--" {
				return false
			}
			if a == long {
				return true
			}
			if len(a) > 1 && a[0] == '-' && a[1] != '-' {
				for _, ch := range a[1:] {
					if ch == short {
						return true
					}
					if strings.ContainsRune(valueFlags, ch) {
						break
					}
				}
			}
		}
		return false
	}
	var flags []string
	if !has('n', "--line-number") {
		flags = append(flags, "-n")
	}
	if !has('H', "--with-filename") {
		flags = append(flags, "-H")
	}
	if tool == "rg" {
		flags = append(flags, "--no-heading")
	}
	return flags
}

var grepLineRe = regexp.MustCompile(`^(.+?):(\d+):(.*)$`)

// groupGrepMatches groups path:line:content lines by file. It returns "" when no line
// parses as a match.
func groupGrepMatches(raw string, ultra bool, maxMatches int, pattern *regexp.Regexp) string {
	type match struct {
		line    string
		content string
	}
	var fileOrder []string
	byFile := map[string][]match{}
	var other []string
	total := 0
	for _, line := range strings.Split(util.StripColors(raw), "\n") {
		line = strings.TrimRight(line, "\r")
		if strings.TrimSpace(line) == "" {
			continue
		}
		m := grepLineRe.FindStringSubmatch(line)
		if m == nil {
			other = append(other, line) // "Binary file x matches"
			continue
		}
		total++
		if _, ok := byFile[m[1]]; !ok {
			fileOrder = append(fileOrder, m[1])
		}
		byFile[m[1]] = append(byFile[m[1]], match{m[2], strings.TrimSpace(m[3])})
	}
	if total == 0 {
		return ""
	}

	if len(other) > 5 {
		other = append(other[:5:5], fmt.Sprintf("[+%d more lines]", len(other)-5))
	}
	if ultra {
		var parts []string
		for _, file := range fileOrder {
			parts = append(parts, fmt.Sprintf("%s:%d", file, len(byFile[file])))
		}
		if len(parts) > 8 {
			parts = append(parts[:8], fmt.Sprintf("\n[+%d more files]", len(parts)-8))
		}
		return strings.Join(append([]string{strings.Join(parts, " ")}, other...), "\n")
	}

	perFile := grepPerFile
	if len(fileOrder) == 1 {
		perFile = maxMatches
	}
	var out []string
	shown := 0
	for fi, file := range fileOrder {
		if shown >= maxMatches {
			left := 0
			for _, f := range fileOrder[fi:] {
				left += len(byFile[f])
			}
			out = append(out, fmt.Sprintf("[+%d more matches in %d %s]", left, len(fileOrder)-fi, plural(len(fileOrder)-fi, "file", "files")))
			break
		}
		ms := byFile[file]
		out = append(out, file)
		n := min(len(ms), perFile, maxMatches-shown)
		for _, m := range ms[:n] {
			out = append(out, fmt.Sprintf("  %s: %s", m.line, clipMatch(m.content, pattern)))
		}
		if n < len(ms) {
			out = append(out, fmt.Sprintf("  [+%d more in this file]", len(ms)-n))
		}
		shown += n
	}
	return strings.Join(append(out, other...), "\n")
}
