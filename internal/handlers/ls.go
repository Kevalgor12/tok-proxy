package handlers

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/Kevalgor12/tok-proxy/internal/config"
	"github.com/Kevalgor12/tok-proxy/internal/run"
)

// ---- ls --------------------------------------------------------------------

// HandleLs runs the real ls and compacts what it prints: long-format rows shrink to the name
// (plus size for files), "." / ".." and the "total" line go away, recursive listings skip
// noise directories like node_modules, and a directory with more than maxEntries entries is
// cut with a by-type summary of the rest. Where no ls binary exists (a Windows shell without
// Git's tools on PATH) it lists the directory itself.
func HandleLs(args []string, ultra bool, cfg config.Config) Result {
	maxEntries := cfg.Filters.Ls.MaxEntries
	if maxEntries <= 0 {
		maxEntries = 60
	}
	if _, err := exec.LookPath("ls"); err != nil {
		start := time.Now()
		filtered, raw, exit := lsBuiltin(args, ultra, maxEntries)
		return Result{Filtered: filtered, Exit: exit, Raw: raw, CmdType: "ls", ExecMs: since(start)}
	}
	r := run.Run("ls", args)
	raw := combined(r)
	if strings.TrimSpace(r.Stdout) == "" {
		return finalize("", r, raw, "ls")
	}
	noise := map[string]bool{}
	for _, d := range cfg.NoiseDirectories {
		noise[d] = true
	}
	filtered := compactLs(r.Stdout, ultra, maxEntries, noise)
	if errText := strings.TrimSpace(r.Stderr); errText != "" {
		filtered += "\n" + errText
	}
	return Result{Filtered: filtered, Exit: r.ExitCode, Raw: raw, CmdType: "ls", ExecMs: r.ExecMs}
}

type lsEntry struct {
	name  string // display form: "dir/", "link -> target", or "file  1.2K"
	ext   string // grouping key for the summary of entries that don't fit
	isDir bool
}

type lsSection struct {
	header  string // "path:" for multi-target or recursive output
	entries []lsEntry
}

var (
	// perms, links, owner and/or group, size, date, name.
	lsLongRe  = regexp.MustCompile(`^([-dlcbpsD])[-rwxsStTlL]{9}\S*\s+\d+\s+(?:\S+\s+){1,2}(\S+)\s+(?:\w{3}\s+\d{1,2}\s+(?:\d{1,2}:\d{2}|\d{4})|\d{4}-\d{2}-\d{2}(?:\s+\d{2}:\d{2}(?::\d{2}\S*)?)?(?:\s+[+-]\d{4})?)\s+(.+)$`)
	lsTotalRe = regexp.MustCompile(`^total\s+\S+$`)
)

func compactLs(out string, ultra bool, maxEntries int, noise map[string]bool) string {
	var sections []lsSection
	cur := &lsSection{}
	flush := func() {
		if cur.header != "" || len(cur.entries) > 0 {
			sections = append(sections, *cur)
		}
		cur = &lsSection{}
	}
	atStart := true
	for _, line := range strings.Split(strings.ReplaceAll(out, "\r\n", "\n"), "\n") {
		trimmed := strings.TrimRight(line, " \t")
		switch {
		case trimmed == "":
			flush()
			atStart = true
			continue
		case atStart && strings.HasSuffix(trimmed, ":") && len(cur.entries) == 0:
			cur.header = trimmed
		case lsTotalRe.MatchString(trimmed):
		default:
			if e, ok := parseLsLine(trimmed); ok {
				cur.entries = append(cur.entries, e)
			}
		}
		atStart = false
	}
	flush()

	var blocks []string
	var skipped []string
	for _, sec := range sections {
		if sec.header != "" && underNoiseDir(strings.TrimSuffix(sec.header, ":"), noise) {
			skipped = append(skipped, strings.TrimSuffix(sec.header, ":"))
			continue
		}
		blocks = append(blocks, renderLsSection(sec, ultra, maxEntries))
	}
	if len(skipped) > 0 {
		blocks = append(blocks, fmt.Sprintf("[+%d more %s skipped: %s]", len(skipped), plural(len(skipped), "directory", "directories"), summarizeNoise(skipped, noise)))
	}
	sep := "\n\n"
	if ultra {
		sep = "\n"
	}
	return strings.Join(blocks, sep)
}

// parseLsLine turns one ls output line into an entry, compacting long-format rows.
func parseLsLine(line string) (lsEntry, bool) {
	if m := lsLongRe.FindStringSubmatch(line); m != nil {
		kind, size, name := m[1], m[2], m[3]
		if name == "." || name == ".." {
			return lsEntry{}, false
		}
		switch kind {
		case "d":
			return lsEntry{name: name + "/", ext: "dirs", isDir: true}, true
		case "l":
			return lsEntry{name: name, ext: extOf(strings.SplitN(name, " -> ", 2)[0])}, true
		default:
			return lsEntry{name: name + "  " + humanSize(size), ext: extOf(name)}, true
		}
	}
	name := strings.TrimSpace(line)
	if name == "." || name == ".." || name == "./" || name == "../" {
		return lsEntry{}, false
	}
	if strings.HasSuffix(name, "/") {
		return lsEntry{name: name, ext: "dirs", isDir: true}, true
	}
	return lsEntry{name: name, ext: extOf(name)}, true
}

func renderLsSection(sec lsSection, ultra bool, maxEntries int) string {
	shown := sec.entries
	var rest []lsEntry
	if len(shown) > maxEntries {
		shown, rest = sec.entries[:maxEntries], sec.entries[maxEntries:]
	}
	names := make([]string, len(shown))
	for i, e := range shown {
		names[i] = e.name
	}
	var lines []string
	if sec.header != "" {
		lines = append(lines, sec.header)
	}
	if ultra {
		lines = append(lines, strings.Join(names, "  "))
	} else {
		lines = append(lines, names...)
	}
	if len(rest) > 0 {
		lines = append(lines, fmt.Sprintf("[+%d more: %s]", len(rest), summarizeExts(rest)))
	}
	return strings.Join(lines, "\n")
}

// summarizeExts renders "12 .ts, 4 .json, 3 dirs" for the entries that did not fit.
func summarizeExts(entries []lsEntry) string {
	counts := map[string]int{}
	for _, e := range entries {
		counts[e.ext]++
	}
	keys := make([]string, 0, len(counts))
	for k := range counts {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool {
		if counts[keys[i]] != counts[keys[j]] {
			return counts[keys[i]] > counts[keys[j]]
		}
		return keys[i] < keys[j]
	})
	var parts []string
	for i, k := range keys {
		if i == 5 {
			n := 0
			for _, k2 := range keys[5:] {
				n += counts[k2]
			}
			parts = append(parts, fmt.Sprintf("%d other", n))
			break
		}
		parts = append(parts, fmt.Sprintf("%d %s", counts[k], k))
	}
	return strings.Join(parts, ", ")
}

func extOf(name string) string {
	if e := strings.ToLower(filepath.Ext(name)); e != "" && e != name {
		return e
	}
	return "no ext"
}

func underNoiseDir(path string, noise map[string]bool) bool {
	for _, part := range strings.FieldsFunc(path, func(r rune) bool { return r == '/' || r == '\\' }) {
		if noise[part] {
			return true
		}
	}
	return false
}

// summarizeNoise names the noise directories a recursive listing skipped, e.g. "node_modules, .git".
func summarizeNoise(paths []string, noise map[string]bool) string {
	seen := map[string]bool{}
	var names []string
	for _, p := range paths {
		for _, part := range strings.FieldsFunc(p, func(r rune) bool { return r == '/' || r == '\\' }) {
			if noise[part] && !seen[part] {
				seen[part] = true
				names = append(names, part)
				break
			}
		}
	}
	return strings.Join(names, ", ")
}

func humanSize(s string) string {
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil || n < 1024 {
		return s // already human-readable (ls -h), not a size, or small enough to keep exact
	}
	f := float64(n)
	for _, unit := range []string{"K", "M", "G", "T"} {
		f /= 1024
		if f < 1024 {
			v := strconv.FormatFloat(f, 'f', 1, 64)
			return strings.TrimSuffix(v, ".0") + unit
		}
	}
	return s
}

// lsBuiltin lists directories without an ls binary, honoring -a/-A (dotfiles) and -l (sizes).
// raw is the same listing without the entry cap, so savings only count what the cap removed.
func lsBuiltin(args []string, ultra bool, maxEntries int) (filtered, raw string, exit int) {
	showAll, long := false, false
	var targets []string
	for _, a := range args {
		switch {
		case a == "--all" || a == "--almost-all":
			showAll = true
		case strings.HasPrefix(a, "--"):
		case strings.HasPrefix(a, "-") && len(a) > 1:
			showAll = showAll || strings.ContainsAny(a[1:], "aA")
			long = long || strings.ContainsRune(a[1:], 'l')
		default:
			targets = append(targets, a)
		}
	}
	if len(targets) == 0 {
		targets = []string{"."}
	}

	var sections []lsSection
	var errs []string
	files := lsSection{}
	for _, t := range targets {
		info, err := os.Stat(t)
		if err != nil {
			errs = append(errs, fmt.Sprintf("ls: cannot access '%s': No such file or directory", t))
			exit = 2
			continue
		}
		if !info.IsDir() {
			files.entries = append(files.entries, builtinEntry(t, info, long))
			continue
		}
		dirEntries, err := os.ReadDir(t)
		if err != nil {
			errs = append(errs, fmt.Sprintf("ls: cannot open directory '%s': %v", t, err))
			exit = 2
			continue
		}
		sec := lsSection{}
		if len(targets) > 1 {
			sec.header = t + ":"
		}
		for _, de := range dirEntries {
			if !showAll && strings.HasPrefix(de.Name(), ".") {
				continue
			}
			info, err := de.Info()
			if err != nil {
				continue
			}
			sec.entries = append(sec.entries, builtinEntry(de.Name(), info, long))
		}
		sections = append(sections, sec)
	}
	if len(files.entries) > 0 {
		sections = append([]lsSection{files}, sections...)
	}

	render := func(limit int) string {
		var blocks []string
		for _, sec := range sections {
			blocks = append(blocks, renderLsSection(sec, ultra, limit))
		}
		blocks = append(blocks, errs...)
		return strings.Join(blocks, "\n\n")
	}
	return render(maxEntries), render(1 << 30), exit
}

func builtinEntry(name string, info os.FileInfo, long bool) lsEntry {
	switch {
	case info.IsDir():
		return lsEntry{name: name + "/", ext: "dirs", isDir: true}
	case long:
		return lsEntry{name: name + "  " + humanSize(strconv.FormatInt(info.Size(), 10)), ext: extOf(name)}
	default:
		return lsEntry{name: name, ext: extOf(name)}
	}
}

// ---- tree ------------------------------------------------------------------

// HandleTree prints a compact project overview: directories to a few levels deep, noise
// directories skipped, and folders with many files collapsed to a count. It is an explicit
// command (nothing rewrites to it), so it records no savings.
func HandleTree(args []string, ultra bool, cfg config.Config) Result {
	target := firstPositional(args, ".")
	start := time.Now()
	if info, err := os.Stat(target); err != nil || !info.IsDir() {
		msg := fmt.Sprintf("tree: '%s' is not a directory", target)
		return Result{Filtered: msg, Exit: 2, Raw: msg, CmdType: "tree", ExecMs: since(start)}
	}
	out := formatTree(target, ultra, cfg)
	return Result{Filtered: out, Exit: 0, Raw: out, CmdType: "tree", ExecMs: since(start)}
}

type treeNode struct {
	name      string
	isDir     bool
	fileCount int
	children  []*treeNode
}

func formatTree(dirPath string, ultra bool, cfg config.Config) string {
	noise := map[string]bool{}
	for _, d := range cfg.NoiseDirectories {
		noise[d] = true
	}
	maxDepth := cfg.Filters.Ls.MaxDepth
	totalFiles, totalDirs := 0, 0

	var walk func(p string, depth int) *treeNode
	walk = func(p string, depth int) *treeNode {
		name := filepath.Base(p)
		if name == "" {
			name = p
		}
		node := &treeNode{name: name, isDir: true}
		if depth > maxDepth {
			return node
		}
		entries, err := os.ReadDir(p)
		if err != nil {
			return node
		}
		var files, dirs []os.DirEntry
		for _, e := range entries {
			switch {
			case e.IsDir():
				if !noise[e.Name()] {
					dirs = append(dirs, e)
				}
			case e.Type().IsRegular():
				files = append(files, e)
			}
		}
		node.fileCount = len(files)
		totalFiles += len(files)
		for _, d := range dirs {
			totalDirs++
			node.children = append(node.children, walk(filepath.Join(p, d.Name()), depth+1))
		}
		if len(files) <= 5 {
			for _, f := range files {
				node.children = append(node.children, &treeNode{name: f.Name()})
			}
		}
		return node
	}
	root := walk(dirPath, 0)

	if ultra {
		var items []string
		extra := 0
		for _, c := range root.children {
			if c.isDir {
				if len(items) < 6 {
					items = append(items, fmt.Sprintf("%s/%d", c.name, c.fileCount))
				} else {
					extra++
				}
			} else if len(items) < 6 {
				items = append(items, c.name)
			}
		}
		if extra > 0 {
			items = append(items, fmt.Sprintf("[+%d dirs]", extra))
		}
		return strings.Join(items, " ")
	}

	rootName := root.name
	if rootName == "." {
		if abs, err := filepath.Abs(dirPath); err == nil {
			rootName = abs
		}
	}
	lines := []string{rootName + "/"}
	renderTree(root, "", &lines)
	lines = append(lines, "", fmt.Sprintf("Total: %d files in %d directories", totalFiles, totalDirs))
	return strings.Join(lines, "\n")
}

func renderTree(node *treeNode, prefix string, lines *[]string) {
	for i, child := range node.children {
		last := i == len(node.children)-1
		branch, nextPrefix := "├─", prefix+"│  "
		if last {
			branch, nextPrefix = "└─", prefix+"   "
		}
		switch {
		case child.isDir && child.fileCount > 5:
			*lines = append(*lines, fmt.Sprintf("%s%s %s/ (%d files)", prefix, branch, child.name, child.fileCount))
		case child.isDir:
			*lines = append(*lines, fmt.Sprintf("%s%s %s/", prefix, branch, child.name))
			renderTree(child, nextPrefix, lines)
		default:
			*lines = append(*lines, fmt.Sprintf("%s%s %s", prefix, branch, child.name))
		}
	}
}
