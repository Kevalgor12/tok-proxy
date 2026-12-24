// Package handlers holds the per-command output compressors. Each handler runs the real
// command, shrinks its output, and returns a Result the CLI records and prints.
package handlers

import (
	"fmt"
	"strconv"
	"strings"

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
	// is on tok's own stderr. It is used when a pipe after tok cuts tok's output by lines:
	// without tok the command's stderr would not pass through that pipe either.
	Stderr string
	// Private marks a result that leaves out part of Raw on purpose, like the values of
	// environment variables, so Raw must not be shown or saved in its place.
	Private bool
}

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

// failureLines caps what a failing command shows: its start, its end, and the lines that
// look like errors in between.
const failureLines = 150

// failureOutput is what a failing command shows when no handler summary applies.
func failureOutput(r run.Result, raw string) string {
	clean := strings.TrimSpace(util.StripAnsi(raw))
	if clean == "" {
		return fmt.Sprintf("failed (exit %d)", r.ExitCode)
	}
	return util.FocusLines(clean, failureLines)
}

// finalize applies the shared fallback: an empty filtered output becomes "ok" on success,
// or the command's output (start, end, and error lines) on failure.
func finalize(filtered string, r run.Result, raw, cmdType string) Result {
	if filtered == "" {
		if r.ExitCode == 0 {
			filtered = "ok"
		} else {
			filtered = failureOutput(r, raw)
		}
	}
	return Result{Filtered: filtered, Exit: r.ExitCode, Raw: raw, CmdType: cmdType, ExecMs: r.ExecMs}
}

// finalizeRaw is the common fallback for the toolchain handlers: an empty filtered
// output becomes "ok" on success, or the full raw output on failure.
func finalizeRaw(filtered string, r run.Result, raw, cmdType string) Result {
	if filtered == "" {
		if r.ExitCode == 0 {
			filtered = "ok"
		} else {
			filtered = failureOutput(r, raw)
		}
	}
	return Result{Filtered: filtered, Exit: r.ExitCode, Raw: raw, CmdType: cmdType, ExecMs: r.ExecMs}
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

func atoi(s string) int { n, _ := strconv.Atoi(s); return n }

// limit returns at most the first n elements.
func limit[T any](s []T, n int) []T {
	if len(s) > n {
		return s[:n]
	}
	return s
}

// lastN returns at most the last n elements.
func lastN[T any](s []T, n int) []T {
	if len(s) > n {
		return s[len(s)-n:]
	}
	return s
}
