package install

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"

	"github.com/Kevalgor12/tok-proxy/internal/util"
)

// How a tool uses tok.
const (
	Automatic = "automatic" // a hook rewrites the command
	Enforced  = "enforced"  // a hook blocks the command and names the tok form of it
	Guided    = "guided"    // a rule asks the assistant to use tok
)

// tool is an AI tool that tok can be set up in.
type tool struct {
	name  string
	flag  string // the option of tok init that picks it
	found bool   // whether it is on this computer
	parts []part
}

// part is a file that holds something of tok's.
type part struct {
	mode string // how the tool uses tok through it; empty for a file of earlier versions
	path string
	set  edit // puts tok in; nil for a file of earlier versions
	drop edit // takes it out again
	sign edit // takes out what makes the mode work, when drop takes out more than that
	// shared marks the settings of another tool, which keep tok when it is taken out of this one.
	shared bool
	// off is set for a part that init leaves out.
	off bool
}

// edit returns the new text of a file. An empty text stands for no file.
type edit func(text string) (string, error)

// tools returns every tool that tok knows. With enforce, Cursor and Windsurf get the hooks
// that block a command.
func tools(enforce bool) []tool {
	home, _ := os.UserHomeDir()
	at := func(path string) string { return filepath.Join(home, filepath.FromSlash(path)) }
	exists := func(patterns ...string) bool {
		return slices.ContainsFunc(patterns, func(pattern string) bool {
			found, _ := filepath.Glob(at(pattern))
			return len(found) > 0
		})
	}
	command := func(name string) bool {
		_, err := exec.LookPath(name)
		return err == nil
	}
	old := func(path string) part { return part{path: path, drop: text("")} }
	claudeHooks := func(dir string) part {
		return part{mode: Automatic, path: filepath.Join(dir, "settings.json"),
			set: asJSON(setClaudeHooks), drop: asJSON(dropClaudeHooks), sign: asJSON(dropRewriteHook)}
	}

	claude := util.ClaudeDir()
	// Cursor runs the hooks in Claude Code's settings and applies the command they return. A
	// hook of its own could only allow or block it.
	forCursor := claudeHooks(at(".claude"))
	forCursor.shared, forCursor.off = true, enforce

	code := []string{at(".config/Code/User"), at("Library/Application Support/Code/User")}
	if appData := os.Getenv("APPDATA"); appData != "" {
		code = append(code, filepath.Join(appData, "Code", "User"))
	}
	copilot := []part{{mode: Guided, path: at(".copilot/instructions/tok.instructions.md"),
		set: text("---\napplyTo: \"**\"\n---\n\n" + ruleText + "\n"), drop: text("")}}
	for _, dir := range code {
		copilot = append(copilot, old(filepath.Join(dir, "tok-awareness.md")))
	}

	return []tool{
		{"Claude Code", "claude", util.FileExists(claude), []part{
			claudeHooks(claude),
			old(filepath.Join(claude, "hooks", "tok-rewrite.sh")),
			old(filepath.Join(claude, "hooks", "tok-usage.sh")),
		}},
		{"Cursor", "cursor", exists(".cursor"), []part{
			forCursor,
			{mode: Enforced, path: at(".cursor/hooks.json"), set: asJSON(setCursorGuard), drop: asJSON(dropCursorHooks), off: !enforce},
			old(at(".cursor/hooks/tok-rewrite.sh")),
			old(at(".cursor/rules/tok.mdc")),
		}},
		{"Antigravity", "antigravity", exists(".antigravity", ".antigravity-ide", ".gemini/antigravity*") || command("antigravity"), []part{
			{mode: Automatic, path: at(".gemini/config/hooks.json"), set: asJSON(setAntigravityHook), drop: asJSON(dropAntigravityHook)},
			{path: at(".gemini/AGENTS.md"), drop: dropRule},
		}},
		{"Windsurf", "windsurf", exists(".codeium/windsurf"), []part{
			{mode: Enforced, path: at(".codeium/windsurf/hooks.json"), set: asJSON(setWindsurfGuard), drop: asJSON(dropWindsurfGuard), off: !enforce},
			{mode: Guided, path: at(".codeium/windsurf/memories/global_rules.md"), set: setRule, drop: dropRule},
			old(at(".codeium/windsurf/tok-awareness.md")),
		}},
		// The successor of Windsurf.
		{"Devin Desktop", "windsurf", exists(".devin"), []part{
			{mode: Guided, path: at(".devin/global_rules.md"), set: setRule, drop: dropRule},
		}},
		{"GitHub Copilot", "copilot", exists(".copilot") || slices.ContainsFunc(code, util.FileExists), copilot},
		// Antigravity keeps files in .gemini too, so that folder doesn't tell.
		{"Gemini CLI", "gemini", command("gemini"), []part{
			{mode: Guided, path: at(".gemini/GEMINI.md"), set: setRule, drop: dropRule},
			{path: at(".gemini/settings.json"), drop: asJSON(dropGeminiHook)},
			old(at(".gemini/tok-awareness.md")),
		}},
		{"Cline", "cline", exists(".cline", "Documents/Cline", ".*/extensions/saoudrizwan.claude-dev-*"), []part{
			{mode: Guided, path: at(".cline/rules/tok.md"), set: text(ruleText + "\n"), drop: text("")},
			old(at(".cline/tok-awareness.md")),
		}},
		{"Roo Code", "cline", exists(".roo", ".*/extensions/rooveterinaryinc.roo-cline-*"), []part{
			{mode: Guided, path: at(".roo/rules/tok.md"), set: text(ruleText + "\n"), drop: text("")},
		}},
	}
}

// text is the edit of a file that is tok's alone.
func text(s string) edit { return func(string) (string, error) { return s, nil } }

// Status is how tok is set up in a tool.
type Status struct {
	Tool, Flag string
	Found      bool   // whether the tool is on this computer
	Mode       string // empty when tok isn't set up
	Path       string // the file with tok's hook or rule
	Command    string // what the hook runs
	Err        error  // why tok can't tell
}

// Statuses returns the status of every tool.
func Statuses() (all []Status) {
	for _, t := range tools(false) {
		all = append(all, t.status())
	}
	return all
}

func (t tool) status() Status {
	s := Status{Tool: t.name, Flag: t.flag, Found: t.found}
	for _, p := range t.parts {
		if p.mode == "" || p.shared && !t.found {
			continue
		}
		out := p.sign
		if out == nil {
			out = p.drop
		}
		// tok is in the file when taking it out makes a difference.
		text, without, err := p.try(out)
		switch {
		case text == without && s.Mode == "":
			s.Err = errors.Join(s.Err, err)
		case text != without && (s.Mode == "" || p.mode == Enforced):
			s.Mode, s.Path, s.Command, s.Err = p.mode, p.path, "", nil
			if p.mode != Guided {
				s.Command = findCommand(text)
			}
		}
	}
	return s
}

// apply makes an edit and reports whether it changed the file.
func (p part) apply(e edit) (changed bool, err error) {
	before, after, err := p.try(e)
	switch {
	case err != nil || before == after:
		return false, err
	case after == "":
		err = os.Remove(p.path)
	default:
		err = util.ReplaceFile(p.path, []byte(after))
	}
	return err == nil, err
}

// try returns the text of the file, and what an edit would make of it.
func (p part) try(e edit) (before, after string, err error) {
	data, err := os.ReadFile(p.path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return "", "", err
	}
	before = string(data)
	if after, err = e(before); err != nil {
		return "", "", fmt.Errorf("%s: %w", p.path, err)
	}
	return before, after, nil
}
