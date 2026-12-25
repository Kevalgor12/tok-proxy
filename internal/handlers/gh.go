package handlers

import (
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/Kevalgor12/tok-proxy/internal/util"
)

const (
	ghRows  = 100 // rows shown of a list
	ghTitle = 120 // characters kept of a title
)

// HandleGh handles the GitHub CLI. Its tables become one short line per row, with the number
// or ID that other gh commands take.
func HandleGh(args []string, ultra bool) Result {
	r := execute("gh", args)
	raw := combined(r)
	words, cmdType := subcommand("gh", args)
	if len(words) > 1 && plainWordRe.MatchString(words[1]) && words[0] != "api" {
		cmdType += " " + words[1]
	}
	shown := ""
	switch {
	case strings.TrimSpace(r.Stdout) == "" && (r.ExitCode != 0 || r.Stderr != ""):
		// gh failed, for example because nobody is logged in, or it says that there is nothing
		// to list. With a failed check, gh pr checks also exits with an error, but it still
		// prints the table.
		return messages(cmdType, r, ultra)
	case ghRawOutput(args):
		// JSON, a jq filter or a template is output the caller shaped on purpose, and
		// comments are the content itself: keep them as they are.
		return finalize(strings.TrimSpace(util.StripAnsi(raw)), r, raw, cmdType)
	case cmdType == "gh pr list":
		shown = ghList(r.Stdout, "PR", "PRs", ghLimit(args, 30), ultra, prRow)
	case cmdType == "gh issue list":
		shown = ghList(r.Stdout, "issue", "issues", ghLimit(args, 30), ultra, issueRow)
	case cmdType == "gh run list":
		shown = ghList(r.Stdout, "run", "runs", ghLimit(args, 20), ultra, runRow)
	case cmdType == "gh pr checks":
		shown = formatChecks(r.Stdout, ultra)
	case cmdType == "gh pr view", cmdType == "gh issue view":
		shown = formatView(r.Stdout, ultra)
	case cmdType == "gh pr diff":
		shown = compactPatch(r.Stdout, lines(contentLines, ultra), patchContext)
	}
	if shown == "" {
		return content(cmdType, r, ultra)
	}
	if notes := tidy(r.Stderr); notes != "" {
		shown += "\n" + notes
	}
	return finalize(shown, r, raw, cmdType)
}

// ghRawOutput reports whether the arguments ask gh for output tok must not reshape: JSON
// fields, a jq filter, a Go template, a PR's comments, or the browser.
func ghRawOutput(args []string) bool {
	for _, a := range args {
		if a == "--" {
			break
		}
		switch strings.SplitN(a, "=", 2)[0] {
		case "--json", "--jq", "-q", "--template", "-t", "--comments", "-c", "--web", "-w":
			return true
		}
	}
	return false
}

// tableRows returns the rows of a table that gh prints, with their columns.
func tableRows(raw string) (rows [][]string) {
	for _, line := range nonEmptyLines(util.StripAnsi(raw)) {
		cols := strings.Split(line, "\t")
		for i := range cols {
			cols[i] = strings.TrimSpace(cols[i])
		}
		rows = append(rows, cols)
	}
	return rows
}

// ghLimit returns how many rows of a list the arguments ask for.
func ghLimit(args []string, def int) int {
	for i, a := range args {
		value, ok := strings.CutPrefix(a, "--limit=")
		if (a == "--limit" || a == "-L") && i+1 < len(args) {
			value, ok = args[i+1], true
		} else if !ok {
			value, ok = strings.CutPrefix(a, "-L")
		}
		if n, err := strconv.Atoi(value); ok && err == nil {
			return n
		}
	}
	return def
}

// ghList shows each row of a list the way format says. There may be more than most rows, which is
// where gh stops. It returns "" when a row has a layout that format doesn't know.
func ghList(raw, one, many string, most int, ultra bool, format func(cols []string) (line, state string)) string {
	rows := tableRows(raw)
	var out, states []string
	count := map[string]int{}
	for _, cols := range rows {
		line, state := format(cols)
		if line == "" {
			return ""
		}
		out = append(out, "  "+line)
		if state != "" {
			if count[state] == 0 {
				states = append(states, state)
			}
			count[state]++
		}
	}
	head := fmt.Sprintf("%d %s", len(rows), plural(len(rows), one, many))
	if len(rows) == most {
		head = "first " + head
	}
	for i, state := range states {
		states[i] = fmt.Sprintf("%d %s", count[state], state)
	}
	if len(states) > 0 {
		head += ": " + strings.Join(states, ", ")
	}
	return util.Truncate(strings.Join(append([]string{head}, out...), "\n"), 1+lines(ghRows, ultra))
}

// prRow formats a row of gh pr list: number, title, branch, state, date.
func prRow(cols []string) (string, string) {
	if len(cols) < 4 {
		return "", ""
	}
	return fmt.Sprintf("#%s %s [%s]%s", cols[0], util.ClipLine(cols[1], ghTitle), cols[2], notOpen(cols[3])), ""
}

// issueRow formats a row of gh issue list: number, state, title, labels, date.
func issueRow(cols []string) (string, string) {
	if len(cols) < 4 {
		return "", ""
	}
	labels := ""
	if cols[3] != "" {
		labels = " [" + cols[3] + "]"
	}
	return fmt.Sprintf("#%s %s%s%s", cols[0], util.ClipLine(cols[2], ghTitle), labels, notOpen(cols[1])), ""
}

// notOpen returns " (state)" for a PR or issue that isn't open, so a list fetched with
// --state all or closed says which rows are which.
func notOpen(state string) string {
	state = strings.ToLower(state)
	if state == "" || state == "open" {
		return ""
	}
	return " (" + state + ")"
}

var ghRunStates = []string{"completed", "in_progress", "queued", "requested", "waiting", "pending", "action_required"}

// runRow formats a row of gh run list: status, conclusion, title, workflow, branch, event, ID,
// elapsed time, and date.
func runRow(cols []string) (string, string) {
	if len(cols) < 7 || !slices.Contains(ghRunStates, cols[0]) {
		return "", ""
	}
	result := firstNonEmpty(cols[1], cols[0])
	return fmt.Sprintf("%s %s %s %s: %s", result, cols[6], cols[3], cols[4], util.ClipLine(cols[2], ghTitle)), result
}

// formatChecks shows how many of a PR's checks have which result, and the name and link of each
// one that did not pass. The columns are name, result, elapsed time, link, and description.
func formatChecks(raw string, ultra bool) string {
	known := []string{"pass", "fail", "pending", "skipping", "cancel"}
	count := map[string]int{}
	var rest []string
	for _, cols := range tableRows(raw) {
		if len(cols) < 2 || !slices.Contains(known, cols[1]) {
			return ""
		}
		count[cols[1]]++
		if cols[1] == "pass" || cols[1] == "skipping" {
			continue
		}
		line := "  " + cols[1] + ": " + cols[0]
		if len(cols) > 3 && cols[3] != "" && cols[1] != "pending" {
			line += "  " + cols[3]
		}
		rest = append(rest, line)
	}
	var parts []string
	for _, state := range known {
		if count[state] > 0 {
			parts = append(parts, fmt.Sprintf("%d %s", count[state], state))
		}
	}
	if len(parts) == 0 {
		return ""
	}
	return util.Truncate(strings.Join(append([]string{"checks: " + strings.Join(parts, ", ")}, rest...), "\n"), 1+lines(ghRows, ultra))
}

var ghEmptyField = regexp.MustCompile(`^[a-z-]+:\s*$`)

// formatView shows a PR or an issue without the fields that have no value.
func formatView(raw string, ultra bool) string {
	clean := strings.TrimSpace(util.StripAnsi(raw))
	fields, body, found := strings.Cut(clean+"\n", "\n--\n")
	if !found {
		return ""
	}
	out := strings.ReplaceAll(tidy(fields, ghEmptyField), ":\t", ": ")
	if body = tidy(body); body != "" {
		out += "\n--\n" + cutMiddle(body, ultra)
	}
	return out
}
