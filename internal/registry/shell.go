package registry

import (
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// skip returns the index after the piece of shell text that starts at i: a quoted string, an
// escaped character, a substitution or subshell with everything in it, or a single character.
// It returns -1 for a piece without an end.
func skip(s string, i int) int {
	until := func(i int, end byte, nested bool) int {
		for i < len(s) {
			switch {
			case s[i] == end:
				return i + 1
			case s[i] == '\\':
				i += 2
			case nested || s[i] == '`' || strings.HasPrefix(s[i:], "$(") || strings.HasPrefix(s[i:], "${"):
				if i = skip(s, i); i < 0 {
					return -1
				}
			default:
				i++
			}
		}
		return -1
	}
	rest := s[i:]
	switch {
	case s[i] == '\\':
		return min(i+2, len(s))
	case strings.HasPrefix(rest, "$'"):
		return until(i+2, '\'', false)
	case s[i] == '\'':
		if end := strings.IndexByte(s[i+1:], '\''); end >= 0 {
			return i + end + 2
		}
		return -1
	case s[i] == '"':
		return until(i+1, '"', false)
	case s[i] == '`':
		return until(i+1, '`', false)
	case strings.HasPrefix(rest, "$("):
		return until(i+2, ')', true)
	case strings.HasPrefix(rest, "${"):
		return until(i+2, '}', true)
	case s[i] == '(':
		return until(i+1, ')', true)
	case startsComment(s, i):
		if end := strings.IndexByte(rest, '\n'); end >= 0 {
			return i + end
		}
		return len(s)
	}
	return i + 1
}

func startsComment(s string, i int) bool {
	return s[i] == '#' && (i == 0 || strings.IndexByte(" \t\n;&|(", s[i-1]) >= 0)
}

// segment is one command of a line. A grouped one is part of a { } block, a loop, a condition
// or a function, whose output or input may be redirected as a whole.
type segment struct {
	text    string
	grouped bool
}

// split cuts a command line at the operators && || and ; that aren't inside quotes, a
// substitution, a subshell, or a comment. seps holds the operators between the segments. It
// isn't ok when a quote or bracket has no partner.
func split(cmd string) (segs []segment, seps []string, ok bool) {
	start := 0
	cut := func(end, width int) {
		segs, seps = append(segs, segment{text: cmd[start:end]}), append(seps, cmd[end:end+width])
		start = end + width
	}
	for i := 0; i < len(cmd); {
		switch {
		case strings.HasPrefix(cmd[i:], "&&"), strings.HasPrefix(cmd[i:], "||"):
			cut(i, 2)
			i += 2
		case cmd[i] == ';':
			cut(i, 1)
			i++
		case cmd[i] == ')':
			return nil, nil, false
		default:
			if i = skip(cmd, i); i < 0 {
				return nil, nil, false
			}
		}
	}
	segs = append(segs, segment{text: cmd[start:]})

	depth := 0
	for i := range segs {
		most := depth
		for _, change := range groupChanges(segs[i].text) {
			depth += change
			most = max(most, depth)
		}
		if depth < 0 {
			return nil, nil, false
		}
		segs[i].grouped = most > 0
	}
	return segs, seps, true
}

var (
	opensGroup  = set("if for while until case select [[ exec")
	closesGroup = set("} fi done esac ]]")
	inGroup     = set("then do else elif ! time")
)

// groupChanges returns +1 for each word of a segment that opens a group and -1 for each that
// closes one. After exec, the rest of the line may go somewhere else, so it opens a group too.
func groupChanges(seg string) (changes []int) {
	first := true // whether a command can start here
	for i := 0; i < len(seg); {
		if strings.IndexByte(" \t", seg[i]) >= 0 {
			i++
			continue
		}
		if strings.IndexByte("\n|&", seg[i]) >= 0 {
			first = true
			i++
			continue
		}
		start := i
		for i < len(seg) && strings.IndexByte(" \t\n|&", seg[i]) < 0 {
			i = skip(seg, i)
		}
		word := seg[start:i]
		switch {
		case word == "{" || (first && opensGroup[word]):
			changes = append(changes, 1)
		case word == "}" || word == "]]" || (first && closesGroup[word]):
			changes = append(changes, -1)
			first = false
		case first && inGroup[word], strings.HasSuffix(word, "()"):
		default:
			first = false
		}
	}
	return changes
}

// arguments returns the words of a simple command as the shell passes them on.
func arguments(s string) (args []string) {
	var word strings.Builder
	inWord := false
	end := func() {
		if inWord {
			args = append(args, word.String())
			word.Reset()
			inWord = false
		}
	}
	quote := byte(0)
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case quote == 0 && startsComment(s, i):
			end()
			return args
		case quote == 0 && strings.IndexByte(" \t\n", c) >= 0:
			end()
			continue
		case quote == 0 && (c == '\'' || c == '"'):
			quote = c
		case c == quote:
			quote = 0
		case c == '\\' && i+1 < len(s) && (quote == 0 || (quote == '"' && strings.IndexByte("\\\"$`", s[i+1]) >= 0)):
			i++
			word.WriteByte(s[i])
		default:
			word.WriteByte(c)
		}
		inWord = true
	}
	end()
	return args
}

// unsafeChars are the shell tokens that make a segment unsafe to wrap: a pipe or redirect
// that isn't one of the safe suffixes, a subshell, expansion, background job, or newline.
const unsafeChars = "|&$()<>\n`"

// hasUnsafeToken reports whether s has an unsafe token where the shell would act on it:
// anywhere outside quotes, and for $ and backquotes also inside double quotes. A comment
// counts too, since text after the command would no longer be the command's.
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
		case strings.IndexByte(unsafeChars, c) >= 0, startsComment(s, i):
			return true
		}
	}
	return false
}

// suffixInfo describes the safe suffixes split off a segment.
type suffixInfo struct {
	dropStderr bool        // the command's own stderr goes to /dev/null
	keepStderr bool        // a later 2>&1 takes it from there again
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

// headLines returns how many lines a head right after the command keeps, or 0.
func (s suffixInfo) headLines() int {
	if len(s.stages) > 0 && s.stages[0].name == "head" {
		return s.stages[0].lines
	}
	return 0
}

// pipeStage is one safe pipe after a command. lines is the plain line count a head or tail
// stage keeps, and 0 when it is anything else (bytes, +N, all but the last N).
type pipeStage struct {
	name  string
	lines int
}

var (
	pipeStageRe   = regexp.MustCompile(`\|\s*(head|tail|cat)((?:\s+(?:-[nc]\s*[+-]?\d+[kKmMbB]?|-\d+|--(?:lines|bytes)(?:=|\s+)[+-]?\d+[kKmMbB]?|-q|--quiet|--silent))*)\s*$`)
	stageCountRe  = regexp.MustCompile(`^\s*(?:-n\s*|--lines(?:=|\s+)|-)(\d+)$`)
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
	for {
		if loc := pipeStageRe.FindStringSubmatchIndex(body); loc != nil {
			before := strings.TrimRight(body[:loc[0]], " \t")
			if before == "" || strings.HasSuffix(before, `\`) {
				break
			}
			name, args := body[loc[2]:loc[3]], body[loc[4]:loc[5]]
			info.stages = append([]pipeStage{{name, stageLines(args)}}, info.stages...)
			// A redirect seen so far belonged to the stage just removed, not the command.
			info.dropStderr, info.keepStderr = false, false
			suffix, body = body[len(before):]+suffix, before
			continue
		}
		cut := func(re *regexp.Regexp) bool {
			loc := re.FindStringIndex(body)
			if loc != nil {
				suffix, body = body[loc[0]:]+suffix, body[:loc[0]]
			}
			return loc != nil
		}
		switch {
		case cut(stderrNullRe):
			info.dropStderr = !info.keepStderr
		case cut(stderrToOutRe):
			info.keepStderr = !info.dropStderr
		case !cut(stdinNullRe):
			return body, suffix, info
		}
	}
	return body, suffix, info
}

// stageLines returns how many lines a head or tail with these options keeps, or 0 when it
// counts bytes, starts at a line (+N), or leaves lines out at the other end (-N).
func stageLines(options string) int {
	for _, quiet := range []string{"-q", "--quiet", "--silent"} {
		options = strings.ReplaceAll(options+" ", " "+quiet+" ", " ")
	}
	options = strings.TrimRight(options, " ")
	if strings.TrimSpace(options) == "" {
		return 10
	}
	if m := stageCountRe.FindStringSubmatch(options); m != nil {
		n, _ := strconv.Atoi(m[1])
		return n
	}
	return 0
}

var (
	envAssignRe  = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*=(?:'[^']*'|"[^"\\]*"|[^\s'"\\]*)\s+`)
	assignmentRe = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*\+?=`)
	timeoutRe    = regexp.MustCompile(`^timeout\s+(?:(?:-[ks]\s+\S+|--?[a-z][a-z-]*(?:=\S+)?)\s+)*\d+(?:\.\d+)?[smhd]?\s+`)
)

// splitPrefix splits leading env assignments (`CI=1 FOO=bar`) and a `timeout N` wrapper off
// the command. They stay in front of tok, which passes the environment on to the command.
func splitPrefix(s string) (prefix, core string) {
	core = s
	for {
		m := envAssignRe.FindString(core)
		if m == "" {
			m = timeoutRe.FindString(core)
		}
		if m == "" {
			return prefix, core
		}
		prefix, core = prefix+m, core[len(m):]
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

// SafeName is ProgramName for what tok records. It is "?" for anything but a plain name, such as a
// whole command in quotes.
func SafeName(token string) string {
	if name := ProgramName(token); programNameRe.MatchString(name) {
		return name
	}
	return "?"
}

// LeadingProgram returns the name of the first program in cmd, without its folder or any env
// assignment before it. It is "?" when the shell would have to work it out, and for a lone
// assignment, whose value may be a path.
func LeadingProgram(cmd string) string {
	prefix, core := splitPrefix(strings.TrimSpace(cmd))
	core, _, _ = strings.Cut(core, "\n")
	program, _ := firstToken(core)
	name := ProgramName(program)
	if strings.ContainsAny(prefix, "$`") || !programNameRe.MatchString(name) || assignmentRe.MatchString(program) {
		return "?"
	}
	return name
}

var (
	unixDrive     = regexp.MustCompile(`^/(?:[A-Za-z]|tmp)(?:/[^:]*)?$`)
	optionAndPath = regexp.MustCompile(`^-[A-Za-z]/`)
)

// changedByGitBash reports whether Git Bash may change an argument on its way to tok. For a
// Windows program it turns what looks like a Unix path into a Windows path, such as
// /api/users into C:/Program Files/Git/api/users, but it doesn't for its own grep. A path like
// /c/Users still names the same folder afterward.
func changedByGitBash(arg string) bool {
	if strings.HasPrefix(arg, "/") {
		return !unixDrive.MatchString(arg)
	}
	if optionAndPath.MatchString(arg) {
		return true
	}
	for i := 1; i < len(arg); i++ {
		if arg[i] != '/' {
			continue
		}
		c := arg[i-1]
		letter := c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c >= 0x80
		if c == ':' {
			// A list of paths, such as a/b:/c, but not a URL or key:/value.
			if strings.Contains(arg[:i-1], "/") && !strings.HasPrefix(arg[i:], "//") {
				return true
			}
			continue
		}
		if !letter && strings.IndexByte(`._~*,+|\/ )]-`, c) < 0 {
			return true
		}
	}
	return false
}

var (
	grepValueOptions = set("--after-context --before-context --context --max-count --include --exclude --exclude-from --exclude-dir --label --binary-files --directories --devices")
	grepPatternRe    = regexp.MustCompile(`^(?:-[A-Za-z]*[ef]|--regexp|--file)`)
)

// patternIsPath reports whether the pattern among the args of grep starts with a slash. Git Bash
// would turn /tmp/a or /c/a into the Windows path of that folder, which is the same for a file to
// search, but not for a text to look for.
func patternIsPath(args []string) bool {
	slash := func(a string) bool { return strings.HasPrefix(a, "/") }
	for i := 0; i < len(args); i++ {
		switch a := args[i]; {
		case a == "--":
			return i+1 < len(args) && slash(args[i+1])
		case grepPatternRe.MatchString(a):
			return slices.ContainsFunc(args, slash)
		case grepValueOptions[a], len(a) > 1 && a[0] == '-' && a[1] != '-' && strings.IndexByte("ABCmdD", a[len(a)-1]) >= 0:
			i++
		case !strings.HasPrefix(a, "-"):
			return slash(a)
		}
	}
	return false
}

var pathValueRe = regexp.MustCompile(`(?:^|[\s;&|({])PATH=("[^"]*"|'[^']*'|[^\s;&|]*)`)

// replacesPath reports whether a command sets PATH without keeping what was in it, after which
// the shell may no longer find tok.
func replacesPath(cmd string) bool {
	return slices.ContainsFunc(pathValueRe.FindAllStringSubmatch(cmd, -1), func(m []string) bool {
		return !strings.Contains(m[1], "$PATH") && !strings.Contains(m[1], "${PATH")
	})
}

// functionRe matches the start of a shell function where a command can start.
var functionRe = regexp.MustCompile(`(?:^|[;&|{(\n])\s*(?:function\s|[^\s;&|(){}]+\s*\(\s*\))`)

// definesFunction reports whether a command line defines a shell function. It may stand in for the
// program of the same name further on, and only the shell can run it.
func definesFunction(cmd string) bool {
	var plain strings.Builder // without what is in quotes
	for i := 0; i < len(cmd); {
		end := skip(cmd, i)
		if end < 0 {
			return false // split refuses it
		}
		if end > i+1 && strings.IndexByte("'\"`\\$", cmd[i]) >= 0 {
			plain.WriteByte('_')
		} else {
			plain.WriteString(cmd[i:end])
		}
		i = end
	}
	return functionRe.MatchString(plain.String())
}

func set(words string) map[string]bool {
	m := map[string]bool{}
	for _, w := range strings.Fields(words) {
		m[w] = true
	}
	return m
}
