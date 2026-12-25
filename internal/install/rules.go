package install

import "strings"

// ruleText is the rule for a guided tool. It goes along with every request, so it is short.
var ruleText = strings.Join([]string{
	"## tok: shorter command output",
	"",
	"`tok <command>` runs the command, prints a compact version of its output, and returns the same exit code.",
	"Put `tok` in front of a command that starts with one of these:",
	"git, gh, npm, pnpm, yarn, tsc, jest, vitest, mocha, playwright test, eslint, prettier, biome, prisma, next build,",
	"pytest, rspec, rake test, ruff, rubocop, golangci-lint, go build/test/vet, cargo build/test/clippy, pip, uv, bundle, gem,",
	"docker ps/images/logs/build, kubectl get/logs, terraform plan/apply, pulumi, curl, wget, ls, cat, grep, rg, find, diff.",
	"",
	"- `git status` becomes `tok git status`. In a chain, prefix each command: `cd api && tok npm ci`.",
	"- Leave a command with a pipe, a redirect, or `$(...)` as it is.",
	"- Leave dev servers, watch mode, followed logs, and anything that waits for input as they are, such as",
	"  `npm run dev` or `docker logs -f`: tok prints only when a command ends.",
	"- If `tok` is not installed, run the command without it.",
}, "\n")

// The markers around tok's rule in a file that also holds rules of the user's.
const (
	ruleStart = "<!-- tok:start -->"
	ruleEnd   = "<!-- tok:end -->"
)

// setRule puts tok's rule into a rules file, in the place of an earlier one.
func setRule(text string) (string, error) {
	rule := ruleStart + "\n" + ruleText + "\n" + ruleEnd
	if start, end, ok := findRule(text); ok {
		return text[:start] + rule + text[end:], nil
	}
	if text != "" {
		text = strings.TrimRight(text, "\r\n") + "\n\n"
	}
	return text + rule + "\n", nil
}

// dropRule takes tok's rule out of a rules file.
func dropRule(text string) (string, error) {
	start, end, ok := findRule(text)
	if !ok {
		return text, nil
	}
	before, after := strings.TrimRight(text[:start], "\r\n"), strings.TrimLeft(text[end:], "\r\n")
	switch {
	case before == "":
		return after, nil
	case after == "":
		return before + "\n", nil
	}
	return before + "\n\n" + after, nil
}

// findRule returns where tok's rule is in a text. Without its end marker it is the start
// marker alone, since the text below may be the user's.
func findRule(text string) (start, end int, ok bool) {
	start = strings.Index(text, ruleStart)
	if start < 0 {
		return 0, 0, false
	}
	end = strings.Index(text[start:], ruleEnd)
	if end < 0 {
		return start, start + len(ruleStart), true
	}
	return start, start + end + len(ruleEnd), true
}
