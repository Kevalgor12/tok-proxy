package handlers

import (
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/Kevalgor12/tok-proxy/internal/registry"
	"github.com/Kevalgor12/tok-proxy/internal/run"
	"github.com/Kevalgor12/tok-proxy/internal/util"
)

// Test runners print a line for every test. The ones that passed are left out, but only when
// the runner's own summary, which counts them, is there. Everything else stays as printed:
// failures, skipped tests, output of the tests, and coverage.

// testRunner describes the output of one runner.
type testRunner struct {
	summary *regexp.Regexp // the line that counts the tests
	mark    string         // a part of that line which is much faster to look for
	passed  *regexp.Regexp // a test that passed, or a file of them
	noise   *regexp.Regexp // progress and headers
	spaced  bool           // a blank line comes before each heading with the least indent
}

const tick = `[✓✔√]`

var testRunners = map[string]testRunner{
	"jest": {
		summary: regexp.MustCompile(`(?m)^Tests: +.*\d+ total`),
		mark:    "Tests:",
		passed:  regexp.MustCompile(`^(?:PASS .*|\s+` + tick + ` .*)$`),
		noise:   regexp.MustCompile(`^(?:Ran all test suites.*|Snapshots: +0 total|\s*Running coverage on untested files\.\.\.)$`),
	},
	"vitest": {
		summary: regexp.MustCompile(`(?m)^\s+Tests +.*\(\d+\)`),
		mark:    "Tests ",
		passed:  regexp.MustCompile(`^\s*` + tick + ` .*$`),
		noise:   regexp.MustCompile(`^(?:\s*RUN +v.*|\s*Start at +.*|⎯+)$`),
	},
	"mocha": {
		summary: regexp.MustCompile(`(?m)^\s+\d+ passing \(`),
		mark:    " passing (",
		passed:  regexp.MustCompile(`^\s+` + tick + ` .*$`),
		spaced:  true,
	},
	"pytest": {
		summary: regexp.MustCompile(`(?m)^(?:=+ )?.*\b\d+ (?:passed|failed|errors?|skipped|deselected|xfailed|xpassed)\b.* in [\d.]+s`),
		mark:    " in ",
		// With -s there are no percentages, and with -n the name of a test comes first on its own.
		passed: regexp.MustCompile(`^(?:\S.* PASSED +\[ *\d+%\]|(?:\S+::.* )?PASSED *|\[gw\d+\] \[ *\d+%\] PASSED .*|(?:\S+\.\w+ )?\.+ *(?:\[ *\d+%\])?)$`),
		noise: regexp.MustCompile(`^(?:=+ test session starts =+|platform \S+ -- Python .*|cachedir: .*|rootdir: .*|configfile: .*|plugins: .*` +
			`|asyncio: mode=.*|(?:collecting \.\.\. ?)?collected \d+ items?|metadata: .*` +
			`|created: \d+/\d+ workers?|\d+ workers? \[\d+ items?\].*|scheduling tests via .*|\S+::\S+ *)$`),
	},
	"rspec": {
		summary: regexp.MustCompile(`(?m)^\d+ examples?, \d+ failures?`),
		mark:    " example",
		noise:   regexp.MustCompile(`^(?:[.F*]+|Randomized with seed \d+|Run options: .*)$`),
	},
	"minitest": {
		summary: regexp.MustCompile(`(?m)^\d+ (?:runs|tests), \d+ assertions, \d+ failures, \d+ errors`),
		mark:    " assertions, ",
		noise:   regexp.MustCompile(`^(?:[.FES]+|Run options: .*|# Running:|Finished in .*)$`),
	},
	"playwright": {
		summary: regexp.MustCompile(`(?m)^\s+\d+ (?:passed|failed|flaky|skipped|did not run|interrupted)\b`),
		passed:  regexp.MustCompile(`^\s+(?:` + tick + `|ok) +\d+ .*$`),
		noise:   regexp.MustCompile(`^(?:To open last HTML report run:|\s+(?:npx|yarn|pnpm exec) playwright show-report.*)$`),
	},
}

// dropPassed shortens the output of a test runner that it can tell by its summary.
func dropPassed(text string) string {
	for _, name := range []string{"jest", "vitest", "mocha", "pytest", "rspec", "minitest", "playwright"} {
		if testRunners[name].counts(text) {
			return testRunners[name].shorten(text)
		}
	}
	return text
}

// counts reports whether a text has the line that counts the tests.
func (t testRunner) counts(text string) bool {
	return strings.Contains(text, t.mark) && t.summary.MatchString(text)
}

func (t testRunner) shorten(text string) string {
	var rows []string
	var spaced []bool // after a blank line
	for blank, all := true, strings.Split(text, "\n"); len(all) > 0; all = all[1:] {
		if strings.TrimSpace(all[0]) == "" {
			blank = true
			continue
		}
		rows, spaced = append(rows, all[0]), append(spaced, blank)
		blank = false
	}
	drop := make([]bool, len(rows))
	// From the end, since a heading, like a describe block, goes when all below it passed.
	for i := len(rows) - 1; i >= 0; i-- {
		if t.passed == nil {
			continue
		}
		if t.passed.MatchString(rows[i]) {
			drop[i] = true
			continue
		}
		at, below := indent(rows[i]), i+1
		if t.spaced && at <= 2 && !spaced[i] {
			continue // what a test printed
		}
		for at > 0 && below < len(rows) && indent(rows[below]) > at && drop[below] {
			below++
		}
		drop[i] = below > i+1 && (below == len(rows) || indent(rows[below]) <= at)
	}
	var out []string
	for i, row := range rows {
		if !drop[i] && (t.noise == nil || !t.noise.MatchString(row)) {
			out = append(out, row)
		}
	}
	return strings.Join(out, "\n")
}

func indent(line string) int { return len(line) - len(strings.TrimLeft(line, " \t")) }

// HandleJsTests handles jest, vitest, and mocha.
func HandleJsTests(runner string, args []string, ultra bool) Result {
	r := execute(runner, vitestRun(runner, args))
	return tested(runner, runner, r, ultra)
}

// vitestRun makes a plain vitest run the tests once. By itself it may wait for changes.
func vitestRun(runner string, args []string) []string {
	known := []string{"run", "bench", "related", "list", "typecheck", "init"}
	if runner != "vitest" || slices.ContainsFunc(registry.Words(runner, args), func(w string) bool { return slices.Contains(known, w) }) ||
		slices.ContainsFunc(args, func(a string) bool {
			return a == "--run" || a == "--help" || a == "-h" || a == "--version" || a == "-v"
		}) {
		return args
	}
	return append([]string{"run"}, args...)
}

// HandleTests handles pytest, rspec, playwright, and rake test.
func HandleTests(runner string, args []string, ultra bool) Result {
	r := execute(runner, args)
	words, cmdType := subcommand(runner, args)
	switch {
	case runner == "rake":
		if words[0] != "test" {
			return messages(cmdType, r, ultra)
		}
		return tested("minitest", cmdType, r, ultra)
	case runner == "playwright" && words[0] != "test":
		return content(cmdType, r, ultra)
	}
	return tested(runner, runner, r, ultra)
}

func tested(runner, cmdType string, r run.Result, ultra bool) Result {
	text := util.StripAnsi(combined(r))
	t := testRunners[runner]
	if !t.counts(text) {
		// No tests ran, or the caller asked for something else, such as a list of them.
		return content(cmdType, r, ultra)
	}
	if runner == "pytest" {
		text = withoutWarnings(text)
	}
	return focused(t.shorten(text), cmdType, r, ultra)
}

var (
	pytestWarnings = regexp.MustCompile(`^=+ warnings summary .*=+$`)
	pytestDocs     = regexp.MustCompile(`^-- Docs: https://docs\.pytest\.org/`)
)

// withoutWarnings leaves out pytest's list of warnings. Its last line counts them.
func withoutWarnings(text string) string {
	rows := nonEmptyLines(text)
	start := slices.IndexFunc(rows, pytestWarnings.MatchString)
	end := slices.IndexFunc(rows, pytestDocs.MatchString)
	if start < 0 || end < start {
		return text
	}
	return strings.Join(slices.Replace(rows, start, end+1, fmt.Sprintf("[... %d lines omitted: warnings ...]", end+1-start)), "\n")
}
