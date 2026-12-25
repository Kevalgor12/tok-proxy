// Package usage imports what AI models consumed into tok's local store: from Claude Code's
// logs, from the ccusage tool, or by hand.
package usage

import (
	"bytes"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"os/exec"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/Kevalgor12/tok-proxy/internal/config"
	"github.com/Kevalgor12/tok-proxy/internal/run"
	"github.com/Kevalgor12/tok-proxy/internal/store"
	"github.com/Kevalgor12/tok-proxy/internal/transcript"
	"github.com/Kevalgor12/tok-proxy/internal/util"
)

type IngestArgs struct {
	Source string // store.FromClaudeCode or store.FromCcusage
	Since  string // a day, or empty
}

type ManualLogArgs struct {
	Model      string
	Input      int
	Output     int
	CacheWrite int
	CacheRead  int
	Cost       float64
}

// RunUsageIngest imports usage records. It returns what it did and the exit code.
func RunUsageIngest(s *store.Store, cfg config.Config, args IngestArgs) (string, int) {
	var since time.Time
	if args.Since != "" {
		day, ok := util.ParseDay(args.Since)
		if !ok {
			return fmt.Sprintf("tok usage ingest: --since wants a day such as 2026-01-31, not %q", args.Since), 2
		}
		since = day
	}
	if args.Source == store.FromCcusage {
		return ingestCcusage(s, since)
	}
	return ingestClaudeCode(s, cfg.ClaudeCodeDataDir, since)
}

// logLine is a line of a Claude Code transcript, as far as it tells about token usage. A
// response of the model takes one line for each of its parts, and each carries the usage of
// the whole response up to then.
type logLine struct {
	Type      string `json:"type"`
	Timestamp string `json:"timestamp"`
	RequestID string `json:"requestId"`
	Message   struct {
		ID    string `json:"id"`
		Model string `json:"model"`
		Usage *struct {
			InputTokens              int `json:"input_tokens"`
			OutputTokens             int `json:"output_tokens"`
			CacheCreationInputTokens int `json:"cache_creation_input_tokens"`
			CacheReadInputTokens     int `json:"cache_read_input_tokens"`
		} `json:"usage"`
	} `json:"message"`
}

func ingestClaudeCode(s *store.Store, root string, since time.Time) (string, int) {
	if !util.FileExists(root) {
		return "Claude Code data directory not found: " + root, 1
	}
	files := transcript.Files(root, since)
	sessions := map[string]bool{}
	var unread []string                       // sessions with a transcript tok could not read
	rows := map[string]*store.AIUsageRecord{} // by response
	parts := map[string]bool{}                // the time and model of every line with usage
	var order []*store.AIUsageRecord
	for _, file := range files {
		session := strings.TrimSuffix(filepath.Base(file), ".jsonl")
		lines, err := usageLines(file)
		if err != nil {
			util.AppendErrorLog("usage.transcript", err)
			unread = append(unread, session)
			continue
		}
		sessions[session] = true
		for _, line := range lines {
			usage, model := line.Message.Usage, line.Message.Model
			parts[line.Timestamp+"|"+model] = true
			id := line.Message.ID + "|" + line.RequestID
			if line.Message.ID == "" {
				id = session + "|" + line.Timestamp
			}
			row := rows[id]
			if row == nil {
				row = &store.AIUsageRecord{Timestamp: line.Timestamp, SessionID: session, Model: model, Source: store.FromClaudeCode}
				rows[id] = row
				order = append(order, row)
			}
			row.InputTokens, row.OutputTokens = usage.InputTokens, usage.OutputTokens
			row.CacheWriteTokens, row.CacheReadTokens = usage.CacheCreationInputTokens, usage.CacheReadInputTokens
		}
	}

	for _, session := range unread {
		delete(sessions, session)
	}

	inPeriod := func(r store.AIUsageRecord) bool {
		t, ok := util.ParseTime(r.Timestamp)
		return ok && !t.Before(since)
	}
	all := make([]store.AIUsageRecord, 0, len(order))
	for _, row := range order {
		if inPeriod(*row) {
			all = append(all, *row)
		}
	}
	added, err := s.ReplaceAIUsage(all, func(r store.AIUsageRecord) bool {
		// A forked session has the responses of the first one, whose transcript may be gone.
		return r.Source == store.FromClaudeCode && inPeriod(r) && (sessions[r.SessionID] || parts[r.Timestamp+"|"+r.Model])
	})
	if err != nil {
		return "Could not save the usage records: " + err.Error(), 1
	}
	text := fmt.Sprintf("Read %s model responses in %s transcripts, %s of them new.",
		util.FormatNumber(len(all)), util.FormatNumber(len(files)-len(unread)), util.FormatNumber(added))
	if days := s.CcusageDays(); slices.ContainsFunc(all, func(r store.AIUsageRecord) bool { return days[util.LocalDay(r.Timestamp)] }) {
		text += "\nFor days that also have records from ccusage, the reports use those."
	}
	if len(unread) > 0 {
		return text + fmt.Sprintf("\n%s more could not be read. The records that tok has from them stay as they are, so run this again later.", util.FormatNumber(len(unread))), 1
	}
	return text, 0
}

// usageLines returns the lines of a transcript that tell the usage of a model.
func usageLines(file string) (lines []logLine, err error) {
	err = transcript.EachLine(file, func(raw []byte) {
		var line logLine
		if !bytes.Contains(raw, []byte(`"usage"`)) || json.Unmarshal(raw, &line) != nil {
			return
		}
		// Claude Code writes messages of its own under the model name <synthetic>.
		if line.Type == "assistant" && line.Message.Usage != nil && line.Message.Model != "" && line.Message.Model != "<synthetic>" {
			lines = append(lines, line)
		}
	})
	return lines, err
}

// ccusageReport is what `ccusage daily --json` prints.
type ccusageReport struct {
	Daily []struct {
		Period     string   `json:"period"`
		Date       string   `json:"date"` // in older versions
		TotalCost  float64  `json:"totalCost"`
		ModelsUsed []string `json:"modelsUsed"`
		ccusageTokens
		ModelBreakdowns []struct {
			ModelName string  `json:"modelName"`
			Cost      float64 `json:"cost"`
			ccusageTokens
		} `json:"modelBreakdowns"`
	} `json:"daily"`
}

type ccusageTokens struct {
	InputTokens         int `json:"inputTokens"`
	OutputTokens        int `json:"outputTokens"`
	CacheCreationTokens int `json:"cacheCreationTokens"`
	CacheReadTokens     int `json:"cacheReadTokens"`
}

func ingestCcusage(s *store.Store, since time.Time) (string, int) {
	if since.IsZero() {
		since = util.FirstDay(90)
	}
	args := []string{"daily", "--json", "--since", since.Format("20060102")}
	var res run.Result
	if _, err := exec.LookPath("ccusage"); err == nil {
		res = run.Run("ccusage", args)
	} else {
		res = run.Run("npx", append([]string{"--yes", "ccusage"}, args...))
	}
	if res.ExitCode != 0 {
		return fmt.Sprintf("ccusage failed with exit code %d. If it isn't installed: npm i -g ccusage\n%s", res.ExitCode, strings.TrimSpace(res.Stderr)), 1
	}
	rows, err := readCcusage([]byte(res.Stdout))
	if err != nil {
		return "tok can't read the answer of ccusage: " + err.Error(), 1
	}
	days := map[string]bool{}
	for _, r := range rows {
		days[r.SessionID] = true
	}
	added, err := s.ReplaceAIUsage(rows, func(r store.AIUsageRecord) bool {
		return r.Source == store.FromCcusage && days[r.SessionID]
	})
	if err != nil {
		return "Could not save the usage records: " + err.Error(), 1
	}
	return fmt.Sprintf("Read %s records from ccusage, one for each day and model, %s of them new.",
		util.FormatNumber(len(rows)), util.FormatNumber(added)), 0
}

// readCcusage turns a daily report into one record for each day and model, at noon of the day.
func readCcusage(report []byte) (rows []store.AIUsageRecord, err error) {
	if strings.TrimSpace(string(report)) == "[]" {
		return nil, nil // some versions print this when there is no usage
	}
	var parsed ccusageReport
	if err := util.DecodeJSON(report, &parsed); err != nil {
		return nil, err
	}
	if parsed.Daily == nil {
		return nil, fmt.Errorf("it has no daily data")
	}
	for _, day := range parsed.Daily {
		name := day.Period
		if name == "" {
			name = day.Date
		}
		start, ok := util.ParseDay(name)
		if !ok {
			return nil, fmt.Errorf("%q is not a day", name)
		}
		add := func(model string, t ccusageTokens, cost float64) {
			rows = append(rows, store.AIUsageRecord{
				Timestamp:        util.IsoAt(start.Add(12 * time.Hour)),
				SessionID:        store.CcusageDay + name,
				Model:            model,
				Source:           store.FromCcusage,
				InputTokens:      t.InputTokens,
				OutputTokens:     t.OutputTokens,
				CacheWriteTokens: t.CacheCreationTokens,
				CacheReadTokens:  t.CacheReadTokens,
				CostUSD:          cost,
			})
		}
		for _, m := range day.ModelBreakdowns {
			add(m.ModelName, m.ccusageTokens, m.Cost)
		}
		if len(day.ModelBreakdowns) == 0 {
			add(strings.Join(day.ModelsUsed, ", "), day.ccusageTokens, day.TotalCost)
		}
	}
	return rows, nil
}

func RunUsageLog(s *store.Store, args ManualLogArgs) (string, int) {
	err := s.AppendAIUsage(store.AIUsageRecord{
		Timestamp:        util.NowIso(),
		SessionID:        uuidV4(),
		Model:            args.Model,
		Source:           store.FromUser,
		InputTokens:      args.Input,
		OutputTokens:     args.Output,
		CacheWriteTokens: args.CacheWrite,
		CacheReadTokens:  args.CacheRead,
		CostUSD:          args.Cost,
	})
	if err != nil {
		return "Nothing was logged: " + err.Error(), 1
	}
	return fmt.Sprintf("Logged: %s | %s in + %s out | %s",
		args.Model, util.FormatNumber(args.Input), util.FormatNumber(args.Output), util.Dollar(args.Cost)), 0
}

func RunUsageModels(s *store.Store) string {
	type model struct {
		name            string
		records, tokens int
		cost            float64
	}
	byName := map[string]*model{}
	var all []*model
	for _, r := range s.ReadAIUsage() {
		m := byName[r.Model]
		if m == nil {
			m = &model{name: r.Model}
			byName[r.Model] = m
			all = append(all, m)
		}
		m.records++
		m.tokens += r.InputTokens + r.OutputTokens
		m.cost += r.CostUSD
	}
	if len(all) == 0 {
		return "No models seen yet."
	}
	sort.SliceStable(all, func(i, j int) bool { return all[i].tokens > all[j].tokens })

	lines := []string{"Models seen:", ""}
	for _, m := range all {
		cost := "cost unknown"
		if m.cost > 0 {
			cost = util.Dollar(m.cost)
		}
		lines = append(lines, fmt.Sprintf("  %s %s records  %s tokens  %s",
			util.Pad(m.name, 28, false), util.Pad(util.FormatNumber(m.records), 6, true),
			util.Pad(util.FormatNumber(m.tokens), 11, true), cost))
	}
	return strings.Join(lines, "\n")
}

// uuidV4 returns a random RFC 4122 version-4 UUID for tagging manual usage entries.
func uuidV4() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "manual-" + util.NowIso()
	}
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}
