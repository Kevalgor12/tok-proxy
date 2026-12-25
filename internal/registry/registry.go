// Package registry is the single source of truth for command rewrite rules: which shell
// commands get proxied through tok. The hook and `tok rewrite` both decide here.
package registry

import (
	"fmt"
	"regexp"
	"runtime"
	"slices"
	"strings"
)

// Options adjust how a command is rewritten.
type Options struct {
	// Tok is what the rewritten command calls tok by. Empty stands for "tok".
	Tok string
	// Markers says that tok may answer a repeated command with a marker that points back at
	// the earlier output, as it does in Claude Code.
	Markers bool
	// NoCache adds --no-cache, for a caller that has not seen earlier output. A subagent
	// starts with a fresh context, so such a marker would tell it nothing.
	NoCache bool
	// ExitZero adds --exit-zero where the exit code of the line is that of a command whose 1 is
	// an answer, such as "no match" from grep. Claude Code knows these commands by their names,
	// and would take the 1 for an error behind tok.
	ExitZero bool
	// Excluded names the tools and launchers that run without tok.
	Excluded []string
	// Unfit reports whether tok can't start a program with these arguments the way the shell
	// does.
	Unfit func(program string, args []string) bool
}

// onWindows is a variable for tests.
var onWindows = runtime.GOOS == "windows"

var (
	// cutUnsafe lists the listings and fetches that a head or tail pipe would get wrong behind
	// tok: tok caps or summarizes their output, so the pipe would cut the summary instead of
	// the real lines, and a head pipe would no longer stop them early. With such a pipe they
	// are left alone.
	cutUnsafe = set("find ls curl wget gh docker kubectl")

	// lineWindowed lists the tools tok can run behind a head or tail pipe: tok keeps the same
	// lines the pipe would (stopping the search early for head) and prints one line per match.
	lineWindowed = set("grep rg")

	// gitBashTools are the programs that come with Git Bash and get their arguments unchanged.
	gitBashTools = set("grep ls find diff")
)

// Rewrite decides how a shell command runs through tok, and reports whether any of it does.
// Real agent commands are usually compound ("cd api && npm ci && npm run build"), so the
// command is split on the top-level operators && || and ; and each recognized segment is
// rewritten on its own. Segments with other pipes, redirects or subshells, those inside a
// group, and commands tok doesn't know are left exactly as they were. tok preserves every
// command's exit code, so chaining behaves the same after the rewrite.
func Rewrite(input string, opts Options) (string, bool) {
	cmd := strings.TrimSpace(input)
	// A heredoc or here-string is text, like a script or a commit message being written:
	// splitting it at && or ; and rewriting the pieces would change that text.
	if cmd == "" || strings.Contains(cmd, "<<") || replacesPath(cmd) || definesFunction(cmd) {
		return "", false
	}
	segs, seps, ok := split(cmd)
	if !ok {
		return "", false
	}
	last, printing := 0, 0
	for i, seg := range segs {
		if strings.TrimSpace(seg.text) != "" {
			last = i
		}
		if prints(seg) {
			printing++
		}
	}
	// What several commands print may be too long together for Claude Code to show all of it, so a
	// marker could point at output that the model has never seen.
	opts.NoCache = opts.NoCache || opts.Markers && printing > 1

	var b strings.Builder
	rewritten := false
	for i, seg := range segs {
		text := seg.text
		opts := opts
		opts.ExitZero = opts.ExitZero && i == last
		if t, ok := withoutCache(seg, opts); ok {
			text, rewritten = t, true
		} else if !seg.grouped {
			if t, ok := rewriteSegment(text, opts); ok {
				text, rewritten = t, true
			}
		}
		b.WriteString(text)
		if i < len(seps) {
			b.WriteString(seps[i])
		}
	}
	if !rewritten {
		return "", false
	}
	return b.String(), true
}

// rewriteSegment rewrites one segment if tok handles its command and it is safe to wrap: it
// puts "tok" and its flags in front of the command, which stays exactly as typed.
func rewriteSegment(seg string, opts Options) (string, bool) {
	trimmed := strings.TrimSpace(seg)
	body, suffix, info := splitSafeSuffix(trimmed)
	if body == "" || hasUnsafeToken(body) {
		return "", false
	}
	prefix, core := splitPrefix(body)
	program, rest := firstToken(core)
	name := ProgramName(program)
	if name == "" {
		return "", false
	}
	tool, args := toolOf(name, rest)
	if !handled(tool, args) || leftAlone(tool, args) || excluded(opts.Excluded, name, tool) {
		return "", false
	}
	if onWindows && gitBashTools[tool] && (slices.ContainsFunc(args, changedByGitBash) || tool == "grep" && patternIsPath(args)) {
		return "", false
	}
	if opts.Unfit != nil && opts.Unfit(strings.Trim(program, `"'`), arguments(rest)) {
		return "", false
	}

	flags := ""
	switch {
	case lineWindowed[tool]:
		window, ok := lineWindow(info.stages)
		if !ok {
			return "", false
		}
		flags = window
	case info.cuts() && (cutUnsafe[tool] || !keepsLines(tool, args, info.stages)):
		return "", false
	case info.cuts():
		rest = limitGitLog(name, rest, info.headLines())
	}
	if opts.ExitZero && len(info.stages) == 0 && oneIsAnswer(tool, args) {
		flags = "--exit-zero " + flags
	}
	if info.dropStderr {
		flags = "--no-stderr " + flags
	}
	if opts.NoCache {
		flags = "--no-cache " + flags
	}
	tok := opts.Tok
	if tok == "" {
		tok = "tok"
	}
	at := strings.Index(seg, trimmed)
	return seg[:at] + prefix + tok + " " + flags + program + rest + suffix + seg[at+len(trimmed):], true
}

func excluded(list []string, launcher, tool string) bool {
	return slices.Contains(list, launcher) || slices.Contains(list, tool)
}

// prints reports whether a segment may print more than a few words.
func prints(seg segment) bool {
	text := strings.TrimSpace(seg.text)
	_, core := splitPrefix(text)
	program, _ := firstToken(core)
	name := ProgramName(program)
	switch {
	case seg.grouped, strings.Contains(text, "\n"):
		return true
	case name == "echo", name == "printf":
		return strings.Contains(text, "$(") || strings.Contains(text, "`")
	}
	return text != "" && !setupStep[name] && !assignmentRe.MatchString(program)
}

// oneIsAnswer reports whether Claude Code takes exit code 1 of a command for an answer and not for
// an error.
func oneIsAnswer(tool string, args []string) bool {
	switch tool {
	case "grep", "rg", "find", "diff":
		return true
	case "git":
		words := Words(tool, args)
		return len(words) > 0 && (words[0] == "diff" || words[0] == "grep")
	}
	return false
}

// withoutCache adds --no-cache to a command that runs tok itself, for a caller that has not seen
// earlier output and when the output may go to a file. Behind a pipe, tok notices that by itself.
func withoutCache(seg segment, opts Options) (string, bool) {
	trimmed := strings.TrimSpace(seg.text)
	body, _, _ := splitSafeSuffix(trimmed)
	prefix, core := splitPrefix(trimmed)
	program, rest := firstToken(core)
	if !opts.Markers || ProgramName(program) != "tok" || !(opts.NoCache || seg.grouped || hasUnsafeToken(body)) {
		return "", false
	}
	for _, a := range arguments(rest) {
		if a == "--no-cache" {
			return "", false
		}
		if !strings.HasPrefix(a, "-") {
			break
		}
	}
	at := strings.Index(seg.text, trimmed) + len(prefix) + len(program)
	return seg.text[:at] + " --no-cache" + seg.text[at:], true
}

// toolOf returns the tool that a command runs, past a launcher such as npx, and its args.
func toolOf(program, rest string) (tool string, args []string) {
	argv := append([]string{program}, arguments(rest)...)
	i := ToolIndex(argv)
	return ProgramName(argv[i]), argv[i+1:]
}

// gitTail lists the git commands whose output ends the same way after tok has shortened it.
var gitTail = set("status push pull fetch clone commit merge rebase checkout switch add")

// keepsLines reports whether the lines that a head or tail keeps of what tok prints say what they
// would say of the command's own output. tok shows the first 100 and the last 50 lines of long
// output from git at least, except for a diff, which may end with a list of the files left out.
func keepsLines(tool string, args []string, stages []pipeStage) bool {
	var cuts []pipeStage
	for _, st := range stages {
		if st.name == "cat" {
			continue
		}
		if st.lines == 0 {
			return false // it counts bytes, or starts or stops at a line that tok may have moved
		}
		cuts = append(cuts, st)
	}
	switch {
	case tool != "git" && tool != "diff":
		return true
	case len(cuts) != 1:
		return false
	case cuts[0].name == "head":
		return cuts[0].lines <= 100
	}
	words := Words(tool, args)
	return tool == "git" && len(words) > 0 && gitTail[words[0]] && cuts[0].lines <= 50
}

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

var (
	gitLogRe = regexp.MustCompile(`^(\s+log)(\s|$)`)
	// With a format of its own, a commit may print no line at all.
	gitLimitRe = regexp.MustCompile(`\s(?:-n\s*\d+|-\d+|--max-count(?:=|\s+)\d+|--reverse|--(?:format|pretty)\b\S*)(?:\s|$)`)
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

// Explain says how tok treats a command, for reports. The verdict is one of:
//
//	"rewritten"  the hook runs it through tok
//	"tok"        it already starts with tok
//	"left-alone" tok has a handler for it, but it is a server, watcher, or interactive command
//	"excluded"   tok has a handler for it, but it is on the list of tools to run without tok
//	"shell"      tok has a handler for it, but pipes or other shell syntax make wrapping unsafe
//	"no-rule"    tok has no handler for its program
//
// program is the command's main program, past any cd, export, or similar setup steps.
func Explain(input string, without []string) (verdict, program string) {
	cmd := strings.TrimSpace(input)
	segs, _, ok := split(cmd)
	if !ok {
		segs = []segment{{text: cmd}}
	}
	type part struct {
		name, tool string
		args       []string
	}
	var parts []part
	for _, seg := range segs {
		body, _, _ := splitSafeSuffix(strings.TrimSpace(seg.text))
		_, core := splitPrefix(body)
		first, rest := firstToken(core)
		if name := ProgramName(first); name != "" && !assignmentRe.MatchString(first) {
			tool, args := toolOf(name, rest)
			parts = append(parts, part{name, tool, args})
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
	if _, ok := Rewrite(cmd, Options{Excluded: without}); ok {
		return "rewritten", program
	}
	if shellKeyword[program] || (!ok && setupStep[program]) {
		return "shell", program
	}
	for _, p := range parts {
		switch {
		case !handled(p.tool, p.args):
		case excluded(without, p.name, p.tool):
			return "excluded", program
		case leftAlone(p.tool, p.args):
			return "left-alone", program
		default:
			return "shell", program
		}
	}
	return "no-rule", program
}

// setupStep lists commands that only prepare for the real one or label its output, like cd
// in "cd app && npm test" or echo in "echo '== diff' && git diff".
var setupStep = set("cd pushd popd export set unset source . true : sleep echo printf")

// shellKeyword lists words that open shell control flow rather than name a program.
var shellKeyword = set("for while until if case select function { ( (( [[")
