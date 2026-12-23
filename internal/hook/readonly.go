package hook

import (
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"

	"github.com/Kevalgor12/tok-proxy/internal/registry"
	"github.com/Kevalgor12/tok-proxy/internal/util"
)

// reader is a read-only command tok vouches for.
type reader struct {
	// options are those it may carry. A trailing = marks one that takes a value, and [=] one
	// whose value, if any, is in the same word.
	options  string
	operands bool // whether it may name files, revisions, or items
}

const (
	gitStat = " --stat --numstat --shortstat --name-only --name-status --color --no-color"
	gitLog  = " --oneline --graph --decorate --no-decorate --date= --all --since= --after= --until= --before= --max-count= -n="
	grepOpt = "-r --recursive -n --line-number -i --ignore-case -l --files-with-matches -L --files-without-match " +
		"-c --count -o --only-matching -v --invert-match -w --word-regexp -x --line-regexp -E --extended-regexp " +
		"-F --fixed-strings -P --perl-regexp -G --basic-regexp -H --with-filename -h --no-filename -q --quiet " +
		"-s --no-messages -a --text -I -e= --regexp= -A= --after-context= -B= --before-context= -C= --context[=] " +
		"-m= --max-count= --include= --exclude= --exclude-dir= --color[=]"
	ghRepo = " --json= --repo= -R="
)

// readers are the common part of what Claude Code itself runs without asking. An option that
// writes a file or runs a program is not listed, and neither is one that Claude Code would ask
// about, so any option missing here leaves the decision to Claude Code.
var readers = map[string]reader{
	"git status": {"-s --short -b --branch -v --verbose --long --porcelain --ignored --no-renames --untracked-files[=]", true},
	"git diff": {"-p -u -R -S= -G= --cached --staged --summary --word-diff --no-renames --no-ext-diff --check " +
		"--full-index --minimal --patience --histogram --ignore-all-space --ignore-space-change " +
		"--ignore-blank-lines --function-context --exit-code --quiet --diff-filter=" + gitStat, true},
	"git log": {"-p --patch -s --no-patch -S= -G= --no-ext-diff --author= --grep= --abbrev-commit --first-parent --merges " +
		"--no-merges --reverse --skip= --follow --topo-order --date-order --diff-filter= --format[=] --pretty[=]" + gitStat + gitLog, true},
	"git show": {"-p --patch -s --no-patch -m --no-ext-diff --oneline --decorate --no-decorate --date= --abbrev-commit " +
		"--word-diff --first-parent --raw --quiet --diff-filter= --format[=] --pretty[=]" + gitStat, true},
	"git blame":         {"-L= -w -s -e -l -t -M -C --porcelain --date= --color --no-color", true},
	"git branch":        {"-l --list -a --all -r --remotes -v -vv --verbose --show-current --merged --no-merged --color --no-color", true},
	"git tag":           {"-l --list", true},
	"git remote":        {"-v --verbose", false},
	"git stash list":    {"--oneline --date= --max-count= -n=", false},
	"git stash show":    {"-p --patch" + gitStat, true},
	"git worktree list": {"--porcelain -v --verbose", false},
	"git reflog":        {gitLog, false},
	"git reflog show":   {gitLog, true},
	"git ls-files": {"-c --cached -d --deleted -m --modified -o --others -i --ignored -s --stage -z -t " +
		"--exclude-standard --full-name --error-unmatch", true},
	"git rev-parse":    {"--verify --short[=] --abbrev-ref --symbolic-full-name --show-toplevel", true},
	"git merge-base":   {"--is-ancestor --all", true},
	"git config --get": {"--global --local --system --show-origin", true},
	"git grep": {"-n --line-number -i --ignore-case -v -w --word-regexp -l --files-with-matches -c --count " +
		"-E --extended-regexp -F --fixed-strings -P --perl-regexp -e=", true},
	"git cat-file":     {"-t -s -p -e", true},
	"git describe":     {"--tags --long --always --dirty --exact-match --abbrev[=] --match=", true},
	"git for-each-ref": {"--format= --sort= --count= --contains= --merged= --points-at=", true},
	"git rev-list":     {"--count --all --max-count= -n= --no-merges --merges --since= --until= --author=", true},
	"git shortlog":     {"-s --summary -n --numbered -e --email --no-merges --since= --until=", true},

	"grep":  {grepOpt, true},
	"egrep": {grepOpt, true},
	"fgrep": {grepOpt, true},
	"rg": {"-n --line-number -i --ignore-case -S --smart-case -l --files-with-matches --files-without-match -c --count " +
		"-o --only-matching -v --invert-match -w --word-regexp -F --fixed-strings -H --heading --no-heading --column " +
		"-q --quiet --hidden --no-ignore -u -a --text -e= --regexp= -A= --after-context= -B= --before-context= " +
		"-C= --context= -m= --max-count= -g= --glob= -t= --type= -T= --type-not= --max-depth= --color=", true},

	"gh pr view":       {"--comments" + ghRepo, true},
	"gh pr list":       {"--state= -s= --author= --assignee= --label= --limit= -L= --base= --head= --search= --draft" + ghRepo, false},
	"gh pr diff":       {"--name-only --patch --color= --repo= -R=", true},
	"gh pr checks":     {"--required" + ghRepo, true},
	"gh pr status":     {ghRepo, false},
	"gh issue view":    {"--comments" + ghRepo, true},
	"gh issue list":    {"--state= -s= --author= --assignee= --label= --limit= -L= --milestone= --search=" + ghRepo, false},
	"gh issue status":  {ghRepo, false},
	"gh run list":      {"--branch= -b= --status= -s= --workflow= -w= --limit= -L= --event= -e= --commit= -c=" + ghRepo, false},
	"gh run view":      {"--log --log-failed --exit-status --verbose -v --job= -j= --attempt=" + ghRepo, true},
	"gh repo view":     {"--json=", true},
	"gh release list":  {"--limit= -L=" + ghRepo, false},
	"gh release view":  {ghRepo, true},
	"gh workflow list": {"--all -a --limit= -L=" + ghRepo, false},

	"docker ps":      {"-a --all -q --quiet --no-trunc -s --size -l --latest -n= --last= -f= --filter=", false},
	"docker images":  {"-a --all -q --quiet --no-trunc --digests -f= --filter=", true},
	"docker logs":    {"-t --timestamps --details --tail= -n= --since= --until=", true},
	"docker inspect": {"-s --size --type=", true},
}

// fileReaders only read the files they are given, whatever their options, apart from the
// findActions of find.
var fileReaders = map[string]bool{
	"ls": true, "cat": true, "head": true, "tail": true, "wc": true, "diff": true, "stat": true, "du": true, "find": true,
}

// printsLines matches a sed script that only prints lines, like 10,20p.
var printsLines = regexp.MustCompile(`^\d+(,\d+)?p(;\d+(,\d+)?p)*$`)

// findActions are find's options that run a program or write a file.
var findActions = map[string]bool{
	"-exec": true, "-execdir": true, "-ok": true, "-okdir": true, "-delete": true, "-rm": true,
	"-fprint": true, "-fprint0": true, "-fprintf": true, "-fls": true, "-files0-from": true,
}

// readsBeyond reports whether an option makes one of the fileReaders read files outside the
// folders it is given, behind links or named in a list. A long option may be cut short, as in
// --files0 for --files0-from.
func readsBeyond(program, option string) bool {
	long, letter := "", ""
	switch program {
	case "find":
		return option == "-L" || option == "-follow"
	case "ls":
		long, letter = "--de", "L"
	case "du":
		if strings.HasPrefix(option, "--f") {
			return true
		}
		long, letter = "--de", "L"
	case "wc":
		return strings.HasPrefix(option, "--f")
	case "diff":
		long, letter = "--rec", "r"
	default:
		return false
	}
	if strings.HasPrefix(option, "--") {
		return strings.HasPrefix(option, long)
	}
	return strings.HasPrefix(option, "-") && strings.Contains(option, letter)
}

// shellSpecial are characters that keep Claude Code from reading a plain command as
// harmless, even inside quotes.
const shellSpecial = "<>()$`|{}&;\n\r"

// runsUnasked reports whether Claude Code would run a command line without asking: every part
// only reads inside root, the project folder, or is one that covered accepts. cwd is the
// folder it runs in. It errs toward false.
func runsUnasked(cmd, cwd, root string, covered func(part) bool) bool {
	parts, ok := parseParts(cmd)
	if !ok {
		return false
	}
	at, ok := placeOf(parts, cwd, root)
	if !ok {
		return false
	}
	for _, p := range parts {
		if !readOnly(p, at) && (covered == nil || !covered(p)) {
			return false
		}
	}
	return true
}

// plainLine matches a command that every shell reads the same way: no quotes, escapes, or
// operators.
var plainLine = regexp.MustCompile(`^[A-Za-z0-9 _./:=+-]*$`)

// place is where the parts of a command line run.
type place struct {
	root string   // the project folder
	dirs []string // the folders a part may run in: the current one, and where a cd leads
}

// placeOf works out where the parts run. ok is false when that isn't plainly inside root, or
// when Claude Code would ask because of how the parts combine: more than one cd, or git in a
// folder other than cwd or in something other than an ordinary repository, since git runs the
// hooks and config of the repository it finds.
func placeOf(parts []part, cwd, root string) (at place, ok bool) {
	at = place{root: root, dirs: []string{cwd}}
	if !within(cwd, root) {
		return at, false
	}
	git := false
	for _, p := range parts {
		words := p.words
		for next := unwrap(words); len(next) < len(words); next = unwrap(words) {
			words = next
		}
		if len(words) == 0 {
			continue
		}
		switch registry.ProgramName(words[0].text) {
		case "cd", "pushd", "popd":
			if len(at.dirs) > 1 || len(words) != 2 {
				return at, false
			}
			dir := resolve(cwd, words[1].text)
			if !within(dir, root) {
				return at, false
			}
			at.dirs = append(at.dirs, dir)
		case "git", "gh":
			git = true
		}
	}
	moved := !samePath(at.dirs[len(at.dirs)-1], cwd)
	return at, !git || (!moved && ordinaryRepo(cwd))
}

// readOnly reports whether one simple command only reads files inside the project.
func readOnly(p part, at place) bool {
	if !p.simple {
		return false
	}
	if len(p.words) == 0 {
		return true
	}
	first, args := p.words[0], p.words[1:]
	if first.glob || first.raw != first.text {
		return false
	}
	switch name := first.text; {
	case name == "echo":
		for _, a := range args {
			if strings.ContainsAny(a.raw, "$`<>\\#!") {
				return false
			}
		}
		return true
	case name == "pwd" || name == "true" || name == "false":
		return len(args) == 0
	case name == "cd":
		// placeOf has checked the folder. An option on its own, as in cd -P, means the home
		// folder.
		return len(args) == 1 && !strings.HasPrefix(args[0].text, "-") && !args[0].glob && !args[0].tilde && !climbs(args[0].text)
	case name == "sed":
		if len(args) < 2 || args[0].text != "-n" || !printsLines.MatchString(args[1].text) {
			return false
		}
		for _, a := range args[2:] {
			// sed takes options after the files too, and -i would write them.
			if a.glob || strings.HasPrefix(a.text, "-") || strings.ContainsAny(a.raw, shellSpecial) || !at.holds(a) {
				return false
			}
		}
		return true
	case fileReaders[name]:
		for _, a := range args {
			special := strings.ContainsAny(a.raw, shellSpecial)
			if name == "find" {
				if a.glob || findActions[a.text] {
					return false
				}
				special = special && a.raw != `\(` && a.raw != `\)`
			}
			if special || !at.holds(a) || readsBeyond(name, a.text) {
				return false
			}
		}
		return true
	}
	return listedRead(p.words, at)
}

// listedRead checks a command against readers.
func listedRead(words []word, at place) bool {
	var r reader
	n := min(3, len(words))
	for ; n > 0; n-- {
		names := make([]string, n)
		for i := range names {
			names[i] = words[i].text
		}
		var ok bool
		if r, ok = readers[strings.Join(names, " ")]; ok {
			break
		}
	}
	if n == 0 {
		return false
	}
	prog, args := words[0].text, words[n:]
	greps := prog == "rg" || strings.HasSuffix(prog, "grep")
	for _, a := range args {
		// The shell could expand an unquoted glob to a file name that reads as an option.
		if a.glob && (prog == "rg" || !greps) {
			return false
		}
		if strings.ContainsAny(a.text, "$`\n\r") ||
			(strings.Contains(a.text, "{") && (strings.Contains(a.text, ",") || strings.Contains(a.text, ".."))) {
			return false
		}
		if (prog == "gh" && !plainGhArg(a.text)) || (prog == "docker" && strings.ContainsAny(a.raw, shellSpecial)) {
			return false
		}
	}
	operands, patternOption, ok := splitOptions(args, r.options, prog)
	if !ok || (len(operands) > 0 && !r.operands) {
		return false
	}
	switch {
	case greps, prog == "git" && words[1].text == "grep":
		// The pattern is text, not a path.
		if !patternOption && len(operands) > 0 {
			operands = operands[1:]
		}
	case prog == "git" && (words[1].text == "branch" || words[1].text == "tag"):
		// A name creates a branch or tag unless the command is a listing.
		if len(operands) > 0 && args[0].text != "-l" && args[0].text != "--list" {
			return false
		}
	case prog != "git":
		return true // the operands of gh and docker are items, not files
	}
	for _, o := range operands {
		if strings.HasPrefix(o.text, ":") {
			// To git, :/ is the top of the repository, and :!name leaves name out.
			o.text = strings.TrimLeft(o.text, ":!^")
			if strings.HasPrefix(o.text, "(") {
				return false
			}
		}
		if !at.holds(o) {
			return false
		}
	}
	return true
}

// splitOptions checks a command's options against the accepted ones and returns the other
// words. patternOption says whether -e or --regexp gave a pattern. ok is false for an option
// that is not accepted.
func splitOptions(args []word, accepted, prog string) (operands []word, patternOption, ok bool) {
	for i := 0; i < len(args); i++ {
		t := args[i].text
		if t == "--" {
			return append(operands, args[i+1:]...), patternOption, true
		}
		if t == "-" || !strings.HasPrefix(t, "-") {
			operands = append(operands, args[i])
			continue
		}
		name, value, attached := strings.Cut(t, "=")
		known, takes := findOption(accepted, name)
		switch {
		case takes == "[=]" && !attached:
		case takes != "":
			if !attached {
				i++
				if i == len(args) || strings.HasPrefix(args[i].text, "-") {
					return nil, false, false
				}
				value = args[i].text
			}
			if ((name == "--format" || name == "--pretty") && !plainFormat(value)) ||
				(name == "--sort" && strings.Contains(value, "signature")) { // runs gpg
				return nil, false, false
			}
			patternOption = patternOption || name == "-e" || name == "--regexp"
		case attached:
			return nil, false, false
		case known, prog == "git" && isNumber(t[1:]): // git log -20
		case strings.HasPrefix(t, "--") || !optionCluster(t, accepted, prog):
			return nil, false, false
		}
	}
	return operands, patternOption, true
}

// optionCluster accepts short options joined in one word, like -rn, and for the grep
// programs a number stuck to its option, like -A5.
func optionCluster(t, accepted, prog string) bool {
	if _, takes := findOption(accepted, t[:2]); takes != "" {
		return prog != "git" && prog != "gh" && prog != "docker" && t[:2] != "-e" && isNumber(t[2:])
	}
	for _, c := range t[1:] {
		if known, takes := findOption(accepted, "-"+string(c)); !known || takes != "" {
			return false
		}
	}
	return true
}

// findOption looks name up among the accepted options. takes is the = or [=] behind it.
func findOption(accepted, name string) (known bool, takes string) {
	for _, o := range strings.Fields(accepted) {
		if rest, ok := strings.CutPrefix(o, name); ok && (rest == "" || rest == "=" || rest == "[=]") {
			return true, rest
		}
	}
	return false, ""
}

func isNumber(s string) bool {
	return s != "" && strings.Trim(s, "0123456789") == ""
}

// plainFormat accepts git's built-in log formats and % templates. A template that asks for a
// signature runs gpg, and any other name may be an alias from git's config.
func plainFormat(f string) bool {
	switch f {
	case "oneline", "short", "medium", "full", "fuller":
		return true
	}
	for _, sig := range []string{"%G", "%-G", "%+G", "% G", "signature"} {
		if strings.Contains(f, sig) {
			return false
		}
	}
	return strings.Contains(f, "%")
}

// plainGhArg refuses an argument that could send gh to another host: a URL, an address with
// @, or HOST/OWNER/REPO.
func plainGhArg(t string) bool {
	if strings.HasPrefix(t, "-") {
		_, t, _ = strings.Cut(t, "=")
	}
	return !strings.Contains(t, "@") && strings.Count(t, "/") < 2
}

// ordinaryRepo reports whether git run in dir would use a normal repository: a .git folder,
// or a worktree that its repository links back to.
func ordinaryRepo(dir string) bool {
	hasHead := func(dir string) bool {
		_, err := os.Lstat(filepath.Join(dir, "HEAD")) // git accepts a link that leads nowhere
		return err == nil
	}
	for {
		if hasHead(dir) {
			return false // laid out like a repository itself
		}
		dotGit := filepath.Join(dir, ".git")
		if info, err := os.Lstat(dotGit); err == nil {
			if info.IsDir() {
				return hasHead(dotGit) // git passes over an empty one
			}
			return linkedWorktree(dotGit)
		}
		up := filepath.Dir(dir)
		if up == dir {
			return true // no repository, so git can only say that
		}
		dir = up
	}
}

// linkedWorktree reports whether a .git file belongs to a worktree made by git worktree add.
// The repository records the worktree's full path, which a copied or unpacked folder can't
// have known.
func linkedWorktree(dotGit string) bool {
	data := worktreeData(dotGit)
	if data == "" {
		return false
	}
	back, ok := util.ReadFileIfExists(filepath.Join(data, "gitdir"))
	return ok && samePath(strings.TrimSpace(back), dotGit)
}

// worktreeData returns the folder a worktree's .git file points to, such as
// /repo/.git/worktrees/name, or "" when dotGit isn't one. A path on another computer is
// refused, since only looking at it would already connect there.
func worktreeData(dotGit string) string {
	content, _ := util.ReadFileIfExists(dotGit)
	target, ok := strings.CutPrefix(strings.TrimSpace(content), "gitdir: ")
	if !ok || isShare(target) {
		return ""
	}
	target = resolve(filepath.Dir(dotGit), target)
	if filepath.Base(filepath.Dir(target)) != "worktrees" {
		return ""
	}
	return target
}

// holds reports whether a word names nothing outside the project, whichever of its folders
// the command runs in.
func (at place) holds(w word) bool {
	s := w.text
	if w.tilde {
		return false
	}
	if strings.HasPrefix(s, "-") {
		_, value, ok := strings.Cut(s, "=")
		if !ok {
			// A path stuck to a short option, like -f/etc/passwd, is not worth telling apart.
			return !strings.ContainsAny(s, `/\`)
		}
		s = value
	}
	if climbs(s) || (w.glob && globsParent(s)) {
		return false
	}
	for _, dir := range at.dirs {
		if !within(resolve(dir, s), at.root) {
			return false
		}
	}
	return true
}

// climbs reports whether a path goes up again after naming a folder, as in a/../b. When that
// folder is a link, the path leads elsewhere than it says.
func climbs(p string) bool {
	named := false
	for _, step := range strings.FieldsFunc(p, func(r rune) bool { return r == '/' || r == '\\' }) {
		if step == ".." && named {
			return true
		}
		named = named || (step != "." && step != "..")
	}
	return false
}

// globsParent reports whether a glob may expand to .., as .* does in bash before 5.2.
func globsParent(p string) bool {
	for _, step := range strings.Split(p, "/") {
		if strings.HasPrefix(step, ".") && step != ".." && wildcard(onlyStars(step), "..", true) {
			return true
		}
	}
	return false
}

// within reports whether path p is root or inside it, with no link on the way that could lead
// out of it.
func within(p, root string) bool {
	if p == "" || root == "" || isShare(p) {
		return false
	}
	var steps []string
	for p = slashPath(p); !samePath(p, root); p = path.Dir(p) {
		if p == path.Dir(p) {
			return false
		}
		steps = append(steps, p)
	}
	for _, step := range steps {
		if info, err := os.Lstat(step); err == nil && info.Mode()&(fs.ModeSymlink|fs.ModeIrregular) != 0 {
			return false // ModeIrregular is a junction on Windows
		}
	}
	return true
}

// isAbs reports whether p is an absolute path on any system, or tied to a Windows drive.
func isAbs(p string) bool {
	return strings.HasPrefix(p, "/") || strings.HasPrefix(p, `\`) || hasDrive(p)
}

func hasDrive(p string) bool {
	return len(p) >= 2 && p[1] == ':' && (p[0]|0x20) >= 'a' && (p[0]|0x20) <= 'z'
}

func resolve(dir, p string) string {
	if isAbs(p) {
		return p
	}
	return dir + "/" + p
}

// isShare reports whether p may be a Windows network path, like //server/share.
func isShare(p string) bool {
	return len(p) > 1 && (p[0] == '/' || p[0] == '\\') && (p[1] == '/' || p[1] == '\\')
}

func samePath(a, b string) bool {
	a, b = slashPath(a), slashPath(b)
	return a == b || (runtime.GOOS == "windows" && strings.EqualFold(a, b))
}

// slashPath puts a path in its shortest form, with / as the separator.
func slashPath(p string) string {
	p = nativePath(p)
	if runtime.GOOS == "windows" {
		p = strings.ReplaceAll(p, `\`, "/")
	}
	return path.Clean(p)
}

// nativePath turns Git Bash's /c/dir into c:/dir on Windows.
func nativePath(p string) string {
	if runtime.GOOS == "windows" && len(p) >= 2 && p[0] == '/' && hasDrive(p[1:2]+":") && (len(p) == 2 || p[2] == '/') {
		return p[1:2] + ":/" + strings.TrimPrefix(p[2:], "/")
	}
	return p
}
