package handlers

import (
	"encoding/json"
	"fmt"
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

func firstPositional(args []string, def string) string {
	for _, a := range args {
		if !strings.HasPrefix(a, "-") {
			return a
		}
	}
	return def
}

// ---- cat / smart / json ----------------------------------------------------

func HandleCat(args []string, ultra bool, cfg config.Config) Result {
	file := firstPositional(args, "")
	start := time.Now()
	if file == "" {
		return Result{Filtered: "usage: tok cat <file>", Exit: 2, CmdType: "cat", ExecMs: since(start)}
	}
	raw, ok := util.ReadFileIfExists(file)
	if !ok || raw == "" {
		return Result{Filtered: "cannot read: " + file, Exit: 1, CmdType: "cat", ExecMs: since(start)}
	}
	level := pickLevel(args, cfg.Filters.Cat.DefaultLevel, ultra)
	filtered := util.Truncate(filter.FilterCode(raw, filter.LangFromPath(file), level), cfg.Filters.Cat.MaxLines)
	return Result{Filtered: filtered, Exit: 0, Raw: raw, CmdType: "cat", ExecMs: since(start)}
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

func HandleSmart(args []string, _ bool) Result {
	file := firstPositional(args, "")
	start := time.Now()
	if file == "" {
		return Result{Filtered: "usage: tok smart <file>", Exit: 2, CmdType: "smart", ExecMs: since(start)}
	}
	raw, ok := util.ReadFileIfExists(file)
	if !ok || raw == "" {
		return Result{Filtered: "cannot read: " + file, Exit: 1, CmdType: "smart", ExecMs: since(start)}
	}
	return Result{Filtered: filter.SmartSummary(raw, filter.LangFromPath(file)), Exit: 0, Raw: raw, CmdType: "smart", ExecMs: since(start)}
}

func HandleJson(args []string, _ bool) Result {
	file := firstPositional(args, "")
	start := time.Now()
	if file == "" {
		return Result{Filtered: "usage: tok json <file>", Exit: 2, CmdType: "json", ExecMs: since(start)}
	}
	raw, ok := util.ReadFileIfExists(file)
	if !ok || raw == "" {
		return Result{Filtered: "cannot read: " + file, Exit: 1, CmdType: "json", ExecMs: since(start)}
	}
	var parsed any
	if json.Unmarshal([]byte(raw), &parsed) != nil {
		return Result{Filtered: "invalid JSON: " + file, Exit: 1, Raw: raw, Private: true, CmdType: "json", ExecMs: since(start)}
	}
	b, err := json.MarshalIndent(filter.ExtractStructure(parsed), "", "  ")
	if err != nil {
		return Result{Filtered: "invalid JSON: " + file, Exit: 1, Raw: raw, Private: true, CmdType: "json", ExecMs: since(start)}
	}
	return Result{Filtered: string(b), Exit: 0, Raw: raw, Private: true, CmdType: "json", ExecMs: since(start)}
}

func fileExists(p string) bool { _, err := os.Stat(p); return err == nil }

// ---- find ------------------------------------------------------------------

func HandleFind(args []string, ultra bool) Result {
	start := time.Now()
	var lines []string
	var raw string
	exit := 0

	switch {
	case unixFind():
		r := run.Run("find", args)
		raw = combined(r)
		exit = r.ExitCode
		for _, l := range strings.Split(util.StripAnsi(raw), "\n") {
			if strings.TrimSpace(l) != "" {
				lines = append(lines, l)
			}
		}
	case hasUnsupportedFindArg(args):
		// A listing that ignored -type, -maxdepth or -mtime would be wrong, so say so.
		msg := "tok: no Unix find on PATH (Windows' own find.exe searches text). tok's built-in search " +
			"takes only a folder and -name or -iname; for other options, run find from Git Bash."
		return Result{Filtered: msg, Exit: 2, Raw: msg, CmdType: "find", ExecMs: since(start)}
	default:
		dir, pattern := parseFindArgs(args)
		lines = walkFiles(dir, pattern)
		raw = strings.Join(lines, "\n")
	}

	var filtered string
	switch {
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

func hasUnsupportedFindArg(args []string) bool {
	supported := map[string]bool{"-name": true, "-iname": true}
	for _, a := range args {
		if strings.HasPrefix(a, "-") && !supported[a] {
			return true
		}
	}
	return false
}

func parseFindArgs(args []string) (string, *regexp.Regexp) {
	dir := "."
	var pattern *regexp.Regexp
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "-name" || a == "-iname":
			glob := ""
			if i+1 < len(args) {
				i++
				glob = args[i]
			}
			pattern = globToRegex(glob, a == "-iname")
		case !strings.HasPrefix(a, "-") && i == 0:
			dir = a
		}
	}
	return dir, pattern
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

func walkFiles(dir string, pattern *regexp.Regexp) []string {
	var results []string
	queue := []string{dir}
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		entries, err := os.ReadDir(cur)
		if err != nil {
			continue
		}
		for _, e := range entries {
			full := filepath.Join(cur, e.Name())
			switch {
			case e.IsDir():
				if e.Name() != "node_modules" && e.Name() != ".git" {
					queue = append(queue, full)
				}
			case e.Type().IsRegular():
				if pattern == nil || pattern.MatchString(e.Name()) {
					results = append(results, findPath(dir, full))
				}
			}
		}
	}
	return results
}

// findPath prints a path the way find does: the folder as given, then the rest with
// forward slashes, so it can be pasted into a shell command.
func findPath(dir, full string) string {
	rel, err := filepath.Rel(dir, full)
	if err != nil {
		return filepath.ToSlash(full)
	}
	return strings.TrimSuffix(filepath.ToSlash(dir), "/") + "/" + filepath.ToSlash(rel)
}

// ---- diff ------------------------------------------------------------------

func HandleDiff(args []string, ultra bool, cfg config.Config) Result {
	r := run.Run("diff", args)
	raw := combined(r)
	var filtered string
	switch {
	case r.ExitCode == 0 && strings.TrimSpace(raw) == "":
		filtered = "no differences"
	case r.ExitCode > 1:
		filtered = util.FocusLines(strings.TrimSpace(util.StripAnsi(raw)), cfg.Filters.MaxOutputLines)
	default:
		// Unified output (-u) is compacted like git diff; other formats pass through, capped.
		if filtered = compactPatch(r.Stdout, cfg.Filters.Git.DiffMaxLines); filtered == "" {
			filtered = util.HeadTail(strings.TrimRight(util.StripAnsi(raw), "\n"), cfg.Filters.MaxOutputLines, cfg.Filters.MaxOutputLines/3)
		}
	}
	return Result{Filtered: filtered, Exit: r.ExitCode, Raw: raw, CmdType: "diff", ExecMs: r.ExecMs}
}
