package analytics

import (
	"bytes"
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/Kevalgor12/tok-proxy/internal/config"
	"github.com/Kevalgor12/tok-proxy/internal/hook"
	"github.com/Kevalgor12/tok-proxy/internal/registry"
	"github.com/Kevalgor12/tok-proxy/internal/store"
	"github.com/Kevalgor12/tok-proxy/internal/transcript"
	"github.com/Kevalgor12/tok-proxy/internal/util"
)

// DiscoverArgs selects the window `tok discover` looks at.
type DiscoverArgs struct {
	Days int // 0 means the default, 7
}

// RunDiscover reads the Bash commands in recent Claude Code transcripts and reports how much
// output each kind of command produced, split by whether tok handles it. It prints totals by
// command type only and stores nothing: no command text leaves the transcripts.
func RunDiscover(s *store.Store, cfg config.Config, args DiscoverArgs) string {
	days := args.Days
	if days <= 0 {
		days = 7
	}
	scan := scanTranscripts(cfg.ClaudeCodeDataDir, util.FirstDay(days), cfg.ExcludeCommands)

	lines := []string{
		fmt.Sprintf("tok discover - Bash commands in Claude Code transcripts (last %d %s)", days, plural(days, "day", "days")),
		strings.Repeat("═", 58),
	}
	if scan.files == 0 {
		lines = append(lines, "No Claude Code transcripts from this period in "+cfg.ClaudeCodeDataDir)
	} else {
		lines = append(lines, discoverTranscriptReport(scan)...)
	}
	if low := barelyShortened(s, days); len(low) > 0 {
		lines = append(lines, "", "Run through tok but barely shortened (tok's own log):")
		lines = append(lines, low...)
	}
	return strings.Join(lines, "\n")
}

func discoverTranscriptReport(scan transcriptScan) []string {
	total := scan.handled
	for _, b := range scan.missed {
		total.add(b.runs, b.bytes)
	}
	lines := []string{
		fmt.Sprintf("Scanned %d %s: %s Bash commands, ~%s tokens of output.",
			scan.files, plural(scan.files, "transcript", "transcripts"), util.FormatNumber(total.runs), util.FormatNumber(util.BytesToTokens(total.bytes))),
		"",
		fmt.Sprintf("  Handled by tok    %s commands   ~%s tokens", util.Pad(util.FormatNumber(scan.handled.runs), 7, true), util.FormatNumber(util.BytesToTokens(scan.handled.bytes))),
		fmt.Sprintf("  Not handled       %s commands   ~%s tokens", util.Pad(util.FormatNumber(total.runs-scan.handled.runs), 7, true), util.FormatNumber(util.BytesToTokens(total.bytes-scan.handled.bytes))),
	}
	if found, err := hook.ReadRegistered(util.ClaudeDir()); err == nil && found.PreToolUse == "" {
		lines = append(lines, "", "tok is not set up in Claude Code, so none of these ran through it. Run: tok init --claude")
	}

	type row struct {
		key string
		b   bucket
	}
	var rows []row
	for k, b := range scan.missed {
		rows = append(rows, row{k, *b})
	}
	sort.Slice(rows, func(i, j int) bool {
		if rows[i].b.bytes != rows[j].b.bytes {
			return rows[i].b.bytes > rows[j].b.bytes
		}
		return rows[i].key < rows[j].key
	})
	if len(rows) == 0 {
		return lines
	}
	lines = append(lines, "", "Not handled, most output first:")
	for _, r := range head(rows, 15) {
		cmdType, verdict, _ := strings.Cut(r.key, "\x00")
		lines = append(lines, fmt.Sprintf("  %s %s runs  %s tokens  %s",
			util.Pad(cmdType, 22, false), util.Pad(util.FormatNumber(r.b.runs), 5, true),
			util.Pad("~"+util.FormatNumber(util.BytesToTokens(r.b.bytes)), 8, true), verdictText[verdict]))
	}
	lines = append(lines,
		"",
		"tok wraps a command only when it can keep the shell's behavior exact, so pipes into other",
		"programs, $(...), and redirects stay as they are. Servers and watchers are left alone on",
		"purpose. You can still run any command through tok yourself: tok <command>")
	return lines
}

var verdictText = map[string]string{
	"shell":      "pipe or shell syntax",
	"left-alone": "server or watcher",
	"excluded":   "excluded in the config",
	"no-rule":    "no tok rule",
	"background": "runs in the background",
}

type bucket struct{ runs, bytes int }

func (b *bucket) add(runs, bytes int) { b.runs += runs; b.bytes += bytes }

type transcriptScan struct {
	files   int
	handled bucket
	missed  map[string]*bucket // "command type\x00verdict" -> totals
	seen    map[string]bool    // IDs of the Bash calls, which a forked session has as well
	without []string           // the tools that run without tok
}

// scanTranscripts goes through the transcripts changed since the cutoff and totals the output
// of every Bash command run since then.
func scanTranscripts(root string, since time.Time, without []string) transcriptScan {
	scan := transcriptScan{missed: map[string]*bucket{}, seen: map[string]bool{}, without: without}
	for _, file := range transcript.Files(root, since) {
		if scan.read(file, util.IsoAt(since)) {
			scan.files++
		}
	}
	return scan
}

type transcriptLine struct {
	Type      string `json:"type"`
	Timestamp string `json:"timestamp"`
	Message   struct {
		Content json.RawMessage `json:"content"`
	} `json:"message"`
}

type transcriptItem struct {
	Type  string `json:"type"`
	ID    string `json:"id"`
	Name  string `json:"name"`
	Input struct {
		Command    string `json:"command"`
		Background bool   `json:"run_in_background"`
	} `json:"input"`
	ToolUseID string          `json:"tool_use_id"`
	Content   json.RawMessage `json:"content"`
}

var (
	bashCallMarker = []byte(`"name":"Bash"`)
	resultIDMarker = []byte(`"tool_use_id":"`)
)

// answersPending reports whether a line holds the result of a pending Bash call. It looks at
// the raw bytes, so the many large results of other tools are never parsed.
func answersPending(line []byte, pending map[string]bool) bool {
	for rest := line; ; {
		i := bytes.Index(rest, resultIDMarker)
		if i < 0 {
			return false
		}
		rest = rest[i+len(resultIDMarker):]
		end := bytes.IndexByte(rest, '"')
		if end < 0 {
			return false
		}
		if pending[string(rest[:end])] {
			return true
		}
		rest = rest[end:]
	}
}

// read goes through one transcript. It pairs each Bash call with its result, adds the result's
// size to the call's bucket, and reports whether there was any Bash call.
func (scan *transcriptScan) read(file, cutoff string) (found bool) {
	type call struct {
		handled bool
		key     string
	}
	pending := map[string]call{}
	waiting := map[string]bool{}
	err := transcript.EachLine(file, func(line []byte) {
		if !bytes.Contains(line, bashCallMarker) && (len(waiting) == 0 || !answersPending(line, waiting)) {
			return
		}
		var obj transcriptLine
		if json.Unmarshal(line, &obj) != nil || (obj.Timestamp != "" && obj.Timestamp < cutoff) {
			return
		}
		var items []transcriptItem
		if json.Unmarshal(obj.Message.Content, &items) != nil {
			return
		}
		for _, it := range items {
			switch {
			case it.Type == "tool_use" && it.Name == "Bash" && it.Input.Command != "" && !scan.seen[it.ID]:
				verdict, program := registry.Explain(it.Input.Command, scan.without)
				if it.Input.Background && verdict == "rewritten" {
					verdict = "background" // the hook leaves it alone
				}
				c := call{handled: verdict == "rewritten" || verdict == "tok"}
				if !c.handled {
					c.key = commandType(it.Input.Command, program) + "\x00" + verdict
				}
				pending[it.ID] = c
				waiting[it.ID] = true
				scan.seen[it.ID] = true
				found = true
			case it.Type == "tool_result":
				c, ok := pending[it.ToolUseID]
				if !ok {
					continue
				}
				delete(pending, it.ToolUseID)
				delete(waiting, it.ToolUseID)
				size := resultSize(it.Content)
				if c.handled {
					scan.handled.add(1, size)
					continue
				}
				b := scan.missed[c.key]
				if b == nil {
					b = &bucket{}
					scan.missed[c.key] = b
				}
				b.add(1, size)
			}
		}
	})
	if err != nil {
		util.AppendErrorLog("discover", err)
	}
	return found
}

func resultSize(raw json.RawMessage) int {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return len(s)
	}
	var parts []struct {
		Text string `json:"text"`
	}
	if json.Unmarshal(raw, &parts) == nil {
		n := 0
		for _, p := range parts {
			n += len(p.Text)
		}
		return n
	}
	return 0
}

// subcommandTools are programs whose first word names what they do (git status, npm test),
// so a report groups them by that word as well.
var subcommandTools = map[string]bool{
	"git": true, "npm": true, "pnpm": true, "yarn": true, "bun": true, "npx": true, "bunx": true,
	"docker": true, "kubectl": true, "cargo": true, "go": true, "gh": true, "dotnet": true,
	"terraform": true, "pip": true, "pip3": true, "uv": true, "poetry": true, "make": true,
	"composer": true, "mvn": true, "gradle": true, "deno": true, "rails": true, "bundle": true,
}

var plainWordRe = regexp.MustCompile(`^[A-Za-z][\w:.-]{0,23}$`)

// commandType names a command the way tok's log does: the program, plus its subcommand for
// tools like git or npm, plus the module for python -m. Arguments are never included.
func commandType(cmd, program string) string {
	if program == "" {
		return "?"
	}
	fields := strings.Fields(cmd)
	for i, f := range fields {
		if registry.ProgramName(strings.Trim(f, `"'`)) != program {
			continue
		}
		if strings.HasPrefix(program, "python") && i+2 < len(fields) && fields[i+1] == "-m" && plainWordRe.MatchString(fields[i+2]) {
			return program + " -m " + fields[i+2]
		}
		if words := registry.Words(program, fields[i+1:]); subcommandTools[program] && len(words) > 0 && plainWordRe.MatchString(words[0]) {
			return program + " " + words[0]
		}
		break
	}
	return program
}

// barelyShortened lists command types tok ran in the window whose output it hardly changed.
func barelyShortened(s *store.Store, days int) []string {
	type agg struct{ runs, in, out int }
	grouped := newGroups[agg]()
	for _, r := range s.ReadCommands() {
		if !util.WithinDays(r.Timestamp, days) || r.InputBytes == 0 {
			continue
		}
		g := grouped.get(r.CmdType)
		g.runs++
		g.in += r.InputBytes
		g.out += r.OutBytes
	}
	type row struct {
		cmdType string
		agg
	}
	var rows []row
	for _, e := range grouped.entries() {
		a := *e.val
		if a.runs >= 3 && a.in >= 2000 && a.in-a.out < a.in/20 {
			rows = append(rows, row{e.key, a})
		}
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].in > rows[j].in })
	var lines []string
	for _, r := range head(rows, 8) {
		pct := 100 * float64(r.in-r.out) / float64(r.in)
		lines = append(lines, fmt.Sprintf("  %s %s runs  %s in, %.0f%% saved",
			util.Pad(r.cmdType, 22, false), util.Pad(util.FormatNumber(r.runs), 5, true),
			util.Pad("~"+util.FormatNumber(util.BytesToTokens(r.in))+" tok", 10, true), pct))
	}
	return lines
}

func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}
