package doctor

import (
	"strings"

	"github.com/Kevalgor12/tok-proxy/internal/constants"
	"github.com/Kevalgor12/tok-proxy/internal/hook"
	"github.com/Kevalgor12/tok-proxy/internal/install"
	"github.com/Kevalgor12/tok-proxy/internal/store"
	"github.com/Kevalgor12/tok-proxy/internal/util"
)

// RunVerify lists how tok is set up in each tool, and whether an older version of tok did it.
func RunVerify(s *store.Store) string {
	lines := []string{"Hook status:"}
	add := func(tag, tool, rest string) {
		lines = append(lines, "  "+util.Pad(tag, 5, false)+" "+util.Pad(tool, 15, false)+" "+rest)
	}
	for _, t := range install.Statuses() {
		switch {
		case t.Mode != "":
			add("OK", t.Tool, util.Pad(t.Mode, 10, false)+" "+tildify(t.Path))
		case t.Err != nil:
			add("FAIL", t.Tool, "unknown: "+t.Err.Error())
		case t.Found:
			add("-", t.Tool, "not set up, run: tok init --"+t.Flag)
		default:
			add("-", t.Tool, "not found")
		}
		if t.Flag != "claude" || t.Mode == "" {
			continue
		}
		if found, err := hook.ReadRegistered(util.ClaudeDir()); err == nil && found.SessionStart == "" {
			add("", "", "WARN: session hook missing, run: tok init --claude")
		}
		if pass, _, reason := hook.ProbeClaudeHook(); pass {
			add("", "", "probe passed")
		} else {
			add("", "", "probe FAILED: "+reason+", run: tok hook-test")
		}
	}

	lines = append(lines, "")
	switch v, _ := s.GetMeta("hook_version"); v {
	case constants.Version:
		lines = append(lines, "Set up by this version of tok (v"+v+").")
	case "":
		lines = append(lines, "Not set up yet, run: tok init")
	default:
		lines = append(lines, "WARN: set up by tok v"+v+", and this is v"+constants.Version+". Run: tok init")
	}
	return strings.Join(lines, "\n")
}

// tildify shortens a path in the home folder.
func tildify(p string) string {
	if h := home(); h != "" && strings.HasPrefix(p, h) {
		return "~" + p[len(h):]
	}
	return p
}
