package hook

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"

	"github.com/Kevalgor12/tok-proxy/internal/registry"
	"github.com/Kevalgor12/tok-proxy/internal/util"
)

// A hook's "allow" makes Claude Code skip its prompt, and its auto-mode check, for the whole
// command line, including the parts tok did not rewrite. And a rule for the real command,
// like Bash(git push:*), does not match the "tok git push" that runs. So tok judges the
// command as Claude wrote it, and approves only what Claude Code would have run unasked:
//
//   - if a deny or ask rule may apply to any part, tok leaves the command alone, and the rule
//     works as written;
//   - if every part only reads inside the project, or is a command tok knows that an allow
//     rule covers, tok rewrites the command and approves it;
//   - otherwise tok rewrites it without a decision, and Claude Code decides.

// decide says what to tell Claude Code about a command tok is about to rewrite. leave means
// not to rewrite it. cwd is where the command runs, and root the project folder.
func decide(cmd, mode, cwd, root string, rules permissionRules) (approve, leave bool) {
	if rules.stops(cmd, cwd) {
		return false, true
	}
	// Auto mode ignores broad allow rules and plan mode is for reading, so rules count only
	// in the other modes. In bypassPermissions Claude Code needs no approval from a hook.
	var covered func(part) bool
	switch mode {
	case "", "default", "acceptEdits", "dontAsk":
		covered = rules.allows
	}
	if runsUnasked(cmd, cwd, root, covered) {
		return true, false
	}
	// In dontAsk mode Claude Code refuses whatever no rule allows. A rule from the command line,
	// which tok can't see, only fits the command as Claude wrote it.
	return false, mode == "dontAsk" || rules.mayGuard(cmd)
}

// bashRule is the pattern of a Bash permission rule, such as "git push:*" or "npm run *".
// An empty one covers every command.
type bashRule string

// allows reports whether the rule covers cmd, read as narrowly as Claude Code may read it.
func (r bashRule) allows(cmd string) bool {
	if r == "" {
		return true
	}
	if start, ok := strings.CutSuffix(string(r), ":*"); ok {
		return start != "" && !strings.Contains(start, "*") && (cmd == start || strings.HasPrefix(cmd, start+" "))
	}
	return wildcard(string(r), cmd, true)
}

// wildcard reports whether s matches pattern, where * stands for any text. When whole is
// false, s may go on after the match.
func wildcard(pattern, s string, whole bool) bool {
	pieces := strings.Split(pattern, "*")
	rest, ok := strings.CutPrefix(s, pieces[0])
	if !ok {
		return false
	}
	for i, piece := range pieces[1:] {
		if whole && i == len(pieces)-2 {
			return strings.HasSuffix(rest, piece)
		}
		_, after, ok := strings.Cut(rest, piece)
		if !ok {
			return false
		}
		rest = after
	}
	return !whole || rest == ""
}

// permissionRules are the rules from Claude Code's settings that matter to tok.
type permissionRules struct {
	allow        []bashRule // from the user's or an administrator's settings
	projectAllow []bashRule // from the project's settings, which count once the user trusts it
	trusted      func() bool
	stop         []string // deny and ask rules for Bash, and sandbox exclusions, as plain text
	private      []string // names of files and folders from deny and ask rules for Read
}

// stops reports whether a deny or ask rule may apply to any part of cmd when it runs in cwd.
// It reads the rules as widely as it can, since a wrong match only leaves a command unwrapped.
func (p permissionRules) stops(cmd, cwd string) bool {
	if len(p.stop) > 0 && p.stopsCommand(cmd) {
		return true
	}
	if len(p.private) == 0 {
		return false
	}
	// The folder may be a link, or have a short name itself, so its full name counts too.
	full, err := filepath.EvalSymlinks(cwd)
	return p.namesPrivate(cmd) || hasShortName(cmd) ||
		p.namesPrivate(cwd) || p.namesPrivate(full) || (err != nil && hasShortName(cwd))
}

// stopsCommand tries the Bash rules from every word on, to see past an env assignment, a
// wrapper like timeout, or a command substitution.
func (p permissionRules) stopsCommand(cmd string) bool {
	text := plainText(cmd) + " " // the last space lets a trailing " *" match nothing
	for start := 0; start < len(text); {
		tail := text[start:]
		end := strings.IndexByte(tail, ' ')
		named := tail
		if name := registry.ProgramName(tail[:end]); name != "" && name != tail[:end] {
			named = name + tail[end:]
		}
		for _, r := range p.stop {
			if wildcard(r, tail, false) || wildcard(r, named, false) {
				return true
			}
		}
		start += end + 1
	}
	return false
}

// namesPrivate reports whether cmd names a file or folder that a Read rule guards.
func (p permissionRules) namesPrivate(cmd string) bool {
	return slices.ContainsFunc(namesIn(cmd), func(name string) bool {
		return slices.ContainsFunc(p.private, func(guarded string) bool { return mayMeet(guarded, onlyStars(name)) })
	})
}

// hasShortName reports whether cmd may name a file by its 8.3 name, which says too little
// about its real one. HEAD~1 is a commit.
func hasShortName(cmd string) bool {
	return runtime.GOOS == "windows" && slices.ContainsFunc(namesIn(cmd), func(name string) bool {
		return shortName.MatchString(name) && !strings.HasPrefix(name, "head~")
	})
}

// namesIn returns the words of a command and the parts of the paths in it, in lower case. A
// backslash may be an escape or, on Windows, part of a path, so it reads both ways.
func namesIn(cmd string) []string {
	both := plainText(cmd) + " " + plainText(strings.ReplaceAll(cmd, `\`, "/"))
	return strings.FieldsFunc(strings.ToLower(both), func(r rune) bool { return strings.ContainsRune(" /=:,", r) })
}

// shortName matches the 8.3 name Windows may give a file besides its own, like SECRET~1.TXT.
var shortName = regexp.MustCompile(`^[^~]{1,6}~\d+(\.[^.]{0,3})?$`)

// wildcards matches the forms of a pattern that stand for some text.
var wildcards = regexp.MustCompile(`\?|\[[^\]]*\]?|\{[^}]*\}?`)

// onlyStars widens every wildcard in a pattern to *.
func onlyStars(pattern string) string { return wildcards.ReplaceAllString(pattern, "*") }

// mayMeet reports whether some name may match both a and b.
func mayMeet(a, b string) bool {
	switch {
	case !strings.Contains(a, "*"):
		return wildcard(b, a, true)
	case !strings.Contains(b, "*"):
		return wildcard(a, b, true)
	}
	startA, _, _ := strings.Cut(a, "*")
	startB, _, _ := strings.Cut(b, "*")
	endA, endB := a[strings.LastIndex(a, "*")+1:], b[strings.LastIndex(b, "*")+1:]
	return (strings.HasPrefix(startA, startB) || strings.HasPrefix(startB, startA)) &&
		(strings.HasSuffix(endA, endB) || strings.HasSuffix(endB, endA))
}

// plainText drops quotes and backslashes and turns shell operators into spaces, so a rule
// and a command can be compared without regard to shell syntax.
func plainText(s string) string {
	s = strings.Map(func(r rune) rune {
		switch {
		case strings.ContainsRune(`'"\`, r):
			return -1
		case strings.ContainsRune("()`|&;<>{}$\n\r\t", r):
			return ' '
		}
		return r
	}, s)
	return strings.Join(strings.Fields(s), " ")
}

// mayGuard reports whether a Read rule could still apply to cmd, one tok can't vouch for: a
// link may lead to a guarded file under another name. Claude Code follows links, but only for
// the programs it knows to read files, and tok is not one of them.
func (p permissionRules) mayGuard(cmd string) bool {
	return len(p.private) > 0 && slices.ContainsFunc(strings.Fields(plainText(cmd)), readsNamedFiles)
}

// readsNamedFiles reports whether Claude Code checks which files a program is given, whatever
// the rules for the command say. It lists only the programs tok wraps.
func readsNamedFiles(program string) bool {
	switch registry.ProgramName(program) {
	case "ls", "grep", "rg", "find", "diff":
		return true
	}
	return false
}

// allows reports whether an allow rule covers c. It is false for a command tok does not wrap,
// such as rm, even when a rule covers it: Claude Code has more checks for those than the rules.
func (p permissionRules) allows(c part) bool {
	if !c.simple || registry.RewriteCommand(c.text()).Kind == "none" {
		return false
	}
	words := c.words
	forms := []string{c.text(), "tok " + c.text()} // as Claude wrote it, and as tok runs it
	for next := unwrap(words); len(next) < len(words); next = unwrap(words) {
		words = next
		text := part{words: words}.text()
		forms = append(forms, text, "tok "+text)
	}
	// With an env assignment or a wrapper's options in front, the first word doesn't say which
	// program runs.
	if strings.Contains(words[0].text, "=") || wrappers[words[0].text] || readsNamedFiles(words[0].text) {
		return false
	}
	for _, w := range words {
		if w.text == "--no-index" {
			return false // git diff --no-index reads any two files
		}
	}
	covered := func(rules []bashRule) bool {
		for _, r := range rules {
			if slices.ContainsFunc(forms, r.allows) {
				return true
			}
		}
		return false
	}
	return covered(p.allow) || (covered(p.projectAllow) && p.trusted())
}

// wrappers are programs that run the command after them. Claude Code looks past these.
var wrappers = map[string]bool{
	"time": true, "timeout": true, "nohup": true, "nice": true, "command": true, "builtin": true, "noglob": true,
}

// unwrap drops one wrapper, like timeout 60, from the front of a command. It leaves one with
// options.
func unwrap(words []word) []word {
	switch {
	case len(words) < 2 || !wrappers[words[0].text] || strings.HasPrefix(words[1].text, "-"):
		return words
	case words[0].text != "timeout":
		return words[1:]
	case len(words) > 2 && isNumber(strings.TrimRight(words[1].text, "smhd")):
		return words[2:]
	}
	return words
}

// settings is the content of one of Claude Code's settings files.
type settings struct {
	from source
	name string // the file or registry key
	json []byte
}

// source says whose settings they are, in the order in which they matter.
type source int

const (
	// An administrator's settings. Claude Code uses the allow rules of the first of these that
	// has any settings.
	fromServer     source = iota // its server
	fromPolicy                   // the registry or a configuration profile
	fromFiles                    // managed-settings.json and managed-settings.d
	fromUserPolicy               // the user's part of the registry

	fromUser
	fromProject
	// fromAbove is a folder above the project's in the same repository, or the main checkout
	// of a worktree. On some systems Claude Code reads settings there too, so their deny and
	// ask rules count, but not their allow rules.
	fromAbove
)

// managedDir is the folder of the administrator's settings. It is a variable for tests.
var managedDir = func() string {
	switch runtime.GOOS {
	case "windows":
		return `C:\Program Files\ClaudeCode`
	case "darwin":
		return "/Library/Application Support/ClaudeCode"
	}
	return "/etc/claude-code"
}()

// claudeDirs returns the folder of the user's Claude Code settings and the path of its state
// file, which records the folders the user trusts.
func claudeDirs() (config, state string) {
	if dir := os.Getenv("CLAUDE_CONFIG_DIR"); dir != "" {
		return dir, filepath.Join(dir, ".claude.json")
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".claude"), filepath.Join(home, ".claude.json")
}

// readSettings returns the settings that apply in the project, in the order of their sources.
func readSettings(root string) (all []settings, err error) {
	all, err = systemPolicies()
	read := func(from source, path ...string) {
		name := filepath.Join(path...)
		b, readErr := os.ReadFile(name)
		if readErr == nil {
			all = append(all, settings{from, name, b})
		} else if !errors.Is(readErr, fs.ErrNotExist) {
			err = readErr
		}
	}
	user, _ := claudeDirs()
	read(fromServer, user, "remote-settings.json")
	read(fromFiles, managedDir, "managed-settings.json")
	dropIns, _ := filepath.Glob(filepath.Join(managedDir, "managed-settings.d", "*.json"))
	for _, p := range dropIns {
		read(fromFiles, p)
	}
	read(fromUser, user, "settings.json")

	dirs := repoDirs(root)
	if data := worktreeData(filepath.Join(dirs[len(dirs)-1], ".git")); data != "" {
		dirs = append(dirs, filepath.Join(data, "..", "..", "..")) // from /repo/.git/worktrees/name
	}
	from := fromProject
	for _, dir := range dirs {
		read(from, dir, ".claude", "settings.json")
		read(from, dir, ".claude", "settings.local.json")
		from = fromAbove
	}
	slices.SortStableFunc(all, func(a, b settings) int { return int(a.from - b.from) })
	return all, err
}

// repoDirs returns dir and the folders above it, up to the top of its git repository.
func repoDirs(dir string) []string {
	dirs := []string{dir}
	for !util.FileExists(filepath.Join(dir, ".git")) {
		up := filepath.Dir(dir)
		if up == dir {
			break
		}
		dir = up
		dirs = append(dirs, dir)
	}
	return dirs
}

// RulesError says why the hook can't read the permission rules for a project folder, in which
// case it leaves every command there alone. It is nil when they are readable.
func RulesError(root string) error {
	_, err := loadRules(root)
	return err
}

// object is a JSON object. Unlike a struct, it tells keys apart that differ only in case, as
// Claude Code does.
type object map[string]json.RawMessage

// get decodes the value of key into v, which stays as it is when there is none.
func (o object) get(key string, v any) error {
	if raw, ok := o[key]; ok {
		return json.Unmarshal(raw, v)
	}
	return nil
}

// ruleSettings are the parts of a settings file that say which commands may run.
type ruleSettings struct {
	allow, ask, deny []string
	managedOnly      bool // allowManagedPermissionRulesOnly
	helper           bool // has a policyHelper
	sandboxed        bool
	unsandboxed      []string // sandbox.excludedCommands
}

func parseSettings(data []byte) (s ruleSettings, err error) {
	var top, rules, sandbox object
	var helper, helpers any
	if err := json.Unmarshal(data, &top); err != nil {
		return s, err
	}
	err = errors.Join(
		top.get("permissions", &rules), top.get("sandbox", &sandbox),
		rules.get("allow", &s.allow), rules.get("ask", &s.ask), rules.get("deny", &s.deny),
		top.get("allowManagedPermissionRulesOnly", &s.managedOnly),
		top.get("policyHelper", &helper), top.get("policyHelpers", &helpers),
		sandbox.get("enabled", &s.sandboxed), sandbox.get("excludedCommands", &s.unsandboxed))
	s.helper = helper != nil || helpers != nil
	return s, err
}

// loadRules collects the permission rules that apply in the project. It fails when any
// settings can't be read, since their rules are then unknown.
func loadRules(root string) (rules permissionRules, err error) {
	all, err := readSettings(root)
	if err != nil {
		return permissionRules{}, err
	}
	admin := fromUser // the administrator's settings in use, or fromUser when there are none
	adminOnly, sandboxed := false, false
	var unsandboxed []string
	for _, file := range all {
		var s ruleSettings
		data := bytes.TrimSpace(bytes.TrimPrefix(file.json, []byte("\xef\xbb\xbf")))
		if len(data) > 0 {
			if s, err = parseSettings(data); err != nil {
				return permissionRules{}, fmt.Errorf("%s: %w", file.name, err)
			}
		}
		for _, r := range append(s.deny, s.ask...) {
			// The tool may be a pattern here, such as * for every tool.
			if body, ok := ruleBody(r, "Bash", true); ok {
				rules.stop = append(rules.stop, stopPattern(body))
			}
			if body, ok := ruleBody(r, "Read", true); ok {
				rules.private = append(rules.private, guardedNames(body)...)
			}
		}
		sandboxed = sandboxed || s.sandboxed
		for _, c := range s.unsandboxed {
			if strings.Trim(c, "* ") != "" {
				unsandboxed = append(unsandboxed, stopPattern(c))
			}
		}
		byAdmin := file.from < fromUser
		if byAdmin {
			if s.helper {
				return permissionRules{}, fmt.Errorf("%s: a policyHelper program sets the rules", file.name)
			}
			if admin == fromUser && len(data) > len("{}") {
				admin = file.from
			}
			adminOnly = adminOnly || s.managedOnly
		}
		if file.from == fromAbove || (byAdmin && file.from != admin) || (!byAdmin && adminOnly) {
			continue
		}
		for _, r := range s.allow {
			body, ok := ruleBody(r, "Bash", false)
			switch {
			case !ok:
			case file.from == fromProject:
				rules.projectAllow = append(rules.projectAllow, bashRule(body))
			default:
				rules.allow = append(rules.allow, bashRule(body))
			}
		}
	}
	if sandboxed {
		rules.stop = append(rules.stop, unsandboxed...)
	}
	rules.trusted = func() bool { return folderTrusted(root) }
	return rules, nil
}

// stopPattern turns the text of a Bash rule into a pattern for stopsCommand.
func stopPattern(body string) string { return plainText(strings.TrimSuffix(body, ":*")) }

// ruleBody returns the text inside a rule for tool, such as Bash(git push:*). It is empty
// for a rule that covers the whole tool. wide accepts a pattern for the tool's name.
func ruleBody(rule, tool string, wide bool) (string, bool) {
	name, rest, inside := strings.Cut(strings.TrimSpace(rule), "(")
	if name != tool && (!wide || !wildcard(name, tool, true)) {
		return "", false
	}
	if !inside {
		return "", true
	}
	body, ok := strings.CutSuffix(rest, ")")
	body = strings.Join(strings.Fields(body), " ")
	switch body {
	case "*":
		body = ""
	case "":
		body = ":*" // allows nothing, but as a deny rule it may stop everything
	}
	return body, ok
}

// guardedNames returns what a command that names a file covered by a Read rule has to
// mention: the last part of the rule's path that is not only wildcards, such as .env for
// ./.env and secrets for ./secrets/**, and the words of that part, as namesIn would split
// them. It is * when the rule covers every file. Case is dropped, as on Windows and
// macOS it does not tell files apart.
func guardedNames(pattern string) (names []string) {
	// A backslash may be an escape or part of a Windows path.
	for _, p := range []string{strings.ReplaceAll(pattern, `\`, ""), strings.ReplaceAll(pattern, `\`, "/")} {
		last := "*"
		for _, n := range strings.Split(strings.ToLower(p), "/") {
			if n = plainText(onlyStars(n)); strings.Trim(n, "*.~ ") != "" {
				last = n
			}
		}
		names = append(names, last)
		for _, n := range strings.FieldsFunc(last, func(r rune) bool { return strings.ContainsRune(" =:,", r) }) {
			if strings.Trim(n, "*") != "" {
				names = append(names, n)
			}
		}
	}
	return names
}

// folderTrusted reports whether the user has accepted Claude Code's trust question for dir or
// a folder above it in the same repository.
func folderTrusted(dir string) bool {
	_, stateFile := claudeDirs()
	b, err := os.ReadFile(stateFile)
	if err != nil {
		return false
	}
	var state struct {
		Projects map[string]struct {
			HasTrustDialogAccepted bool
		}
	}
	if json.Unmarshal(b, &state) != nil {
		return false
	}
	for _, d := range repoDirs(dir) {
		known, trusted := false, true
		for p, s := range state.Projects {
			if samePath(p, d) {
				known, trusted = true, trusted && s.HasTrustDialogAccepted
			}
		}
		if known && trusted {
			return true
		}
	}
	return false
}

// projectFolders returns the project folder and the folder a command runs in, from the cwd
// in the hook's input. They are empty when unknown.
func projectFolders(cwd string) (root, dir string) {
	dir = nativePath(cwd)
	root = nativePath(os.Getenv("CLAUDE_PROJECT_DIR"))
	if root == "" {
		root = dir
	}
	return root, dir
}
