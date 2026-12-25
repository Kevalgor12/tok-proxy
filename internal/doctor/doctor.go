// Package doctor implements tok's self-diagnostics: doctor (end-to-end health check),
// verify (per-tool hook status), and hook-test (exercise the rewrite decision logic).
package doctor

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"sort"
	"strings"

	"github.com/Kevalgor12/tok-proxy/internal/config"
	"github.com/Kevalgor12/tok-proxy/internal/constants"
	"github.com/Kevalgor12/tok-proxy/internal/hook"
	"github.com/Kevalgor12/tok-proxy/internal/install"
	"github.com/Kevalgor12/tok-proxy/internal/store"
	"github.com/Kevalgor12/tok-proxy/internal/util"
)

type check struct {
	level  string // ok | warn | fail
	label  string
	detail string
	fix    string
}

// RunDoctor checks everything tok needs: the program and PATH, its data and config, and its
// setup in every AI tool on this computer.
func RunDoctor(s *store.Store, cfg config.Config) string {
	var checks []check
	checks = append(checks, checkProgram())
	checks = append(checks, checkBash())
	checks = append(checks, checkTokOnPath()...)
	checks = append(checks, checkData(s))
	checks = append(checks, checkConfig(cfg))
	checks = append(checks, checkCache(s, cfg))
	if c, ok := checkHookDebug(); ok {
		checks = append(checks, c)
	}
	checks = append(checks, checkTools()...)

	fails, warns := 0, 0
	for _, c := range checks {
		switch c.level {
		case "fail":
			fails++
		case "warn":
			warns++
		}
	}

	lines := []string{"tok doctor - v" + constants.Version, strings.Repeat("═", 58)}
	for _, c := range checks {
		tag := "OK  "
		switch c.level {
		case "warn":
			tag = "WARN"
		case "fail":
			tag = "FAIL"
		}
		lines = append(lines, "  "+tag+"  "+c.label)
		if c.detail != "" {
			lines = append(lines, "        "+c.detail)
		}
		if c.fix != "" && c.level != "ok" {
			lines = append(lines, "        → fix: "+c.fix)
		}
	}
	lines = append(lines, "")
	if fails == 0 && warns == 0 {
		lines = append(lines, "All checks passed. tok is wired up and healthy.")
	} else {
		lines = append(lines, fmt.Sprintf("%d failing, %d %s. Address the items above.", fails, warns, plural(warns, "warning", "warnings")))
	}
	return strings.Join(lines, "\n")
}

func checkProgram() check {
	return check{"ok", "Program", util.SelfPath() + " (" + runtime.GOOS + "/" + runtime.GOARCH + ")", ""}
}

var bashVersionRe = regexp.MustCompile(`version\s+([\d.]+)`)

func checkBash() check {
	if out, err := exec.Command("bash", "--version").Output(); err == nil {
		v := "?"
		if m := bashVersionRe.FindStringSubmatch(string(out)); m != nil {
			v = m[1]
		}
		return check{"ok", "Bash shell", "bash " + v + " available", ""}
	}
	if runtime.GOOS == "windows" {
		for _, p := range []string{
			"C:/Program Files/Git/bin/bash.exe",
			"C:/Program Files/Git/usr/bin/bash.exe",
			"C:/Program Files (x86)/Git/bin/bash.exe",
			filepath.Join(home(), "AppData", "Local", "Programs", "Git", "bin", "bash.exe"),
		} {
			if util.FileExists(p) {
				return check{"ok", "Bash shell", "Git Bash at " + p + " (not on this shell's PATH, but Claude Code finds it)", ""}
			}
		}
	}
	return check{"warn", "Bash shell",
		"not found. The hooks usually run without it, but Claude Code on Windows may want Git Bash.",
		"install Git for Windows if the hooks don't run after a restart"}
}

var pathExtRe = regexp.MustCompile(`(?i)\.(cmd|exe|ps1|bat)$`)

func checkTokOnPath() []check {
	var out []byte
	var err error
	if runtime.GOOS == "windows" {
		out, err = exec.Command("where", "tok").Output()
	} else {
		out, err = exec.Command("which", "-a", "tok").Output()
	}
	if err != nil || strings.TrimSpace(string(out)) == "" {
		if slices.ContainsFunc(install.Statuses(), func(s install.Status) bool { return s.Mode == install.Guided }) {
			return []check{{"warn", "tok on PATH", "not on PATH, so the tools that follow tok's rule can't find it",
				"add tok's folder to your PATH and restart those tools"}}
		}
		return []check{{"ok", "tok on PATH",
			"not on PATH, which is fine for the hooks: they use its full path. Add its folder to PATH to run `tok` yourself.", ""}}
	}
	var found []string
	for _, l := range strings.Split(string(out), "\n") {
		if l = strings.TrimSpace(l); l != "" {
			found = append(found, l)
		}
	}
	checks := []check{{"ok", "tok on PATH", found[0], ""}}

	// Collapse the npm/nvm shim trio (tok/tok.cmd/tok.ps1) and symlink duplicates that
	// resolve to the same real file; only warn on genuinely distinct binaries.
	distinct := map[string]struct{}{}
	for _, f := range found {
		real := f
		if rp, e := filepath.EvalSymlinks(f); e == nil {
			real = rp
		}
		distinct[strings.ToLower(pathExtRe.ReplaceAllString(real, ""))] = struct{}{}
	}
	if len(distinct) > 1 {
		keys := make([]string, 0, len(distinct))
		for k := range distinct {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		checks = append(checks, check{"warn", "PATH collision",
			fmt.Sprintf("%d distinct \"tok\" binaries on PATH - the first one wins:\n        %s", len(distinct), strings.Join(keys, "\n        ")),
			"remove the shadowing binaries so the intended tok is invoked"})
	}
	return checks
}

func checkData(s *store.Store) check {
	c, err := s.RowCounts()
	if err != nil {
		return check{"fail", "Local data", "can't read it: " + err.Error(), "check that you may read the files in " + store.DataDir()}
	}
	return check{"ok", "Local data", fmt.Sprintf("%s, %d commands and %d usage rows", store.DataDir(), c.Commands, c.AIUsage), ""}
}

func checkConfig(cfg config.Config) check {
	if cfg.Err != nil {
		return check{"warn", "Config", cfg.Err.Error() + ". tok uses its default instead.", "correct that file, or delete it to get a new one"}
	}
	return check{"ok", "Config", fmt.Sprintf("%s, %d excluded commands", config.Path(), len(cfg.ExcludeCommands)), ""}
}

func checkCache(s *store.Store, cfg config.Config) check {
	if !cfg.Cache.Enabled {
		return check{"ok", "Output cache", "turned off in the config", ""}
	}
	st := s.CacheStats()
	return check{"ok", "Output cache", fmt.Sprintf("on, %d entries, %d repeats answered with a marker", st.Entries, st.Hits), ""}
}

// checkHookDebug warns while hook tracing is switched on: it writes a line to hook.log on
// every hook call, which is only meant for diagnosing a hook that seems not to fire.
func checkHookDebug() (check, bool) {
	flag := filepath.Join(util.DataDir(), "hook-debug")
	if !util.FileExists(flag) {
		return check{}, false
	}
	size := int64(0)
	for _, name := range []string{"hook.log", "hook.log.1"} {
		if info, err := os.Stat(filepath.Join(util.DataDir(), name)); err == nil {
			size += info.Size()
		}
	}
	return check{"warn", "Hook debug log", fmt.Sprintf("tracing is on: every hook call adds a line to hook.log (%s so far)", util.FormatBytes(int(size))),
		"delete " + flag + " to turn it off"}, true
}

// checkTools reports how tok is set up in each AI tool on this computer.
func checkTools() (checks []check) {
	for _, t := range install.Statuses() {
		fix := "tok init --" + t.Flag
		switch {
		case filepath.IsAbs(hook.Program(t.Command)) && !util.FileExists(hook.Program(t.Command)):
			checks = append(checks, check{"fail", t.Tool, "its hook runs " + hook.Program(t.Command) + ", which isn't there", fix})
		case t.Mode != "":
			checks = append(checks, check{"ok", t.Tool, t.Mode + ", set up in " + tildify(t.Path), ""})
		case t.Err != nil:
			checks = append(checks, check{"fail", t.Tool, "unknown, since tok can't read its settings: " + t.Err.Error(), "correct that file"})
		case t.Found:
			checks = append(checks, check{"warn", t.Tool, "found, but tok is not set up in it", fix})
		}
		if t.Flag == "claude" && t.Mode != "" {
			checks = append(checks, checkClaudeHook(fix)...)
		}
	}
	if len(checks) == 0 {
		checks = []check{{"warn", "AI tools", "none found on this computer", "tok init with the name of your tool, such as tok init --claude"}}
	}
	return checks
}

func checkClaudeHook(fix string) (checks []check) {
	if found, err := hook.ReadRegistered(util.ClaudeDir()); err == nil && found.SessionStart == "" {
		checks = append(checks, check{"warn", "Claude Code session hook",
			"missing, so a cache marker can point at output from another session or from before a compaction", fix})
	}
	if pass, rewrite, reason := hook.ProbeClaudeHook(); pass {
		checks = append(checks, check{"ok", "Claude Code hook logic", `rewrites "git status" as "` + rewrite + `"`, ""})
	} else {
		checks = append(checks, check{"fail", "Claude Code hook logic", reason, "tok hook-test shows the details"})
	}
	if dir, err := os.Getwd(); err == nil {
		if err := hook.RulesError(dir); err != nil {
			checks = append(checks, check{"fail", "Permission rules",
				"unknown, so tok leaves every command here alone: " + err.Error(), "correct those settings, or ask your administrator"})
		}
	}
	return checks
}

func home() string {
	h, _ := os.UserHomeDir()
	return h
}

func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}
