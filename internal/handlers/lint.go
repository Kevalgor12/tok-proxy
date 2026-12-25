package handlers

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"

	"github.com/Kevalgor12/tok-proxy/internal/util"
)

// Linters, formatters, and compilers. Each problem keeps its place and message.

var (
	eslintRowRe    = regexp.MustCompile(`^\s+(\d+:\d+)\s+(error|warning)\s+(.*?)(?:\s{2,}(\S+))?\s*$`)
	prettierNoise  = regexp.MustCompile(`^(?:Checking formatting\.\.\.|.* \d+ms \(unchanged\))$`)
	ruffFrameRe    = regexp.MustCompile(`^\s*\d*\s+\|`)
	caretRe        = regexp.MustCompile(`^\s*\^[\s^~-]*(?:\.\.\.)?\s*$`)
	rubocopNoise   = regexp.MustCompile(`^(?:Inspecting \d+ files?|[.CWEFRA]+|Offenses:)$`)
	nextNoise      = regexp.MustCompile(`^\s*(?:[✓√] )?(?:Creating an optimized production build|Collecting page data|Collecting build traces|Finalizing page optimization|Generating static pages|Linting and checking validity of types|Running TypeScript).*$`)
	golangciNoise  = regexp.MustCompile(`^level=info .*$`)
	tscErrorRe     = regexp.MustCompile(`^(\S.*?)\((\d+),(\d+)\): (error|warning) (TS\d+): (.*)$`)
	formatOnlyArgs = []string{"--check", "-c", "--write", "-w", "--list-different", "-l"}
)

// HandleLint handles eslint, biome, and prettier.
func HandleLint(linter string, args []string, ultra bool) Result {
	r := execute(linter, args)
	switch linter {
	case "eslint":
		return finalize(shortEslint(util.StripAnsi(combined(r)), ultra), r, combined(r), linter)
	case "prettier":
		if !slices.ContainsFunc(args, func(a string) bool { return slices.Contains(formatOnlyArgs, a) }) {
			return content(linter, r, ultra) // prettier printed the formatted file
		}
		return messages(linter, r, ultra, prettierNoise)
	}
	return messages(linter, r, ultra)
}

// shortEslint shortens eslint's list: paths are relative to the current folder, and the columns
// lose their padding. When the list is cut, it ends with how often each rule was broken.
func shortEslint(text string, ultra bool) string {
	cwd, _ := os.Getwd()
	var rows []string
	rules := map[string]int{}
	for _, line := range nonEmptyLines(text) {
		if m := eslintRowRe.FindStringSubmatch(line); m != nil {
			rows = append(rows, strings.TrimRight(fmt.Sprintf("  %s %s %s  %s", m[1], m[2], m[3], m[4]), " "))
			rules[firstNonEmpty(m[4], "no rule")]++
			continue
		}
		if filepath.IsAbs(line) {
			if rel, err := filepath.Rel(cwd, line); err == nil && !strings.HasPrefix(rel, "..") {
				line = filepath.ToSlash(rel)
			}
		}
		rows = append(rows, line)
	}
	n := lines(failureLines, ultra)
	if len(rows) <= n {
		return strings.Join(rows, "\n")
	}
	names := make([]string, 0, len(rules))
	for name := range rules {
		names = append(names, name)
	}
	sort.Slice(names, func(i, j int) bool {
		if rules[names[i]] != rules[names[j]] {
			return rules[names[i]] > rules[names[j]]
		}
		return names[i] < names[j]
	})
	for i, name := range names {
		names[i] = fmt.Sprintf("%s %d", name, rules[name])
	}
	shown := util.HeadTail(strings.Join(rows, "\n"), n, n-5)
	if len(names) > 0 {
		shown += "\nBy rule: " + strings.Join(names, ", ")
	}
	return shown
}

// HandleTsc handles the TypeScript compiler.
func HandleTsc(args []string, ultra bool) Result {
	r := execute("tsc", args)
	raw := combined(r)
	if strings.TrimSpace(raw) == "" && r.ExitCode == 0 {
		return finalize("no errors", r, raw, "tsc")
	}
	text, found := groupTscErrors(util.StripAnsi(raw))
	if !found {
		return content("tsc", r, ultra)
	}
	n := lines(failureLines, ultra)
	return finalize(util.HeadTail(text, n, n), r, raw, "tsc")
}

// groupTscErrors lists the errors by file, so that each path is written once, and gives an error
// that a file has several times all its positions on one line. Other lines come after the total.
func groupTscErrors(text string) (list string, found bool) {
	type problem struct {
		at    []string
		text  string
		lines []string // the details below the error
	}
	var files, other []string
	byFile := map[string][]*problem{}
	total := 0
	var last *problem
	for _, line := range nonEmptyLines(text) {
		m := tscErrorRe.FindStringSubmatch(line)
		if m == nil {
			if last != nil && strings.HasPrefix(line, "  ") {
				last.lines = append(last.lines, "  "+line)
			} else {
				other, last = append(other, line), nil
			}
			continue
		}
		total++
		if byFile[m[1]] == nil {
			files = append(files, m[1])
		}
		last = &problem{at: []string{m[2] + ":" + m[3]}, text: m[5] + " " + m[6]}
		if m[4] == "warning" {
			last.text = "warning " + last.text
		}
		byFile[m[1]] = append(byFile[m[1]], last)
	}
	if total == 0 {
		return "", false
	}
	out := []string{fmt.Sprintf("%d %s in %d %s", total, plural(total, "error", "errors"), len(files), plural(len(files), "file", "files"))}
	out = append(out, other...)
	for _, file := range files {
		out = append(out, file)
		var merged []*problem
		seen := map[string]*problem{}
		for _, p := range byFile[file] {
			key := p.text + "\n" + strings.Join(p.lines, "\n")
			if first := seen[key]; first != nil {
				first.at = append(first.at, p.at...)
				continue
			}
			seen[key] = p
			merged = append(merged, p)
		}
		for _, p := range merged {
			out = append(out, "  "+strings.Join(p.at, ", ")+" "+p.text)
			out = append(out, p.lines...)
		}
	}
	return strings.Join(out, "\n"), true
}

func HandleRuff(args []string, ultra bool) Result {
	r := execute("ruff", args)
	words, cmdType := subcommand("ruff", args)
	if slices.Contains(args, "--diff") {
		return content(cmdType, r, ultra)
	}
	switch words[0] {
	case "check":
		return messages(cmdType, r, ultra, ruffFrameRe)
	case "format":
		return messages(cmdType, r, ultra)
	}
	return content(cmdType, r, ultra)
}

func HandleGolangciLint(args []string, ultra bool) Result {
	r := execute("golangci-lint", args)
	return focused(tidy(dropFrames(combined(r)), golangciNoise), "golangci-lint", r, ultra)
}

func HandleRubocop(args []string, ultra bool) Result {
	r := execute("rubocop", args)
	return focused(tidy(dropFrames(combined(r)), rubocopNoise), "rubocop", r, ultra)
}

// dropFrames leaves out the source line that a linter quotes below a problem, with the ^ under
// it. The problem names the file and line. The quoted line may be blank.
func dropFrames(text string) string {
	var out []string
	for _, line := range strings.Split(util.StripAnsi(text), "\n") {
		if caretRe.MatchString(line) && len(out) > 0 {
			out = out[:len(out)-1]
			continue
		}
		out = append(out, line)
	}
	return strings.Join(out, "\n")
}

func HandleNext(args []string, ultra bool) Result {
	r := execute("next", args)
	words, cmdType := subcommand("next", args)
	if words[0] == "lint" {
		return finalize(shortEslint(util.StripAnsi(combined(r)), ultra), r, combined(r), cmdType)
	}
	return messages(cmdType, r, ultra, nextNoise)
}
