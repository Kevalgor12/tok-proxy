// Package registry is the single source of truth for command rewrite rules: which shell
// commands get proxied through tok. The hook and `tok rewrite` both decide here.
package registry

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// Outcome.Kind is one of: "allow" (rewrite; the hook decides whether it may also approve the
// command), "ask" (rewrite, never approve), "deny" (hand off to the tool's native deny), or
// "none" (pass through unchanged).
type Outcome struct {
	Kind      string
	Rewritten string
}

// A rule matches a command tok has a handler for. Matching runs on the command with env
// assignments, a timeout wrapper, and safe trailing pipes set aside, and with a program
// typed as a path (/mingw64/bin/git, node_modules/.bin/jest) reduced to its name. A match
// rewrites the command to "tok " + the command exactly as typed; tok resolves launchers
// like npx and python -m itself.
type rule struct {
	re     *regexp.Regexp
	action string // "", "allow", "ask", "deny"
}

const (
	jsTools = `tsc|jest|vitest|mocha|eslint|prettier|biome|prisma`
	jsRun   = `(?:npx|bunx)\s+(?:(?:-y|--yes|-q|--quiet|--no-install)\s+)*`
)

var rules = []rule{
	// JS tools behind a package runner. tok keeps the runner and finds the tool behind it.
	{re: regexp.MustCompile(`^` + jsRun + `(?:` + jsTools + `)(\s|$)`)},
	{re: regexp.MustCompile(`^(?:` + jsRun + `)?playwright\s+test(\s|$)`)},
	{re: regexp.MustCompile(`^(?:` + jsRun + `)?next\s+(?:build|lint)(\s|$)`)},

	// Targeted subcommands only - don't mis-summarize unrelated tasks like `pulumi stack`.
	{re: regexp.MustCompile(`^rake\s+test(\s|$)`)},
	{re: regexp.MustCompile(`^pulumi\s+(?:preview|up|destroy)(\s|$)`)},
	{re: regexp.MustCompile(`^terraform\s+(?:plan|apply)(\s|$)`)},

	// Python modules and project runners.
	{re: regexp.MustCompile(`^(?:python[0-9.]*|py)\s+-m\s+(?:pytest|ruff|pip)(\s|$)`)},
	{re: regexp.MustCompile(`^(?:poetry|pipenv|pdm|hatch)\s+run\s+(?:pytest|ruff|python[0-9.]*\s+-m\s+(?:pytest|ruff))(\s|$)`)},
	{re: regexp.MustCompile(`^uvx\s+(?:pytest|ruff)(\s|$)`)},

	// Direct invocations; handlers dispatch per subcommand where it matters.
	{re: regexp.MustCompile(`^(?:git|npm|pnpm|yarn|tsc|jest|vitest|mocha|eslint|prettier|biome)(\s|$)`)},
	{re: regexp.MustCompile(`^(?:docker|kubectl|gh|ls|grep|rg|find|diff)(\s|$)`)},
	{re: regexp.MustCompile(`^(?:pytest|rspec|go|cargo|ruff|golangci-lint|rubocop)(\s|$)`)},
	{re: regexp.MustCompile(`^(?:pip|pip3|uv|bundle|prisma|gem|curl|wget)(\s|$)`)},
}

// leaveAlone matches commands that are never rewritten: dev servers, watchers, and followed
// logs keep running until stopped, but tok prints only once a command exits; `run` and `exec`
// print another program's output, which tok would pass through unchanged anyway.
var leaveAlone = []struct{ re, unless *regexp.Regexp }{
	{re: regexp.MustCompile(`^(?:npm|pnpm|yarn)\s+(?:run\s+|run-script\s+)?(?:[\w.-]+:)*(?:dev|start|serve|watch|preview|storybook)[\w:-]*(\s|$)`)},
	{re: regexp.MustCompile(`\s--watch(?:All)?(?:=(?:true|1))?(\s|$)`)},
	{re: regexp.MustCompile(`^(?:tsc|mocha|(?:npx|bunx)\s+(?:tsc|mocha))\s(?:.*\s)?-w(\s|$)`)},
	{re: regexp.MustCompile(`^(?:docker|kubectl)\s(?:.*\s)?logs\s(?:.*\s)?(?:-f|--follow)(\s|$)`)},
	{re: regexp.MustCompile(`^kubectl\s(?:.*\s)?(?:-w|--watch)(\s|$)`)},
	{re: regexp.MustCompile(`^docker\s+(?:compose\s+)?(?:attach|events|stats)(\s|$)`)},
	{re: regexp.MustCompile(`^docker\s+(?:compose\s+)?up(\s|$)`), unless: regexp.MustCompile(`\s(?:-d|--detach)(\s|$)`)},
	{re: regexp.MustCompile(`^(?:docker\s+(?:compose\s+)?(?:run|exec)|kubectl\s+exec|go\s+run|cargo\s+(?:run|watch))(\s|$)`)},
	// find actions that delete, run another command, or print in their own format: the
	// output is not a list of paths for tok to shorten.
	{re: regexp.MustCompile(`^find\s(?:.*\s)?-(?:delete|exec|execdir|ok|okdir|fprint|fprint0|fprintf|fls|printf|print0)(\s|$)`)},
}

// cutUnsafe matches listings and fetches that a head or tail pipe would get wrong behind
// tok: tok caps or summarizes their output, so the pipe would cut the summary instead of
// the real lines, and a head pipe would no longer stop them early. With such a pipe they
// are left alone.
var cutUnsafe = regexp.MustCompile(`^(?:find|ls|curl|wget|gh)(\s|$)`)

// lineWindowed matches the tools tok can run behind a head or tail pipe: tok keeps the same
// lines the pipe would (stopping the search early for head) and prints one line per match.
var lineWindowed = regexp.MustCompile(`^(?:grep|rg)(\s|$)`)

// lineWindow returns the tok flag for a line-windowed tool's pipe stages: --head N or
// --tail N for one head or tail stage, with any cat stages around it, or "" for no cutting
// stage. It refuses what tok can't reproduce exactly: a byte count, `tail -n +N`, or a
// second cutting stage after the first.
func lineWindow(stages []pipeStage) (string, bool) {
	flag := ""
	for _, st := range stages {
		if st.name == "cat" {
			continue
		}
		if flag != "" || st.lines <= 0 {
			return "", false
		}
		flag = fmt.Sprintf("--%s %d ", st.name, st.lines)
	}
	return flag, true
}

// unsafeChars are the shell tokens that make a segment unsafe to wrap: a pipe or redirect
// that isn't one of the safe suffixes, a subshell, expansion, background job, or newline.
// (Sequential operators && || ; are handled by splitting.)
const unsafeChars = "|&$()<>\n`"

// hasUnsafeToken reports whether s has an unsafe token where the shell would act on it:
// anywhere outside quotes, and for $ and backquotes also inside double quotes. Inside single
// quotes everything is literal. An escaped unsafe character still counts, to stay cautious.
func hasUnsafeToken(s string) bool {
	inSingle, inDouble := false, false
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case inSingle:
			inSingle = c != '\''
		case c == '\\':
			// An escaped character is literal text that the shell hands over as is, like the
			// \| in grep "a\|b". Only a line continuation counts: multi-line commands are
			// left alone.
			if i+1 < len(s) && s[i+1] == '\n' {
				return true
			}
			i++
		case inDouble:
			if c == '$' || c == '`' {
				return true
			}
			inDouble = c != '"'
		case c == '\'':
			inSingle = true
		case c == '"':
			inDouble = true
		case strings.IndexByte(unsafeChars, c) >= 0:
			return true
		}
	}
	return false
}

// RewriteCommand decides how a shell command should be proxied through tok. Real agent
// commands are usually compound ("cd api && npm ci && npm run build"), so the command is
// split on the top-level sequential operators (&& || ;) and each recognized, side-effect-free
// segment is rewritten independently; segments with other pipes, redirects or subshells, or
// commands tok doesn't know, are left exactly as they were. tok preserves every command's
// exit code, so && / || / ; chaining behaves identically after the rewrite.
func RewriteCommand(input string) Outcome { return Rewrite(input, Options{}) }

// Options adjust how a command is rewritten.
type Options struct {
	// NoCache adds --no-cache, for a caller that has not seen earlier output. A subagent
	// starts with a fresh context, so "unchanged since last run" would tell it nothing.
	NoCache bool
}

// Rewrite is RewriteCommand with options.
func Rewrite(input string, opts Options) Outcome {
	cmd := strings.TrimSpace(input)
	if cmd == "" {
		return Outcome{Kind: "none"}
	}
	// A heredoc or here-string is text, like a script or a commit message being written:
	// splitting it at && or ; and rewriting the pieces would change that text.
	if strings.Contains(cmd, "<<") {
		return Outcome{Kind: "none"}
	}
	segs, seps, ok := splitOperators(cmd)
	if !ok {
		return Outcome{Kind: "none"} // unbalanced quotes - don't risk a bad rewrite
	}

	anyRewritten, anyAsk := false, false
	for i, seg := range segs {
		rewritten, kind := rewriteSegment(seg, opts)
		switch kind {
		case "deny":
			return Outcome{Kind: "deny"}
		case "ask":
			segs[i], anyRewritten, anyAsk = rewritten, true, true
		case "allow":
			segs[i], anyRewritten = rewritten, true
		}
	}
	if !anyRewritten {
		return Outcome{Kind: "none"}
	}

	var b strings.Builder
	for i, seg := range segs {
		b.WriteString(seg)
		if i < len(seps) {
			b.WriteString(seps[i])
		}
	}
	kind := "allow"
	if anyAsk {
		kind = "ask"
	}
	return Outcome{Kind: kind, Rewritten: b.String()}
}

// Explain says how tok treats a command, for reports. The verdict is one of:
//
//	"rewritten"  the hook runs it through tok
//	"tok"        it already starts with tok
//	"left-alone" tok has a rule for it, but it is a server, watcher, or interactive command
//	"shell"      tok has a rule for it, but pipes or other shell syntax make wrapping unsafe
//	"no-rule"    tok has no rule for its program
//
// program is the command's main program, past any cd, export, or similar setup steps.
func Explain(input string) (verdict, program string) {
	cmd := strings.TrimSpace(input)
	segs, _, ok := splitOperators(cmd)
	if !ok {
		segs = []string{cmd}
	}
	type part struct{ name, norm string }
	var parts []part
	for _, seg := range segs {
		body, _, _ := splitSafeSuffix(strings.TrimSpace(seg))
		_, core := splitPrefix(body)
		prog, rest := firstToken(core)
		if name := ProgramName(prog); name != "" {
			parts = append(parts, part{name, name + rest})
		}
	}
	for _, p := range parts {
		if !setupStep[p.name] {
			program = p.name
			break
		}
	}
	if program == "" && len(parts) > 0 {
		program = parts[0].name
	}
	if program == "tok" {
		return "tok", program
	}
	if ok {
		if out := RewriteCommand(cmd); out.Kind == "allow" || out.Kind == "ask" {
			return "rewritten", program
		}
	}
	if shellKeyword[program] {
		return "shell", program
	}
	for _, p := range parts {
		for i := range rules {
			if rules[i].re.MatchString(p.norm) {
				if leftAlone(p.norm) {
					return "left-alone", program
				}
				return "shell", program
			}
		}
	}
	return "no-rule", program
}

// setupStep lists commands that only prepare for the real one or label its output, like cd
// in "cd app && npm test" or echo in "echo '== diff' && git diff".
var setupStep = map[string]bool{
	"cd": true, "pushd": true, "popd": true, "export": true, "set": true, "unset": true,
	"source": true, ".": true, "true": true, ":": true, "sleep": true, "echo": true, "printf": true,
}

// shellKeyword lists words that open shell control flow rather than name a program.
var shellKeyword = map[string]bool{
	"for": true, "while": true, "until": true, "if": true, "case": true, "select": true,
	"function": true, "{": true, "(": true, "((": true, "[[": true,
}

// rewriteSegment rewrites one segment if tok handles its command and it is safe to wrap,
// preserving the segment's surrounding whitespace. Returns the (possibly unchanged) segment
// and the decision: "allow" / "ask" / "deny" when a rule matched, "none" otherwise.
func rewriteSegment(seg string, opts Options) (string, string) {
	trimmed := strings.TrimSpace(seg)
	if trimmed == "" {
		return seg, "none"
	}
	body, suffix, sfx := splitSafeSuffix(trimmed)
	if body == "" || hasUnsafeToken(body) {
		return seg, "none"
	}
	prefix, core := splitPrefix(body)
	program, rest := firstToken(core)
	name := ProgramName(program)
	if name == "" || name == "tok" {
		return seg, "none"
	}
	norm := name + rest

	var matched *rule
	for i := range rules {
		if rules[i].re.MatchString(norm) {
			matched = &rules[i]
			break
		}
	}
	if matched == nil || leftAlone(norm) {
		return seg, "none"
	}
	window := ""
	switch {
	case lineWindowed.MatchString(norm):
		w, ok := lineWindow(sfx.stages)
		if !ok {
			return seg, "none"
		}
		window = w
	case cutUnsafe.MatchString(norm) && sfx.cuts():
		return seg, "none"
	case sfx.headFirst:
		rest = limitGitLog(name, rest, sfx.headLines)
	}

	flags := ""
	if opts.NoCache {
		flags += "--no-cache "
	}
	if sfx.dropStderr {
		flags += "--no-stderr "
	}
	flags += window
	rewritten := prefix + "tok " + flags + program + rest + suffix
	lead := seg[:len(seg)-len(strings.TrimLeft(seg, " \t"))]
	trail := seg[len(strings.TrimRight(seg, " \t")):]
	switch matched.action {
	case "deny":
		return seg, "deny"
	case "ask":
		return lead + rewritten + trail, "ask"
	default:
		return lead + rewritten + trail, "allow"
	}
}

func leftAlone(norm string) bool {
	for _, l := range leaveAlone {
		if l.re.MatchString(norm) && (l.unless == nil || !l.unless.MatchString(norm)) {
			return true
		}
	}
	return false
}

// suffixInfo describes the safe suffixes split off a segment.
type suffixInfo struct {
	headFirst  bool        // the first pipe after the command is `head`
	headLines  int         // lines that head keeps, 0 when it counts bytes or the count is unknown
	dropStderr bool        // the command's own stderr goes to /dev/null
	stages     []pipeStage // the pipe stages, in order
}

// cuts reports whether a head or tail stage drops some of the command's lines.
func (s suffixInfo) cuts() bool {
	for _, st := range s.stages {
		if st.name != "cat" {
			return true
		}
	}
	return false
}

// pipeStage is one safe pipe after a command. lines is the plain line count a head or tail
// stage keeps, and 0 when it is anything else (bytes, +N, all but the last N).
type pipeStage struct {
	name  string
	lines int
}

var (
	pipeStageRe   = regexp.MustCompile(`\|\s*(head|tail|cat)((?:\s+(?:-[nc]\s*[+-]?\d+[kKmMbB]?|-\d+|--(?:lines|bytes)(?:=|\s+)[+-]?\d+[kKmMbB]?|-q|--quiet|--silent))*)\s*$`)
	headLinesRe   = regexp.MustCompile(`(?:^|\s)(?:-n\s*(\+?\d+)|-(\d+)|--lines(?:=|\s+)(\+?\d+))(?:\s|$)`)
	stderrToOutRe = regexp.MustCompile(`\s+2>&1\s*$`)
	stderrNullRe  = regexp.MustCompile(`\s+2>\s*/dev/null\s*$`)
	stdinNullRe   = regexp.MustCompile(`\s+<\s*/dev/null\s*$`)
)

// splitSafeSuffix splits off the trailing pieces that work the same behind tok: pipes into
// head, tail, or cat with a plain count, `2>&1`, `2>/dev/null`, and `< /dev/null`. They are
// kept verbatim in suffix. Anything else (`| grep`, `> file`) stays in body, which the caller
// then rejects as unsafe.
func splitSafeSuffix(s string) (body, suffix string, info suffixInfo) {
	body = s
	stderrNull := false
	for {
		if loc := pipeStageRe.FindStringSubmatchIndex(body); loc != nil {
			before := body[:loc[0]]
			if strings.TrimSpace(before) == "" || strings.HasSuffix(before, `\`) {
				break
			}
			stage, args := body[loc[2]:loc[3]], body[loc[4]:loc[5]]
			st := pipeStage{name: stage}
			switch stage {
			case "head":
				info.headFirst, info.headLines = true, headCount(args)
				if info.headLines < 0 {
					info.headFirst = false // `head -n -5` reads everything, like tail
				}
				st.lines = max(info.headLines, 0)
			case "tail":
				info.headFirst = false
				st.lines = tailCount(args)
			}
			info.stages = append([]pipeStage{st}, info.stages...)
			// A redirect seen so far belonged to the stage just removed, not the command.
			stderrNull = false
			suffix = body[len(strings.TrimRight(before, " \t")):] + suffix
			body = strings.TrimRight(before, " \t")
			continue
		}
		if loc := stderrNullRe.FindStringIndex(body); loc != nil {
			stderrNull = true
			suffix, body = body[loc[0]:]+suffix, body[:loc[0]]
			continue
		}
		if loc := stderrToOutRe.FindStringIndex(body); loc != nil {
			suffix, body = body[loc[0]:]+suffix, body[:loc[0]]
			continue
		}
		if loc := stdinNullRe.FindStringIndex(body); loc != nil {
			suffix, body = body[loc[0]:]+suffix, body[:loc[0]]
			continue
		}
		break
	}
	info.dropStderr = stderrNull
	return body, suffix, info
}

// headCount returns the line count of a head stage: 10 by default, 0 when it counts bytes,
// and -1 for the "all but the last N" form.
// tailCount returns the lines `tail` keeps, or 0 when it counts bytes or starts at a line
// (+N) instead of keeping the last lines.
func tailCount(args string) int {
	if strings.Contains(args, "-c") || strings.Contains(args, "--bytes") || strings.Contains(args, "+") ||
		strings.Contains(args, "-n -") || strings.Contains(args, "-n-") || strings.Contains(args, "--lines=-") {
		return 0
	}
	m := headLinesRe.FindStringSubmatch(args)
	if m == nil {
		return 10
	}
	for _, g := range m[1:] {
		if g != "" {
			n, _ := strconv.Atoi(g)
			return n
		}
	}
	return 10
}

func headCount(args string) int {
	if strings.Contains(args, "-c") || strings.Contains(args, "--bytes") {
		return 0
	}
	if strings.Contains(args, "-n -") || strings.Contains(args, "-n-") || strings.Contains(args, "--lines=-") {
		return -1
	}
	m := headLinesRe.FindStringSubmatch(args)
	if m == nil {
		return 10
	}
	for _, g := range m[1:] {
		if g != "" {
			n, _ := strconv.Atoi(strings.TrimPrefix(g, "+"))
			return n
		}
	}
	return 10
}

var (
	gitLogRe   = regexp.MustCompile(`^(\s+log)(\s|$)`)
	gitLimitRe = regexp.MustCompile(`\s(?:-n\s*\d+|-\d+|--max-count(?:=|\s+)\d+|--reverse)(?:\s|$)`)
)

// limitGitLog adds `-n N` to a `git log | head -N` so git stops after the commits head can
// show instead of walking the whole history first. Every commit prints at least one line, so
// head's output is unchanged.
func limitGitLog(name, rest string, n int) string {
	if name != "git" || n <= 0 || !gitLogRe.MatchString(rest) || gitLimitRe.MatchString(rest) {
		return rest
	}
	return gitLogRe.ReplaceAllString(rest, fmt.Sprintf("$1 -n %d$2", n))
}

var (
	envAssignRe = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*=(?:'[^']*'|"[^"\\]*"|[^\s'"\\]*)\s+`)
	timeoutRe   = regexp.MustCompile(`^timeout\s+(?:(?:-[ks]\s+\S+|--?[a-z][a-z-]*(?:=\S+)?)\s+)*\d+(?:\.\d+)?[smhd]?\s+`)
)

// splitPrefix splits leading env assignments (`CI=1 FOO=bar`) and a `timeout N` wrapper off
// the command. They stay in front of tok, which passes the environment on to the command.
func splitPrefix(s string) (prefix, core string) {
	core = s
	for {
		if m := envAssignRe.FindString(core); m != "" {
			prefix, core = prefix+m, core[len(m):]
			continue
		}
		if m := timeoutRe.FindString(core); m != "" {
			prefix, core = prefix+m, core[len(m):]
			continue
		}
		return prefix, core
	}
}

// firstToken splits the program token (possibly a quoted path) from the rest of the command.
func firstToken(s string) (program, rest string) {
	if s == "" {
		return "", ""
	}
	if q := s[0]; q == '"' || q == '\'' {
		if end := strings.IndexByte(s[1:], q); end >= 0 {
			return s[:end+2], s[end+2:]
		}
		return s, ""
	}
	if i := strings.IndexAny(s, " \t"); i >= 0 {
		return s[:i], s[i:]
	}
	return s, ""
}

// ProgramName reduces a program token to the name tok dispatches on: quotes and directories
// are dropped, and so is a Windows executable extension ("C:/Git/cmd/git.exe" -> "git").
func ProgramName(token string) string {
	t := strings.Trim(token, `"'`)
	if i := strings.LastIndexAny(t, `/\`); i >= 0 {
		t = t[i+1:]
	}
	lower := strings.ToLower(t)
	for _, ext := range []string{".exe", ".cmd", ".bat"} {
		if strings.HasSuffix(lower, ext) {
			return lower[:len(lower)-len(ext)]
		}
	}
	return t
}

// programNameRe matches a name that holds nothing but the program itself.
var programNameRe = regexp.MustCompile(`^[A-Za-z0-9_.+-]+$`)

// LeadingProgram returns the name of the first program in cmd, without its folder or any env
// assignment before it, or "?" when the shell would have to work it out.
func LeadingProgram(cmd string) string {
	prefix, core := splitPrefix(strings.TrimSpace(cmd))
	core, _, _ = strings.Cut(core, "\n")
	program, _ := firstToken(core)
	name := ProgramName(program)
	if strings.ContainsAny(prefix, "$`") || !programNameRe.MatchString(name) {
		return "?"
	}
	return name
}

// splitOperators splits cmd on the top-level sequential operators && || ; while respecting
// single/double quotes and backslash escapes, so a separator inside a quoted argument is not
// treated as a split point. It returns the segments, the separators between them
// (len(seps) == len(segs)-1), and ok=false if the quoting is unbalanced.
func splitOperators(cmd string) (segs []string, seps []string, ok bool) {
	var buf strings.Builder
	inSingle, inDouble := false, false
	for i := 0; i < len(cmd); {
		c := cmd[i]
		switch {
		case c == '\\' && i+1 < len(cmd):
			buf.WriteByte(c)
			buf.WriteByte(cmd[i+1])
			i += 2
		case c == '\'' && !inDouble:
			inSingle = !inSingle
			buf.WriteByte(c)
			i++
		case c == '"' && !inSingle:
			inDouble = !inDouble
			buf.WriteByte(c)
			i++
		case !inSingle && !inDouble && c == '&' && i+1 < len(cmd) && cmd[i+1] == '&':
			segs, seps = append(segs, buf.String()), append(seps, "&&")
			buf.Reset()
			i += 2
		case !inSingle && !inDouble && c == '|' && i+1 < len(cmd) && cmd[i+1] == '|':
			segs, seps = append(segs, buf.String()), append(seps, "||")
			buf.Reset()
			i += 2
		case !inSingle && !inDouble && c == ';':
			segs, seps = append(segs, buf.String()), append(seps, ";")
			buf.Reset()
			i++
		default:
			buf.WriteByte(c)
			i++
		}
	}
	if inSingle || inDouble {
		return nil, nil, false
	}
	return append(segs, buf.String()), seps, true
}
