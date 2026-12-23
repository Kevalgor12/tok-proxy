package handlers

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/Kevalgor12/tok-proxy/internal/config"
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
	r := run.Run(tool, useArgs)
	raw := combined(r)
	cmdType := tool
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
		filtered = strings.TrimRight(util.StripAnsi(raw), "\n")
	case passthrough:
		filtered = util.HeadTail(strings.TrimRight(util.StripAnsi(raw), "\n"), cfg.Filters.MaxOutputLines, cfg.Filters.MaxOutputLines/3)
	case window && !ultra:
		filtered = grepLines(raw)
	default:
		filtered = groupGrepMatches(raw, ultra, cfg.Filters.Grep.MaxMatches)
		if filtered == "" {
			// Nothing parsed as a match: an error, or a format tok doesn't know. Show it.
			filtered = util.FocusLines(strings.TrimRight(util.StripAnsi(raw), "\n"), cfg.Filters.MaxOutputLines)
		}
	}
	return Result{Filtered: filtered, Exit: r.ExitCode, Raw: raw, CmdType: cmdType, ExecMs: r.ExecMs, Stderr: errOut}
}

// grepLines prints path:line:content matches one per line, in their order, for output that a
// pipe after tok cuts by lines. A file's path is written on its first line only, and every
// line stays a line, so whatever lines the pipe keeps, each match still shows its file:
// the first line tok prints always carries a path.
func grepLines(raw string) string {
	var out []string
	current := ""
	for _, line := range strings.Split(strings.TrimRight(util.StripAnsi(raw), "\n"), "\n") {
		line = strings.TrimRight(line, "\r")
		m := grepLineRe.FindStringSubmatch(line)
		if m == nil {
			out = append(out, line) // "Binary file x matches" and the like, kept in place
			current = ""
			continue
		}
		content := util.ClipLine(strings.TrimSpace(m[3]), grepClipLine)
		if m[1] == current {
			out = append(out, fmt.Sprintf("  %s: %s", m[2], content))
			continue
		}
		current = m[1]
		out = append(out, fmt.Sprintf("%s:%s: %s", m[1], m[2], content))
	}
	return strings.Join(out, "\n")
}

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
// no file names (-h, -I), no line numbers (-N), null separators (-Z), or JSON.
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
			if strings.ContainsRune("clLqZABChIN0123456789", ch) {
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
func groupGrepMatches(raw string, ultra bool, maxMatches int) string {
	type match struct {
		line    string
		content string
	}
	var fileOrder []string
	byFile := map[string][]match{}
	var other []string
	total := 0
	for _, line := range strings.Split(util.StripAnsi(raw), "\n") {
		line = strings.TrimRight(line, "\r")
		if strings.TrimSpace(line) == "" {
			continue
		}
		m := grepLineRe.FindStringSubmatch(line)
		if m == nil {
			other = append(other, line) // "Binary file x matches", warnings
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

	if ultra {
		var parts []string
		for _, file := range fileOrder {
			parts = append(parts, fmt.Sprintf("%s:%d", file, len(byFile[file])))
		}
		return strings.Join(limit(parts, 8), " ")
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
			out = append(out, fmt.Sprintf("  %s: %s", m.line, util.ClipLine(m.content, grepClipLine)))
		}
		if n < len(ms) {
			out = append(out, fmt.Sprintf("  [+%d more in this file]", len(ms)-n))
		}
		shown += n
	}
	if len(other) > 0 {
		out = append(out, limit(other, 5)...)
	}
	return strings.Join(out, "\n")
}
