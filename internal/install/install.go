// Package install sets tok up in AI coding tools and takes it out again. Claude Code, Cursor,
// and Antigravity run a hook of tok before each shell command, which rewrites the command. The
// others get a rule that asks the assistant to use tok. Everything tok writes into a tool's
// files is listed in tools.go.
package install

import (
	"errors"
	"slices"
	"strings"

	"github.com/Kevalgor12/tok-proxy/internal/constants"
	"github.com/Kevalgor12/tok-proxy/internal/store"
	"github.com/Kevalgor12/tok-proxy/internal/util"
)

// InitOptions are the options of tok init.
type InitOptions struct {
	Tools     []string // the tools named, such as "claude"
	Enforce   bool     // give Cursor and Windsurf the hooks that block a command
	Uninstall bool
	Show      bool
}

// names reports whether the options name a tool.
func (o InitOptions) names(t tool) bool { return slices.Contains(o.Tools, t.flag) }

// all reports whether the options stand for every tool.
func (o InitOptions) all() bool { return len(o.Tools) == 0 }

// RunInit sets tok up in the tools named, or in every one it finds, or takes it out of them.
// It returns what it did and the exit code.
func RunInit(s *store.Store, opts InitOptions) (string, int) {
	if opts.Uninstall {
		return uninstall(opts)
	}
	var lines []string
	var modes []string
	failed := false
	add := func(tag, name, rest string) {
		lines = append(lines, "  "+util.Pad(tag, 5, false)+" "+util.Pad(name, 15, false)+" "+rest)
	}
	all := tools(opts.Enforce)
	for _, t := range all {
		if !opts.all() && !opts.names(t) {
			continue
		}
		// A tool that is named gets set up even when tok can't find it. When an option stands
		// for two tools, the one that is there is meant.
		wanted := t.found || !opts.all() && !slices.ContainsFunc(all, func(o tool) bool { return o.flag == t.flag && o.found })
		t.found = wanted
		before := t.status().Mode
		changed, err := t.install(wanted)
		mode := t.status().Mode
		switch {
		case err != nil:
			failed = true
			add("FAIL", t.name, strings.ReplaceAll(err.Error(), "\n", "\n"+strings.Repeat(" ", 24)))
		case !wanted:
			add("-", t.name, "not found")
		default:
			state := "installed"
			if !changed {
				state = "up to date"
			} else if before == mode {
				state = "updated"
			}
			add("OK", t.name, util.Pad(mode, 10, false)+" "+state)
			modes = append(modes, mode)
		}
	}
	lines = append(lines, "")
	for _, m := range [][2]string{
		{Automatic, "a hook runs the assistant's commands through tok."},
		{Guided, "a rule asks the assistant to use tok, so the savings depend on the assistant."},
		{Enforced, "a hook blocks a command that tok can shorten and asks for the tok form (experimental)."},
	} {
		if slices.Contains(modes, m[0]) {
			lines = append(lines, m[0]+": "+m[1])
		}
	}
	if failed {
		lines = append(lines, "", "tok left the files it names above as they are. Correct them, then run tok init again.")
		return strings.Join(lines, "\n"), 1
	}
	s.SetMeta("hook_version", constants.Version)
	lines = append(lines, "", "Restart your AI tools, then run tok doctor to check the setup.")
	return strings.Join(lines, "\n"), 0
}

// install puts tok into the files of a tool. What earlier versions left goes in any case, and
// nothing else happens to a tool that isn't wanted.
func (t tool) install(wanted bool) (changed bool, err error) {
	for _, p := range t.parts {
		e := p.drop
		switch {
		case p.set == nil:
		case !wanted || (p.off && p.shared):
			continue
		case !p.off:
			e = p.set
		}
		did, failed := p.apply(e)
		changed, err = changed || did, errors.Join(err, failed)
	}
	return changed, err
}

// uninstall takes tok out of the tools named, or of every one.
func uninstall(opts InitOptions) (string, int) {
	all := tools(false)
	var before []Status
	for _, t := range all {
		before = append(before, t.status())
	}
	var removed, failed, notes []string
	for _, t := range all {
		if !opts.all() && !opts.names(t) {
			continue
		}
		for _, p := range t.parts {
			if p.shared && !opts.all() {
				continue
			}
			switch did, err := p.apply(p.drop); {
			case err != nil:
				failed = append(failed, err.Error())
			case did && util.FileExists(p.path):
				removed = append(removed, p.path+" (only what tok had added)")
			case did:
				removed = append(removed, p.path)
			}
		}
	}
	for i, t := range all {
		after := t.status()
		switch {
		case opts.all():
		case !opts.names(t) && before[i].Mode != "" && after.Mode == "":
			notes = append(notes, t.name+" used the same hook, so tok no longer works there either.")
		case opts.names(t) && after.Mode != "":
			notes = append(notes, t.name+" also reads the hook in "+after.Path+", which is still there.",
				"To remove it from both: tok init --uninstall --claude")
		}
	}

	var lines []string
	list := func(title string, items []string) {
		if len(items) > 0 {
			lines = append(lines, title)
			for _, item := range slices.Compact(items) {
				lines = append(lines, "  - "+item)
			}
		}
	}
	list("Removed:", removed)
	list("Could not remove tok from:", failed)
	if len(lines) == 0 {
		lines = append(lines, "Nothing to uninstall.")
	}
	if len(notes) > 0 {
		lines = append(append(lines, ""), notes...)
	}
	if len(failed) > 0 {
		return strings.Join(lines, "\n"), 1
	}
	return strings.Join(lines, "\n"), 0
}
