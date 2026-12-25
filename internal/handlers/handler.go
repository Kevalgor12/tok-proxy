// Package handlers holds a handler for each kind of command. It runs the real command,
// shortens what it printed, and returns a Result the CLI records and prints.
//
// They all follow one rule: a handler leaves out only lines it knows to be noise, such as
// progress and passing tests. Everything else stays, in its order, and where a long output is
// cut, a marker line says so. A failed command always shows its own message.
package handlers

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/Kevalgor12/tok-proxy/internal/filter"
	"github.com/Kevalgor12/tok-proxy/internal/registry"
	"github.com/Kevalgor12/tok-proxy/internal/run"
	"github.com/Kevalgor12/tok-proxy/internal/util"
)

type Result struct {
	Filtered string
	Exit     int
	Raw      string
	CmdType  string
	ExecMs   int
	// Stderr, when set, is the command's stderr, kept out of Raw and Filtered and printed as
	// is on tok's own stderr. It is used when a pipe after tok cuts tok's output by lines, as
	// without tok the command's stderr would not pass through that pipe either, and for the
	// error of a command that tok could not start on its own streams.
	Stderr string
	// Private marks a result that leaves out part of Raw on purpose, like the values of
	// environment variables, so Raw must not be shown or saved in its place.
	Private bool
}

// These are variables for tests.
var (
	execute  = run.Run
	attached = run.Attached
)

// combined joins stdout and stderr the way the handlers treat their "raw" input.
func combined(r run.Result) string {
	switch {
	case r.Stderr == "":
		return r.Stdout
	case r.Stdout == "":
		return r.Stderr
	case strings.HasSuffix(r.Stdout, "\n"):
		return r.Stdout + r.Stderr
	default:
		return r.Stdout + "\n" + r.Stderr
	}
}

// How many lines of an output are shown.
const (
	successLines = 60  // messages of a command that worked
	failureLines = 150 // messages of one that failed
	contentLines = 150 // text the caller asked to read, such as a list or a file
)

// lines returns a limit for normal or ultra-compact output.
func lines(n int, ultra bool) int {
	if ultra {
		return n / 4
	}
	return n
}

// tidy drops blank lines and those that match one of noise.
func tidy(text string, noise ...*regexp.Regexp) string {
	var kept []string
next:
	for _, line := range nonEmptyLines(util.StripAnsi(text)) {
		for _, re := range noise {
			if re.MatchString(line) {
				continue next
			}
		}
		kept = append(kept, line)
	}
	return strings.Join(kept, "\n")
}

// messages shows what a command had to say, without the noise. Of a long output it keeps the
// start, the end, and what looks like an error in between.
func messages(cmdType string, r run.Result, ultra bool, noise ...*regexp.Regexp) Result {
	return focused(tidy(combined(r), noise...), cmdType, r, ultra)
}

// focused is messages for text that the handler has tidied already.
func focused(text, cmdType string, r run.Result, ultra bool) Result {
	limit := successLines
	if r.ExitCode != 0 {
		limit = failureLines
	}
	return finalize(util.FocusLines(text, lines(limit, ultra)), r, combined(r), cmdType)
}

// content shows output that the caller asked to read. It is kept as printed, except for colors
// and the middle of a long one.
func content(cmdType string, r run.Result, ultra bool) Result {
	return listing(util.StripAnsi(combined(r)), cmdType, r, ultra)
}

// listing shows text that a handler made of output that the caller asked to read.
func listing(text, cmdType string, r run.Result, ultra bool) Result {
	return finalize(orNoOutput(cutMiddle(text, ultra), r), r, combined(r), cmdType)
}

// orNoOutput says so when a command that worked had nothing to show.
func orNoOutput(text string, r run.Result) string {
	if strings.TrimSpace(text) == "" && r.ExitCode == 0 {
		return "(no output)"
	}
	return text
}

func cutMiddle(text string, ultra bool) string {
	n := lines(contentLines, ultra)
	return util.HeadTail(strings.TrimRight(text, "\n"), n, n*2/3)
}

// finalize gives a command without any output, or with nothing but noise, a line that says
// whether it worked.
func finalize(filtered string, r run.Result, raw, cmdType string) Result {
	if strings.TrimSpace(filtered) == "" {
		filtered = "ok"
		if r.ExitCode != 0 {
			filtered = failureOutput(r, raw)
		}
	}
	return Result{Filtered: filtered, Exit: r.ExitCode, Raw: raw, CmdType: cmdType, ExecMs: r.ExecMs}
}

// failureOutput is the whole output of a failed command, noise included.
func failureOutput(r run.Result, raw string) string {
	clean := strings.TrimSpace(util.StripAnsi(raw))
	if clean == "" {
		return fmt.Sprintf("failed (exit %d)", r.ExitCode)
	}
	return util.FocusLines(clean, failureLines)
}

// HandleOther runs a program that tok has no handler for.
func HandleOther(program string, args []string, ultra bool, maxLines int) Result {
	r := execute(program, args)
	raw := combined(r)
	return finalize(util.FocusLines(tidy(raw), lines(maxLines, ultra)), r, raw, registry.SafeName(program))
}

// HandleErr shows only what a program wrote to stderr. A program that fails without a word
// there shows its output instead.
func HandleErr(program string, args []string) Result {
	r := execute(program, args)
	filtered := strings.TrimSpace(util.StripAnsi(r.Stderr))
	if filtered == "" && r.ExitCode == 0 {
		filtered = "ok (nothing on stderr)"
	}
	return finalize(filtered, r, combined(r), "err:"+registry.SafeName(program))
}

// HandleProxy runs a program on the streams of tok itself, so there is nothing to show after it.
func HandleProxy(program string, args []string) Result {
	r := attached(program, args)
	return Result{Exit: r.ExitCode, Stderr: r.Stderr, CmdType: "proxy:" + registry.SafeName(program), ExecMs: r.ExecMs}
}

// HandleSummary shows about 30 lines of what a program prints, with repeated lines counted.
func HandleSummary(program string, args []string) Result {
	r := execute(program, args)
	raw := combined(r)
	return finalize(util.FocusLines(filter.DeduplicateLines(raw), 30), r, raw, "summary:"+registry.SafeName(program))
}

// subcommand returns the words of a command, without its options, and the command type that
// tok records: the tool and its first word, never an argument.
func subcommand(tool string, args []string) (words []string, cmdType string) {
	words = registry.Words(tool, args)
	if len(words) == 0 || !plainWordRe.MatchString(words[0]) {
		return append(words, ""), tool + " cmd"
	}
	return words, tool + " " + words[0]
}

var plainWordRe = regexp.MustCompile(`^[A-Za-z][\w:-]{0,30}$`)

func word(words []string, i int) string {
	if i < len(words) {
		return words[i]
	}
	return ""
}

func nonEmptyLines(s string) []string {
	var out []string
	for _, l := range strings.Split(s, "\n") {
		if strings.TrimSpace(l) != "" {
			out = append(out, l)
		}
	}
	return out
}

func firstNonEmpty(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}

// limit returns at most the first n elements.
func limit[T any](s []T, n int) []T {
	if len(s) > n {
		return s[:n]
	}
	return s
}
