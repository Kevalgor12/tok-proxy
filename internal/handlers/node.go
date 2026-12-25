package handlers

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/Kevalgor12/tok-proxy/internal/run"
	"github.com/Kevalgor12/tok-proxy/internal/util"
)

var (
	// npmNoise matches progress and advertising while packages are installed.
	npmNoise = regexp.MustCompile(`^(?:npm notice.*|npm timing .*|\d+ packages? (?:are|is) looking for funding|\s*run .npm fund. for details` +
		`|Progress: resolved .*|[+-]{3,}|Lockfile is up to date, resolution step is skipped|\[\d+/\d+\] .*|info (?:Direct|All) dependencies` +
		`|➤ YN0000: (?:[┌└] .*|│? *$|(?:· )?(?:Yarn|Done in) .*)|➤ YN0013:.*)$`)
	npmDeprecated = regexp.MustCompile(`(?i)^(?:npm warn deprecated|\s*WARN\s+deprecated|\s*WARN\s+(\d+) deprecated subdependencies)`)

	// scriptNoise matches what package managers print around a script of the project.
	scriptNoise = regexp.MustCompile(`^(?:> \S+@\S*(?: .*)?|yarn run v[\d.]+|Done in [\d.]+m?s\.?|info Visit https://yarnpkg\.com/\S+ for documentation about this command\.)$`)
)

// HandleNode handles npm, pnpm, and yarn.
func HandleNode(pm string, args []string, ultra bool) Result {
	r := execute(pm, args)
	words, cmdType := subcommand(pm, args)
	sub := words[0]
	if sub == "workspace" {
		sub = word(words, 2)
	}
	switch sub {
	case "install", "i", "in", "add", "ci", "clean-install", "install-clean", "update", "up", "upgrade", "uninstall", "un", "remove", "rm", "dedupe":
		return installed(cmdType, r, ultra)
	case "":
		if pm == "yarn" {
			return installed("yarn install", r, ultra)
		}
		return content(cmdType, r, ultra)
	case "outdated":
		if r.ExitCode == 0 && strings.TrimSpace(combined(r)) == "" {
			return finalize("nothing is outdated", r, "", cmdType)
		}
		return content(cmdType, r, ultra)
	case "list", "ls", "ll", "la", "why", "explain", "view", "info", "show", "search", "audit", "config", "get", "pkg", "query", "bin", "root",
		"prefix", "help", "fund", "whoami", "version", "versions", "pack", "publish", "store", "licenses", "team", "owner", "access", "dist-tag":
		return content(cmdType, r, ultra)
	}
	// Everything else runs a script of the project, which may be a test runner.
	return focused(dropPassed(tidy(combined(r), scriptNoise)), cmdType, r, ultra)
}

// installed shows the outcome of an install. Warnings about deprecated packages, most of them
// deep in the tree, are only counted.
func installed(cmdType string, r run.Result, ultra bool) Result {
	var kept []string
	deprecated := 0
	for _, line := range nonEmptyLines(tidy(combined(r), npmNoise)) {
		if m := npmDeprecated.FindStringSubmatch(line); m != nil {
			n, err := strconv.Atoi(m[1])
			if err != nil {
				n = 1 // the line is about one package
			}
			deprecated += n
			continue
		}
		kept = append(kept, line)
	}
	if deprecated > 0 {
		kept = append(kept, fmt.Sprintf("[+%d more: deprecated packages]", deprecated))
	}
	limit := successLines
	if r.ExitCode != 0 {
		limit = failureLines
	}
	return finalize(util.FocusLines(strings.Join(kept, "\n"), lines(limit, ultra)), r, combined(r), cmdType)
}
