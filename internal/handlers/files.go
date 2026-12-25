package handlers

import (
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/Kevalgor12/tok-proxy/internal/config"
	"github.com/Kevalgor12/tok-proxy/internal/filter"
	"github.com/Kevalgor12/tok-proxy/internal/run"
	"github.com/Kevalgor12/tok-proxy/internal/util"
)

func since(t time.Time) int { return int(time.Since(t).Milliseconds()) }

func positionals(args []string) (names []string) {
	for _, a := range args {
		if !strings.HasPrefix(a, "-") {
			names = append(names, a)
		}
	}
	return names
}

// ---- cat / smart / json ----------------------------------------------------

// eachFile shows every file that args name the way show does.
func eachFile(command string, args []string, show func(name, content string) string) Result {
	start := time.Now()
	res := Result{CmdType: command}
	files := positionals(args)
	if len(files) == 0 {
		res.Exit = 2
		files = nil
		res.Filtered = "usage: tok " + command + " <file>..."
	}
	var shown, raw []string
	for _, name := range files {
		content, ok := util.ReadFileIfExists(name)
		switch {
		case !ok:
			res.Exit = 1
			shown, raw = append(shown, "cannot read: "+name), append(raw, "cannot read: "+name)
			continue
		case content == "":
			shown = append(shown, "(empty file)")
		default:
			shown = append(shown, strings.TrimRight(show(name, content), "\n"))
		}
		if len(files) > 1 {
			shown[len(shown)-1] = "==> " + name + " <==\n" + shown[len(shown)-1]
		}
		raw = append(raw, content)
	}
	if len(shown) > 0 {
		res.Filtered, res.Raw = strings.Join(shown, "\n"), strings.Join(raw, "\n")
	}
	res.ExecMs = since(start)
	return res
}

func HandleCat(args []string, ultra bool, cfg config.Config) Result {
	level := pickLevel(args, cfg.Filters.Cat.DefaultLevel, ultra)
	return eachFile("cat", args, func(name, content string) string {
		shown := filter.FilterCode(content, filter.LangFromPath(name), level)
		if strings.TrimSpace(shown) == "" {
			shown = content // it has nothing but comments
		}
		return util.Truncate(shown, cfg.Filters.Cat.MaxLines)
	})
}

func pickLevel(args []string, def config.FilterLevel, ultra bool) config.FilterLevel {
	switch {
	case ultra, slices.Contains(args, "--aggressive"):
		return config.FilterAggressive
	case slices.Contains(args, "--minimal"):
		return config.FilterMinimal
	case slices.Contains(args, "--none"):
		return config.FilterNone
	default:
		return def
	}
}

func HandleSmart(args []string) Result {
	return eachFile("smart", args, func(name, content string) string {
		return filter.SmartSummary(content, filter.LangFromPath(name))
	})
}

// HandleJson shows the structure of JSON files, never their values.
func HandleJson(args []string) Result {
	bad := false
	res := eachFile("json", args, func(name, content string) string {
		var parsed any
		if err := util.DecodeJSON([]byte(content), &parsed); err != nil {
			bad = true
			return "invalid JSON: " + name
		}
		return jsonStringify(filter.ExtractStructure(parsed))
	})
	if bad {
		res.Exit = 1
	}
	res.Private = true
	return res
}

// ---- find ------------------------------------------------------------------

func HandleFind(args []string, ultra bool) Result {
	start := time.Now()
	var lines []string
	var raw string
	exit := 0

	switch {
	case unixFind():
		r := execute("find", args)
		raw = combined(r)
		exit = r.ExitCode
		for _, l := range strings.Split(util.StripAnsi(raw), "\n") {
			if strings.TrimSpace(l) != "" {
				lines = append(lines, l)
			}
		}
	default:
		dir, pattern, ok := parseFindArgs(args)
		if !ok {
			// A listing that ignored -type, -maxdepth or -mtime would be wrong, so say so.
			msg := "tok: no Unix find on PATH (Windows' own find.exe searches text). tok's built-in search takes " +
				"only one folder and -name or -iname with * and ?; for anything else, run find from Git Bash."
			return Result{Filtered: msg, Exit: 2, Raw: msg, CmdType: "find", ExecMs: since(start)}
		}
		if lines = walkFiles(dir, pattern); lines == nil {
			if _, err := os.Stat(dir); err != nil {
				lines, exit = []string{fmt.Sprintf("find: '%s': No such file or directory", dir)}, 1
			}
		}
		raw = strings.Join(lines, "\n")
	}

	var filtered string
	switch {
	case exit != 0:
		filtered = firstNonEmpty(util.FocusLines(strings.Join(lines, "\n"), failureLines), fmt.Sprintf("failed (exit %d)", exit))
	case ultra:
		filtered = fmt.Sprintf("%d files", len(lines))
	case len(lines) > 50:
		filtered = fmt.Sprintf("%d files found\n%s\n[+%d more]", len(lines), strings.Join(limit(lines, 50), "\n"), len(lines)-50)
	case len(lines) == 0:
		filtered = "0 files"
	default:
		filtered = strings.Join(lines, "\n")
	}
	return Result{Filtered: filtered, Exit: exit, Raw: raw, CmdType: "find", ExecMs: since(start)}
}

// unixFind reports whether a Unix find will run: always off Windows, and on Windows when
// the find on PATH is not Windows' own find.exe, a text search with other arguments. Git
// Bash puts Git's Unix find first.
func unixFind() bool {
	if len(run.Launcher("find")) > 0 {
		return true // a find named by its path
	}
	p, err := exec.LookPath("find")
	if err != nil {
		return false
	}
	if runtime.GOOS != "windows" {
		return true
	}
	dir := strings.ToLower(filepath.Dir(p))
	return !strings.HasSuffix(dir, `\system32`) && !strings.HasSuffix(dir, `\syswow64`)
}

// parseFindArgs reads the arguments that tok's own search knows. It isn't ok with any other.
func parseFindArgs(args []string) (dir string, pattern *regexp.Regexp, ok bool) {
	dir = "."
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case (a == "-name" || a == "-iname") && pattern == nil && i+1 < len(args) && !strings.ContainsAny(args[i+1], `[]\`):
			i++
			pattern = globToRegex(args[i], a == "-iname")
		case i == 0 && !strings.HasPrefix(a, "-") && a != "!" && a != "(":
			dir = a
		default:
			return "", nil, false
		}
	}
	return dir, pattern, true
}

func globToRegex(glob string, ci bool) *regexp.Regexp {
	var b strings.Builder
	b.WriteString("^")
	for _, ch := range glob {
		switch {
		case ch == '*':
			b.WriteString(".*")
		case ch == '?':
			b.WriteString(".")
		case strings.ContainsRune(`.+^${}()|[]\`, ch):
			b.WriteByte('\\')
			b.WriteRune(ch)
		default:
			b.WriteRune(ch)
		}
	}
	b.WriteString("$")
	flags := ""
	if ci {
		flags = "(?i)"
	}
	re, err := regexp.Compile(flags + b.String())
	if err != nil {
		return nil
	}
	return re
}

// walkFiles lists the files and folders below dir, and dir itself, whose name fits pattern.
func walkFiles(dir string, pattern *regexp.Regexp) []string {
	var results []string
	_ = filepath.WalkDir(dir, func(full string, e fs.DirEntry, err error) error {
		if e != nil && (pattern == nil || pattern.MatchString(e.Name())) {
			results = append(results, findPath(dir, full))
		}
		if err != nil && e != nil && e.IsDir() {
			return fs.SkipDir
		}
		return nil
	})
	return results
}

// findPath prints a path the way find does: the folder as given, then the rest with
// forward slashes, so it can be pasted into a shell command.
func findPath(dir, full string) string {
	rel, err := filepath.Rel(dir, full)
	if err != nil {
		return filepath.ToSlash(full)
	}
	if rel == "." {
		return filepath.ToSlash(dir)
	}
	return strings.TrimSuffix(filepath.ToSlash(dir), "/") + "/" + filepath.ToSlash(rel)
}

// ---- diff ------------------------------------------------------------------

func HandleDiff(args []string, ultra bool, cfg config.Config) Result {
	r := execute("diff", args)
	raw := combined(r)
	var filtered string
	switch {
	case r.ExitCode == 0 && strings.TrimSpace(raw) == "":
		filtered = "no differences"
	case r.ExitCode > 1:
		filtered = util.FocusLines(strings.TrimSpace(util.StripAnsi(raw)), cfg.Filters.MaxOutputLines)
	default:
		// Unified output (-u) is compacted like git diff; other formats pass through, capped.
		if filtered = compactPatch(r.Stdout, cfg.Filters.Git.DiffMaxLines, contextLines(args)); filtered == "" {
			filtered = util.HeadTail(strings.TrimRight(util.StripAnsi(raw), "\n"), cfg.Filters.MaxOutputLines, cfg.Filters.MaxOutputLines/3)
		}
	}
	return Result{Filtered: filtered, Exit: r.ExitCode, Raw: raw, CmdType: "diff", ExecMs: r.ExecMs}
}
