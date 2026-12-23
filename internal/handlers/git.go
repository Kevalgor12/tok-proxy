package handlers

import (
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/Kevalgor12/tok-proxy/internal/config"
	"github.com/Kevalgor12/tok-proxy/internal/run"
	"github.com/Kevalgor12/tok-proxy/internal/util"
)

func HandleGit(args []string, ultra bool, cfg config.Config) Result {
	sub, subArgs := gitSubcommand(args)
	r := run.Run("git", args)
	raw := combined(r)
	filtered := ""
	diffLines := cfg.Filters.Git.DiffMaxLines
	passthrough := func() string {
		return util.HeadTail(strings.TrimRight(util.StripAnsi(raw), "\n"), cfg.Filters.MaxOutputLines, cfg.Filters.MaxOutputLines/3)
	}

	// A non-zero exit on a read subcommand means git itself failed (not a repo, bad args, ...).
	// The message goes to stderr, leaving stdout empty - which the stdout-only summarizers would
	// otherwise mis-read (status would report "working tree clean"). Surface the real error and
	// keep git's exit code.
	if r.ExitCode != 0 {
		switch sub {
		case "status", "st", "diff", "log", "show":
			return finalize("", r, raw, "git "+sub)
		}
	}

	switch sub {
	case "status", "st":
		filtered = formatGitStatus(r.Stdout, ultra, cfg.Filters.MaxOutputLines)
	case "diff", "show":
		switch {
		case strings.TrimSpace(r.Stdout) == "" && sub == "diff":
			filtered = "no changes"
			if ultra {
				filtered = "0"
			}
		case ultra && sub == "diff":
			filtered = compactDiff(r.Stdout, ultra)
		default:
			// --stat, --name-only, `show rev:path` and other non-patch output pass through.
			if filtered = compactPatch(r.Stdout, diffLines); filtered == "" {
				filtered = passthrough()
			}
		}
	case "log":
		switch {
		case gitLogShowsPatch(subArgs):
			if filtered = compactPatch(r.Stdout, diffLines); filtered == "" {
				filtered = passthrough()
			}
		case gitLogHasDetail(subArgs):
			filtered = util.HeadTail(compactLogText(r.Stdout), cfg.Filters.MaxOutputLines, cfg.Filters.MaxOutputLines/3)
		default:
			// Custom formats and graphs don't parse as commits; show them as git printed them.
			if filtered = formatGitLog(r.Stdout, ultra); filtered == "" {
				filtered = passthrough()
			}
		}
	case "push":
		filtered = compactPush(raw)
	case "pull":
		filtered = compactPull(raw)
	case "add":
		filtered = "ok"
		if ultra {
			filtered = "✓"
		}
		if r.ExitCode != 0 {
			if s := strings.TrimSpace(firstNonEmpty(r.Stderr, raw)); s != "" {
				filtered = s
			}
		}
	case "commit":
		filtered = compactCommit(raw, ultra)
	case "branch":
		filtered = compactBranch(r.Stdout, ultra)
	case "fetch":
		if ultra {
			filtered = "✓ fetch"
		} else {
			filtered = "ok: fetched"
		}
	default:
		filtered = util.Truncate(strings.TrimSpace(util.StripAnsi(raw)), 50)
	}

	return finalize(filtered, r, raw, "git "+firstNonEmpty(sub, "cmd"))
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
	gitPatchFlagRe  = regexp.MustCompile(`^(-p|--patch|-u|-U\d*|--unified(=\d+)?|--cc|-m|--diff-merges=.*)$`)
	gitDetailFlagRe = regexp.MustCompile(`^(--stat.*|--numstat|--shortstat|--name-only|--name-status|--raw|--summary|--graph|--pretty.*|--format.*|--show-signature|--decorate.*|--notes.*|--full-history|--source|--parents|--children|--left-right)$`)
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

var (
	gitTreeCleanRe    = regexp.MustCompile(`(?i)working tree clean`)
	gitStatusChangeRe = regexp.MustCompile(`^\s*(modified|new file|deleted|renamed):\s+(.+)`)
	gitPorcelainRe    = regexp.MustCompile(`^[ MADRCU?][ MADRCU?]\s`)
	gitIndentedRe     = regexp.MustCompile(`^\s{2,}\S`)
)

// gitStatusCounts is the ultra-compact status: counts per kind of change.
func gitStatusCounts(raw string, ultra bool) string {
	clean := util.StripAnsi(raw)
	if gitTreeCleanRe.MatchString(clean) || strings.TrimSpace(clean) == "" {
		if ultra {
			return "clean"
		}
		return "nothing to commit, working tree clean"
	}

	counts := map[string]int{"modified": 0, "new file": 0, "deleted": 0, "renamed": 0, "untracked": 0}
	for _, line := range strings.Split(clean, "\n") {
		if m := gitStatusChangeRe.FindStringSubmatch(line); m != nil {
			counts[m[1]]++
		}
	}

	// Porcelain fallback (M/A/D/R/?? codes) when the long form matched no change lines. Gated on
	// the long-form change counts only - NOT untracked - so mixed `git status --short` output
	// (e.g. " M file" plus "?? file") still gets its modified/deleted lines counted here rather
	// than being masked by the untracked count. The block itself counts the ?? untracked lines.
	var porcelain []string
	for _, l := range strings.Split(clean, "\n") {
		if gitPorcelainRe.MatchString(l) {
			porcelain = append(porcelain, l)
		}
	}
	if len(porcelain) > 0 && counts["modified"]+counts["new file"]+counts["deleted"]+counts["renamed"] == 0 {
		for _, line := range porcelain {
			code := line[:2]
			switch {
			case code == "??":
				counts["untracked"]++
			case strings.ContainsRune(code, 'M'):
				counts["modified"]++
			case strings.ContainsRune(code, 'A'):
				counts["new file"]++
			case strings.ContainsRune(code, 'D'):
				counts["deleted"]++
			case strings.ContainsRune(code, 'R'):
				counts["renamed"]++
			}
		}
	}

	// Count files listed under "Untracked files:". RE2 has no lookahead, so we slice by
	// index up to the next blank line / "Changes" header instead of a lookahead regex.
	if sec := untrackedSection(clean); sec != "" {
		n := 0
		for _, l := range strings.Split(sec, "\n") {
			if (strings.HasPrefix(l, "\t") || gitIndentedRe.MatchString(l)) && !strings.Contains(l, "(use ") {
				n++
			}
		}
		if n > counts["untracked"] {
			counts["untracked"] = n
		}
	}

	type part struct {
		n           int
		short, long string
	}
	order := []part{
		{counts["modified"], "M", "modified"},
		{counts["new file"], "N", "new file"},
		{counts["deleted"], "D", "deleted"},
		{counts["renamed"], "R", "renamed"},
		{counts["untracked"], "U", "untracked"},
	}
	var parts []string
	for _, p := range order {
		if p.n == 0 {
			continue
		}
		if ultra {
			parts = append(parts, fmt.Sprintf("%d%s", p.n, p.short))
		} else {
			parts = append(parts, fmt.Sprintf("%d %s", p.n, p.long))
		}
	}
	if len(parts) == 0 {
		if ultra {
			return "clean"
		}
		return "nothing to commit, working tree clean"
	}
	if ultra {
		return strings.Join(parts, " ")
	}
	return strings.Join(parts, ", ")
}

func untrackedSection(clean string) string {
	idx := strings.Index(clean, "Untracked files:")
	if idx < 0 {
		return ""
	}
	rest := clean[idx:]
	end := len(rest)
	if i := strings.Index(rest, "\n\n"); i >= 0 && i < end {
		end = i
	}
	if i := strings.Index(rest, "\nChanges"); i >= 0 && i < end {
		end = i
	}
	return rest[:end]
}

func compactDiff(raw string, ultra bool) string {
	clean := util.StripAnsi(raw)
	files, added, removed := 0, 0, 0
	for _, line := range strings.Split(clean, "\n") {
		switch {
		case strings.HasPrefix(line, "+++ "):
			files++
		case strings.HasPrefix(line, "+") && !strings.HasPrefix(line, "+++"):
			added++
		case strings.HasPrefix(line, "-") && !strings.HasPrefix(line, "---"):
			removed++
		}
	}
	if files == 0 && added == 0 && removed == 0 {
		if ultra {
			return "0"
		}
		return "no changes"
	}
	if ultra {
		return fmt.Sprintf("+%d-%d/%df", added, removed, files)
	}
	return fmt.Sprintf("%d %s: +%d/-%d", files, plural(files, "file", "files"), added, removed)
}

var (
	gitCommitRe      = regexp.MustCompile(`^commit\s+([0-9a-f]+)`)
	gitDateRe        = regexp.MustCompile(`^Date:\s+(.+)`)
	gitAuthorMergeRe = regexp.MustCompile(`^Author:|^Date:|^Merge:`)
	gitOnelineRe     = regexp.MustCompile(`^([0-9a-f]{7,40})\s+(.+)`)
)

func formatGitLog(raw string, ultra bool) string {
	clean := util.StripAnsi(raw)
	lines := strings.Split(clean, "\n")

	type entry struct{ hash, subject, date string }
	var cur entry
	var out []string
	flush := func() {
		if cur.hash != "" {
			out = append(out, formatLogEntry(cur.hash, cur.subject, cur.date, ultra))
		}
	}

	for _, line := range lines {
		if m := gitCommitRe.FindStringSubmatch(line); m != nil {
			flush()
			cur = entry{hash: shortHash7(m[1])}
			continue
		}
		if dm := gitDateRe.FindStringSubmatch(line); dm != nil {
			cur.date = strings.TrimSpace(dm[1])
			continue
		}
		if cur.hash != "" && cur.subject == "" {
			if subject := strings.TrimSpace(line); subject != "" && !gitAuthorMergeRe.MatchString(line) {
				cur.subject = subject
			}
		}
	}
	flush()

	if len(out) == 0 { // maybe --oneline
		for _, line := range lines {
			if m := gitOnelineRe.FindStringSubmatch(strings.TrimSpace(line)); m != nil {
				out = append(out, shortHash7(m[1])+" "+m[2])
			}
		}
	}
	return strings.Join(out, "\n")
}

func formatLogEntry(hash, subject, date string, ultra bool) string {
	if ultra {
		return hash + " " + subject
	}
	if date != "" {
		return hash + " " + subject + " (" + shortRelative(date) + ")"
	}
	return hash + " " + subject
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

var (
	pushRefRe    = regexp.MustCompile(`\b([\w./-]+)\s*->\s*([\w./-]+)`)
	pushUpToDate = regexp.MustCompile(`(?i)up-to-date|Everything up-to-date`)
)

func compactPush(raw string) string {
	clean := util.StripAnsi(raw)
	if m := pushRefRe.FindStringSubmatch(clean); m != nil {
		return "ok " + m[1] + "→" + m[2]
	}
	if pushUpToDate.MatchString(clean) {
		return "ok: up-to-date"
	}
	return "ok"
}

var (
	pullUpToDateRe = regexp.MustCompile(`(?i)Already up.to.date`)
	pullStatRe     = regexp.MustCompile(`(\d+)\s+files?\s+changed.*?(\d+)\s+insertions?.*?(\d+)\s+deletions?`)
	pullCommitsRe  = regexp.MustCompile(`Fast-forward|Merging|(\d+)\s+commit`)
	pullCommitNRe  = regexp.MustCompile(`(\d+)\s+commit`)
)

func compactPull(raw string) string {
	clean := util.StripAnsi(raw)
	if pullUpToDateRe.MatchString(clean) {
		return "ok: up-to-date"
	}
	if stat := pullStatRe.FindStringSubmatch(clean); stat != nil {
		n := "?"
		if cm := pullCommitNRe.FindStringSubmatch(clean); cm != nil {
			n = cm[1]
		}
		return fmt.Sprintf("ok: %s commits +%s-%s", n, stat[2], stat[3])
	}
	if pullCommitsRe.MatchString(clean) {
		return "ok: pulled"
	}
	return "ok"
}

var (
	commitLineRe        = regexp.MustCompile(`\[\S+\s+([0-9a-f]+)\]\s*(.*)`)
	commitNothingRe     = regexp.MustCompile(`(?i)nothing to commit`)
	branchCurrentLineRe = regexp.MustCompile(`^\*\s+(.+)`)
)

func compactCommit(raw string, ultra bool) string {
	clean := util.StripAnsi(raw)
	if m := commitLineRe.FindStringSubmatch(clean); m != nil {
		if ultra {
			return "✓ " + shortHash7(m[1])
		}
		return "ok " + shortHash7(m[1]) + ": " + m[2]
	}
	if commitNothingRe.MatchString(clean) {
		if ultra {
			return "clean"
		}
		return "nothing to commit"
	}
	if ultra {
		return "✓"
	}
	return "ok"
}

func compactBranch(raw string, ultra bool) string {
	clean := util.StripAnsi(raw)
	var lines []string
	for _, l := range strings.Split(clean, "\n") {
		if strings.TrimSpace(l) != "" {
			lines = append(lines, l)
		}
	}
	current := ""
	for _, line := range lines {
		if m := branchCurrentLineRe.FindStringSubmatch(line); m != nil {
			current = strings.TrimSpace(m[1])
		}
	}
	if ultra {
		return fmt.Sprintf("*%s (%db)", current, len(lines))
	}
	return fmt.Sprintf("current: %s | %d branches total", current, len(lines))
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
	stateNoteRe    = regexp.MustCompile(`(?i)^(you have unmerged paths|all conflicts fixed|you are currently|you are in the middle|(interactive )?rebase in progress|no commits yet)`)
)

// formatGitStatus turns git's long status into the short form agents know: a "## branch"
// line with upstream and ahead/behind, then one "XY path" line per file (X staged, Y not
// staged, ?? untracked). Short and porcelain output is already compact and passes through.
// Output tok doesn't recognize (a translated git, say) passes through rather than being
// reported as clean.
func formatGitStatus(raw string, ultra bool, maxLines int) string {
	clean := strings.ReplaceAll(util.StripAnsi(raw), "\r\n", "\n")
	if ultra {
		return gitStatusCounts(clean, true)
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
			case "staged":
				if code, ok := statusCodes[kind]; ok {
					add(path).x = code
				}
			case "unstaged":
				if code, ok := statusCodes[kind]; ok {
					add(path).y = code
				}
			case "unmerged":
				if code, ok := unmergedCodes[kind]; ok {
					e := add(path)
					e.x, e.y = code[:1], code[1:]
				}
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
		case stateNoteRe.MatchString(line):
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
		if i == gitStatusMaxEntries {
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
