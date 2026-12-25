package handlers

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/Kevalgor12/tok-proxy/internal/config"
	"github.com/Kevalgor12/tok-proxy/internal/util"
)

// gitNoise matches the progress of a transfer and the notes about line endings.
var gitNoise = regexp.MustCompile(`^(?:(?:remote: +)?(?:Enumerating|Counting|Compressing|Writing|Receiving|Unpacking|Finding) (?:objects|sources): .*` +
	`|(?:remote: +)?(?:Resolving deltas|Updating files|Filtering content|Checking out files): .*|Delta compression using .*|(?:remote: )?Total \d+ \(delta .*` +
	`|remote:\s*|warning: (?:in the working copy of '.*', )?(?:LF|CRLF) will be replaced by (?:LF|CRLF).*|The file will have its original line endings in your working directory\.?)$`)

func HandleGit(args []string, ultra bool, cfg config.Config) Result {
	sub, subArgs := gitSubcommand(args)
	r := execute("git", args)
	raw := combined(r)
	cmdType := "git cmd"
	if plainWordRe.MatchString(sub) {
		cmdType = "git " + sub
	}
	maxLines, diffLines := lines(cfg.Filters.MaxOutputLines, ultra), lines(cfg.Filters.Git.DiffMaxLines, ultra)
	asPrinted := func(text string) string {
		return util.HeadTail(strings.TrimRight(util.StripColors(text), "\n"), maxLines, maxLines*2/3)
	}
	patch := func() string {
		return firstNonEmpty(compactPatch(r.Stdout, diffLines, contextLines(subArgs)), asPrinted(r.Stdout))
	}

	// With --exit-code and the like, git diff exits with 1 when there are differences. Any other
	// failure shows what git said, such as a rejected push, a merge conflict, or the output of a
	// hook.
	differs := sub == "diff" && r.ExitCode == 1 && strings.TrimSpace(r.Stderr) == ""
	if sub == "grep" && r.ExitCode == 1 && strings.TrimSpace(raw) == "" {
		return finalize("0 matches", r, raw, cmdType)
	}
	if r.ExitCode != 0 && !differs {
		return messages(cmdType, r, ultra, gitNoise)
	}

	shown := ""
	switch sub {
	case "status", "st":
		if !strings.Contains(r.Stdout, "\ndiff --") { // -v adds a diff
			shown = formatGitStatus(r.Stdout, ultra, cfg.Filters.MaxOutputLines)
		}
	case "diff":
		switch {
		case strings.TrimSpace(r.Stdout) == "" && differs:
			shown = "there are differences"
		case strings.TrimSpace(r.Stdout) == "":
			shown = "no changes"
		case !gitWordDiff(subArgs):
			shown = patch()
		}
	case "show":
		if !gitWordDiff(subArgs) && !gitShowsFile(subArgs) {
			shown = patch()
		}
	case "stash":
		if word(positionals(subArgs), 0) == "show" {
			shown = patch()
		}
	case "log":
		switch {
		case gitWordDiff(subArgs):
		case gitLogShowsPatch(subArgs):
			shown = patch()
		case gitLogHasDetail(subArgs):
			shown = asPrinted(compactLogText(r.Stdout))
		default:
			// Custom formats and graphs don't parse as commits; show them as git printed them.
			shown = asPrinted(formatGitLog(r.Stdout, ultra))
		}
	case "push", "pull", "fetch", "clone", "commit", "merge", "rebase", "checkout", "switch", "restore", "reset", "revert",
		"cherry-pick", "add", "rm", "mv", "gc", "am", "apply", "submodule", "remote", "init", "clean":
		return messages(cmdType, r, ultra, gitNoise)
	}
	if shown == "" {
		shown = asPrinted(r.Stdout)
	}
	if notes := tidy(r.Stderr, gitNoise); notes != "" {
		shown = strings.TrimLeft(shown+"\n"+notes, "\n")
	}
	return finalize(orNoOutput(shown, r), r, raw, cmdType)
}

// gitWordDiff reports whether the arguments ask for a diff that marks words within a line,
// where a + or - in front says nothing.
func gitWordDiff(args []string) bool {
	return slices.ContainsFunc(args, func(a string) bool {
		return strings.HasPrefix(a, "--word-diff") || strings.HasPrefix(a, "--color-words")
	})
}

// gitShowsFile reports whether git show prints a file or folder, as in HEAD:main.go.
func gitShowsFile(args []string) bool {
	return slices.ContainsFunc(positionals(args), func(a string) bool { return strings.Contains(a, ":") })
}

// gitSubcommand skips git's own options (-C dir, -c key=value, --no-pager, ...) and returns
// the subcommand and the arguments after it. With no subcommand (`git --version`) it is "".
func gitSubcommand(args []string) (string, []string) {
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "-C" || a == "-c" || a == "--git-dir" || a == "--work-tree" || a == "--namespace":
			i++
		case strings.HasPrefix(a, "-"):
		default:
			return a, args[i+1:]
		}
	}
	return "", nil
}

var (
	gitPatchFlagRe  = regexp.MustCompile(`^(-p|--patch|--patch-with-stat|-u|-U\d*|--unified(=\d+)?|--cc|-m|--diff-merges=.*|-L.*)$`)
	gitDetailFlagRe = regexp.MustCompile(`^(--stat.*|--compact-summary|--dirstat.*|-g|--walk-reflogs|--cherry.*|--boundary|--numstat|--shortstat|--name-only|--name-status|--raw|--summary|--graph|--pretty.*|--format.*|--show-signature|--decorate.*|--notes.*|--full-history|--source|--parents|--children|--left-right)$`)
)

func gitLogShowsPatch(args []string) bool {
	for _, a := range args {
		if a == "--" {
			break
		}
		if gitPatchFlagRe.MatchString(a) {
			return true
		}
	}
	return false
}

func gitLogHasDetail(args []string) bool {
	for _, a := range args {
		if a == "--" {
			break
		}
		if gitDetailFlagRe.MatchString(a) && a != "--pretty=oneline" && a != "--format=oneline" {
			return true
		}
	}
	return false
}

// compactLogText tidies detailed git log output (--stat, --name-status, custom formats,
// graphs): blank lines go, commit hashes are shortened, message indentation is trimmed.
func compactLogText(raw string) string {
	var out []string
	for _, line := range strings.Split(util.StripAnsi(raw), "\n") {
		line = strings.TrimRight(line, " \r")
		if strings.TrimSpace(line) == "" {
			continue
		}
		if m := patchCommitRe.FindStringSubmatch(line); m != nil {
			line = "commit " + shortHash7(m[1]) + m[2]
		} else if strings.HasPrefix(line, "    ") {
			line = strings.TrimSpace(line)
		}
		out = append(out, line)
	}
	return strings.Join(out, "\n")
}

var gitTreeCleanRe = regexp.MustCompile(`(?i)working tree clean`)

var (
	gitCommitRe  = regexp.MustCompile(`^commit\s+([0-9a-f]+)`)
	gitHeaderRe  = regexp.MustCompile(`^(?:Author|AuthorDate|Commit|CommitDate|Merge|Notes.*): *|^\s*$`)
	gitDateRe    = regexp.MustCompile(`^Date:\s+(.+)`)
	gitOnelineRe = regexp.MustCompile(`^([0-9a-f]{7,40})\s+(.+)`)
)

// formatGitLog gives each commit one line: hash, subject, and age. The rest of the message is
// shown for up to three commits, and counted for more. With anything else among the commits, only
// the layout gets tidied.
func formatGitLog(raw string, ultra bool) string {
	type entry struct {
		hash, date string
		message    []string
	}
	rows := strings.Split(util.StripAnsi(raw), "\n")
	var commits []*entry
	for _, line := range rows {
		if m := gitCommitRe.FindStringSubmatch(line); m != nil {
			commits = append(commits, &entry{hash: shortHash7(m[1])})
			continue
		}
		if len(commits) == 0 {
			continue
		}
		cur := commits[len(commits)-1]
		if m := gitDateRe.FindStringSubmatch(line); m != nil && len(cur.message) == 0 {
			cur.date = strings.TrimSpace(m[1])
		} else if text := strings.TrimSpace(line); strings.HasPrefix(line, "    ") && text != "" {
			cur.message = append(cur.message, text)
		} else if !gitHeaderRe.MatchString(line) {
			return compactLogText(raw)
		}
	}

	var out []string
	for _, c := range commits {
		line := strings.TrimSpace(c.hash + " " + word(c.message, 0))
		if c.date != "" && !ultra {
			line += " (" + shortRelative(c.date) + ")"
		}
		body := c.message[min(1, len(c.message)):]
		if len(body) > 0 && len(commits) > 3 {
			line += fmt.Sprintf(" (+%d lines)", len(body))
		}
		out = append(out, line)
		if len(commits) <= 3 {
			for _, text := range body {
				out = append(out, "  "+text)
			}
		}
	}
	if len(out) == 0 { // maybe --oneline
		for _, line := range rows {
			if m := gitOnelineRe.FindStringSubmatch(strings.TrimSpace(line)); m != nil {
				out = append(out, shortHash7(m[1])+" "+m[2])
			} else if strings.TrimSpace(line) != "" {
				return raw
			}
		}
	}
	return strings.Join(out, "\n")
}

func shortHash7(h string) string {
	if len(h) > 7 {
		return h[:7]
	}
	return h
}

// shortRelative renders a git date (or ISO date) as "3d ago". Git's default log date isn't
// RFC3339, so we try its layout first.
func shortRelative(s string) string {
	var t time.Time
	ok := false
	for _, layout := range []string{"Mon Jan _2 15:04:05 2006 -0700", time.RFC3339Nano, time.RFC3339} {
		if parsed, err := time.Parse(layout, s); err == nil {
			t, ok = parsed, true
			break
		}
	}
	if !ok {
		return s
	}
	sec := int(time.Since(t).Seconds())
	switch {
	case sec < 60:
		return fmt.Sprintf("%ds ago", sec)
	case sec < 3600:
		return fmt.Sprintf("%dm ago", sec/60)
	case sec < 86400:
		return fmt.Sprintf("%dh ago", sec/3600)
	}
	d := sec / 86400
	if d < 30 {
		return fmt.Sprintf("%dd ago", d)
	}
	mo := d / 30
	if mo < 12 {
		return fmt.Sprintf("%dmo ago", mo)
	}
	return fmt.Sprintf("%dy ago", mo/12)
}

const gitStatusMaxEntries = 60

var (
	statusEntryRe = regexp.MustCompile(`^\t(?:([a-z][a-z ]*[a-z]):\s+)?(\S.*)$`)
	statusCodes   = map[string]string{"new file": "A", "modified": "M", "deleted": "D", "renamed": "R", "copied": "C", "typechange": "T"}
	unmergedCodes = map[string]string{"both modified": "UU", "both added": "AA", "both deleted": "DD",
		"added by us": "AU", "added by them": "UA", "deleted by us": "DU", "deleted by them": "UD"}
	branchOnRe     = regexp.MustCompile(`^On branch (.+)$`)
	branchDetachRe = regexp.MustCompile(`^HEAD detached (at|from) (.+)$`)
	upToDateRe     = regexp.MustCompile(`^Your branch is up to date with '(.+)'\.$`)
	aheadRe        = regexp.MustCompile(`^Your branch is ahead of '(.+)' by (\d+) commits?\.$`)
	behindRe       = regexp.MustCompile(`^Your branch is behind '(.+)' by (\d+) commits?`)
	divergedRe     = regexp.MustCompile(`^Your branch and '(.+)' have diverged,$`)
	divergedNumRe  = regexp.MustCompile(`^and have (\d+) and (\d+) different commits each`)
	goneRe         = regexp.MustCompile(`^Your branch is based on '(.+)', but the upstream is gone\.$`)
	statusFillerRe = regexp.MustCompile(`^(?:\s*|nothing (?:added )?to commit.*|no changes added to commit.*|and have \d+ and \d+ different commits each.*)$`)
)

// formatGitStatus turns git's long status into the short form agents know: a "## branch"
// line with upstream and ahead/behind, then what git says about the state, such as a rebase, and
// one "XY path" line per file (X staged, Y not staged, ?? untracked). Short and porcelain output is
// already compact and passes through.
// Output tok doesn't recognize (a translated git, say) passes through rather than being
// reported as clean.
func formatGitStatus(raw string, ultra bool, maxLines int) string {
	clean := util.StripAnsi(raw)
	if ultra {
		return gitStatusCounts(formatGitStatus(clean, false, 1<<30))
	}
	passthrough := func() string {
		return util.HeadTail(strings.TrimRight(clean, "\n"), maxLines, maxLines/3)
	}
	if strings.TrimSpace(clean) == "" || looksPorcelain(clean) {
		return passthrough()
	}

	type entry struct{ x, y, path string }
	var order []string
	entries := map[string]*entry{}
	add := func(path string) *entry {
		if e, ok := entries[path]; ok {
			return e
		}
		e := &entry{x: " ", y: " ", path: path}
		entries[path] = e
		order = append(order, path)
		return e
	}

	var branch, upstream, track string
	var notes []string
	recognized := false
	section := ""
	lines := strings.Split(clean, "\n")
	for i, line := range lines {
		switch {
		case line == "Changes to be committed:":
			section, recognized = "staged", true
			continue
		case line == "Changes not staged for commit:":
			section, recognized = "unstaged", true
			continue
		case line == "Untracked files:":
			section, recognized = "untracked", true
			continue
		case line == "Unmerged paths:":
			section, recognized = "unmerged", true
			continue
		case line == "Ignored files:":
			section, recognized = "ignored", true
			continue
		}
		if m := statusEntryRe.FindStringSubmatch(line); m != nil && section != "" {
			kind, path := m[1], m[2]
			switch section {
			case "staged", "unstaged":
				code, ok := statusCodes[kind]
				if !ok {
					return passthrough()
				}
				if section == "staged" {
					add(path).x = code
				} else {
					add(path).y = code
				}
			case "unmerged":
				code, ok := unmergedCodes[kind]
				if !ok {
					return passthrough()
				}
				e := add(path)
				e.x, e.y = code[:1], code[1:]
			case "untracked":
				e := add(m[0][1:])
				e.x, e.y = "?", "?"
			case "ignored":
				e := add(m[0][1:])
				e.x, e.y = "!", "!"
			}
			continue
		}
		if strings.HasPrefix(line, "\t") || strings.HasPrefix(line, "  (") {
			continue // hints like (use "git add <file>..." to ...)
		}
		switch {
		case branchOnRe.MatchString(line):
			branch, recognized = branchOnRe.FindStringSubmatch(line)[1], true
		case branchDetachRe.MatchString(line):
			m := branchDetachRe.FindStringSubmatch(line)
			branch, recognized = "HEAD (detached "+m[1]+" "+m[2]+")", true
		case upToDateRe.MatchString(line):
			upstream = upToDateRe.FindStringSubmatch(line)[1]
		case aheadRe.MatchString(line):
			m := aheadRe.FindStringSubmatch(line)
			upstream, track = m[1], "ahead "+m[2]
		case behindRe.MatchString(line):
			m := behindRe.FindStringSubmatch(line)
			upstream, track = m[1], "behind "+m[2]
		case divergedRe.MatchString(line):
			upstream = divergedRe.FindStringSubmatch(line)[1]
			if i+1 < len(lines) {
				if m := divergedNumRe.FindStringSubmatch(lines[i+1]); m != nil {
					track = "ahead " + m[1] + ", behind " + m[2]
				}
			}
		case goneRe.MatchString(line):
			upstream, track = goneRe.FindStringSubmatch(line)[1], "gone"
		case !statusFillerRe.MatchString(line):
			notes = append(notes, strings.TrimSuffix(strings.TrimPrefix(line, "You are currently "), "."))
		}
	}

	treeClean := gitTreeCleanRe.MatchString(clean)
	if !recognized || (len(order) == 0 && !treeClean) {
		return passthrough()
	}

	var out []string
	if branch != "" {
		head := "## " + branch
		if upstream != "" {
			head += "..." + upstream
		}
		if track != "" {
			head += " [" + track + "]"
		}
		out = append(out, head)
	}
	out = append(out, notes...)
	if len(order) == 0 {
		return strings.Join(append(out, "nothing to commit, working tree clean"), "\n")
	}
	for i, path := range order {
		if i == gitStatusMaxEntries && maxLines < 1<<30 {
			counts := map[string]int{}
			var kinds []string
			for _, p := range order[i:] {
				code := strings.TrimSpace(entries[p].x + entries[p].y)
				if counts[code] == 0 {
					kinds = append(kinds, code)
				}
				counts[code]++
			}
			var parts []string
			for _, k := range kinds {
				parts = append(parts, fmt.Sprintf("%d %s", counts[k], k))
			}
			out = append(out, fmt.Sprintf("[+%d more files: %s]", len(order)-i, strings.Join(parts, ", ")))
			break
		}
		e := entries[path]
		out = append(out, e.x+e.y+" "+e.path)
	}
	return strings.Join(out, "\n")
}

// gitStatusCounts turns the short form of git status into counts, such as "2M 1U" for two
// modified and one untracked file. C stands for conflicts.
func gitStatusCounts(short string) string {
	count := map[string]int{}
	for _, line := range nonEmptyLines(short) {
		if strings.HasPrefix(line, "## ") || !looksPorcelain(line) {
			continue
		}
		switch code := line[:2]; {
		case code == "??":
			count["U"]++
		case code == "!!":
		case strings.Contains(code, "U") || code == "AA" || code == "DD":
			count["C"]++
		case strings.Contains(code, "R"):
			count["R"]++
		case strings.Contains(code, "D"):
			count["D"]++
		case strings.ContainsAny(code, "AC"):
			count["N"]++
		default:
			count["M"]++
		}
	}
	var parts []string
	for _, k := range []string{"C", "M", "N", "D", "R", "U"} {
		if count[k] > 0 {
			parts = append(parts, fmt.Sprintf("%d%s", count[k], k))
		}
	}
	if len(parts) == 0 {
		if strings.TrimSpace(short) == "" || gitTreeCleanRe.MatchString(short) || looksPorcelain(short) {
			return "clean"
		}
		return short // not a status tok can read
	}
	return strings.Join(parts, " ")
}

var porcelainLineRe = regexp.MustCompile(`^(## |[ MADRCUT?!][ MADRCUT?!] \S)`)

// looksPorcelain reports whether every non-empty line is in short/porcelain form.
func looksPorcelain(s string) bool {
	seen := false
	for _, l := range strings.Split(s, "\n") {
		if strings.TrimSpace(l) == "" {
			continue
		}
		if !porcelainLineRe.MatchString(l) {
			return false
		}
		seen = true
	}
	return seen
}
