package usage

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Kevalgor12/tok-proxy/internal/config"
	"github.com/Kevalgor12/tok-proxy/internal/store"
	"github.com/Kevalgor12/tok-proxy/internal/util"
)

// logs gives the test a store and a folder with Claude Code transcripts.
func logs(t *testing.T, files map[string]string) (*store.Store, config.Config) {
	t.Setenv("TOK_HOME", t.TempDir())
	cfg := config.Defaults()
	cfg.ClaudeCodeDataDir = t.TempDir()
	for name, text := range files {
		path := filepath.Join(cfg.ClaudeCodeDataDir, "project", name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return store.Open(), cfg
}

// response is one line of a transcript, for a part of a response of the model.
func response(id, time, model string, input, output int) string {
	return fmt.Sprintf(`{"type":"assistant","timestamp":%q,"requestId":"req-%s","message":{"id":%q,"model":%q,"usage":{"input_tokens":%d,"output_tokens":%d,"cache_read_input_tokens":10,"cache_creation_input_tokens":3}}}`,
		time, id, id, model, input, output) + "\n"
}

func total(s *store.Store) (rows, input, output int) {
	for _, r := range s.ReadAIUsage() {
		input += r.InputTokens
		output += r.OutputTokens
	}
	return len(s.ReadAIUsage()), input, output
}

func TestIngestClaudeCode(t *testing.T) {
	first := response("m1", "2026-08-15T10:00:00.000Z", "claude-opus-4-5", 100, 1) + // three parts of one response
		response("m1", "2026-08-15T10:00:01.000Z", "claude-opus-4-5", 100, 20) +
		response("m1", "2026-08-15T10:00:02.000Z", "claude-opus-4-5", 100, 50) +
		`{"type":"user","timestamp":"2026-08-15T10:00:00.000Z","message":{"content":"the word \"usage\""}}` + "\n" +
		"not json, but with \"usage\"\n" +
		response("m2", "2026-08-15T10:00:03.000Z", "<synthetic>", 0, 0) +
		response("m3", "2026-08-15T10:01:00.000Z", "claude-sonnet-5-6", 7, 5)
	second := response("m1", "2026-08-15T10:00:00.000Z", "claude-opus-4-5", 100, 50) + // a forked session
		strings.TrimSuffix(response("m4", "2026-08-20T10:00:00.000Z", "claude-opus-4-5", 1000, 500), "\n")
	s, cfg := logs(t, map[string]string{"one.jsonl": first, "two.jsonl": second, "notes.txt": second})

	// tok 0.4.9 stored a row for each part.
	for _, ts := range []string{"2026-08-15T10:00:00.000Z", "2026-08-15T10:00:01.000Z", "2026-08-15T10:00:02.000Z"} {
		s.AppendAIUsage(store.AIUsageRecord{Timestamp: ts, SessionID: "one", Model: "claude-opus-4-5", Source: store.FromClaudeCode, InputTokens: 100})
	}
	s.AppendAIUsage(store.AIUsageRecord{Timestamp: "2026-08-15T10:00:00.000Z", SessionID: "deleted", Model: "old", Source: store.FromClaudeCode, InputTokens: 10000})

	msg, code := RunUsageIngest(s, cfg, IngestArgs{Source: store.FromClaudeCode})
	if code != 0 || !strings.HasPrefix(msg, "Read 3 model responses in 2 transcripts, ") {
		t.Errorf("ingest = %q, %d", msg, code)
	}
	if rows, input, output := total(s); rows != 4 || input != 100+7+1000+10000 || output != 50+5+500 {
		t.Errorf("%d rows, %d input, %d output: %+v", rows, input, output, s.ReadAIUsage())
	}
	before := s.ReadAIUsage()
	if msg, _ := RunUsageIngest(s, cfg, IngestArgs{Source: store.FromClaudeCode}); !strings.Contains(msg, "Read 3 model responses") || !strings.Contains(msg, " 0 of them new") {
		t.Errorf("second ingest = %q", msg)
	}
	if again := s.ReadAIUsage(); len(again) != len(before) {
		t.Errorf("a second ingest changed the records from %d to %d", len(before), len(again))
	}

	models := RunUsageModels(s)
	for _, want := range []string{"Models seen", "claude-opus-4-5", "claude-sonnet-5-6", "cost unknown"} {
		if !strings.Contains(models, want) {
			t.Errorf("models lacks %q:\n%s", want, models)
		}
	}
}

// Claude Code deletes old transcripts. The responses that a forked session shares with a deleted
// one are still counted once.
func TestIngestAfterTheFirstSessionIsDeleted(t *testing.T) {
	shared := response("m1", "2026-08-15T10:00:00.000Z", "m", 100, 1) + response("m1", "2026-08-15T10:00:02.000Z", "m", 100, 50)
	s, cfg := logs(t, map[string]string{"one.jsonl": shared})
	RunUsageIngest(s, cfg, IngestArgs{Source: store.FromClaudeCode})
	folder := filepath.Join(cfg.ClaudeCodeDataDir, "project")
	if err := os.Rename(filepath.Join(folder, "one.jsonl"), filepath.Join(folder, "two.jsonl")); err != nil {
		t.Fatal(err)
	}
	if msg, _ := RunUsageIngest(s, cfg, IngestArgs{Source: store.FromClaudeCode}); !strings.HasSuffix(msg, " 0 of them new.") {
		t.Errorf("ingest = %q", msg)
	}
	if rows, input, output := total(s); rows != 1 || input != 100 || output != 50 {
		t.Errorf("%d rows, %d input, %d output", rows, input, output)
	}

	// The reports use ccusage for the days it knows, and the import says so.
	day := util.LocalDay("2026-08-15T10:00:00.000Z")
	s.AppendAIUsage(store.AIUsageRecord{Timestamp: "2026-08-15T10:00:00.000Z", SessionID: store.CcusageDay + day, Source: store.FromCcusage, InputTokens: 7})
	if msg, _ := RunUsageIngest(s, cfg, IngestArgs{Source: store.FromClaudeCode}); !strings.Contains(msg, "the reports use those") {
		t.Errorf("ingest = %q", msg)
	}
	if rows, input, _ := total(s); rows != 1 || input != 7 {
		t.Errorf("%d rows, %d input", rows, input)
	}
}

// The records from a transcript that tok can't read right now stay.
func TestIngestKeepsWhatItCantRead(t *testing.T) {
	s, cfg := logs(t, map[string]string{"one.jsonl": response("m1", "2026-08-15T10:00:00.000Z", "m", 1, 1), "two.jsonl": response("m2", "2026-08-15T10:00:01.000Z", "m", 10, 1)})
	RunUsageIngest(s, cfg, IngestArgs{Source: store.FromClaudeCode})
	two := filepath.Join(cfg.ClaudeCodeDataDir, "project", "two.jsonl")
	if err := os.Remove(two); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(t.TempDir(), two); err != nil { // reading a folder fails
		t.Skip(err)
	}
	msg, code := RunUsageIngest(s, cfg, IngestArgs{Source: store.FromClaudeCode})
	if code != 1 || !strings.HasPrefix(msg, "Read 1 model responses in 1 transcripts") || !strings.Contains(msg, "1 more could not be read") {
		t.Errorf("ingest = %q, %d", msg, code)
	}
	if rows, input, _ := total(s); rows != 2 || input != 11 {
		t.Errorf("%d rows, %d input tokens", rows, input)
	}
}

func TestIngestAtMidnight(t *testing.T) {
	// A response belongs to the day on which it started.
	night := time.Date(2026, 8, 14, 23, 59, 59, 0, time.Local)
	s, cfg := logs(t, map[string]string{"one.jsonl": response("m1", util.IsoAt(night), "m", 5, 1) + response("m1", util.IsoAt(night.Add(2*time.Second)), "m", 5, 9)})
	for _, since := range []string{"", "2026-08-15"} {
		RunUsageIngest(s, cfg, IngestArgs{Source: store.FromClaudeCode, Since: since})
		if rows, input, output := total(s); rows != 1 || input != 5 || output != 9 {
			t.Errorf("--since %q: %d rows, %d input, %d output", since, rows, input, output)
		}
	}
}

func TestIngestSince(t *testing.T) {
	s, cfg := logs(t, map[string]string{"one.jsonl": response("m1", "2026-08-10T12:00:00.000Z", "m", 1, 1) + response("m2", "2026-08-20T12:00:00.000Z", "m", 10, 1)})
	for _, since := range []string{"yesterday", "2026-02-30", "20260815", "2026-08-15T00:00:00Z"} {
		msg, code := RunUsageIngest(s, cfg, IngestArgs{Source: store.FromClaudeCode, Since: since})
		if code != 2 || !strings.Contains(msg, "--since wants a day") {
			t.Errorf("--since %s: %q, %d", since, msg, code)
		}
	}
	if msg, code := RunUsageIngest(s, cfg, IngestArgs{Source: store.FromClaudeCode, Since: "2026-08-15"}); code != 0 {
		t.Errorf("ingest = %q, %d", msg, code)
	}
	if rows, input, _ := total(s); rows != 1 || input != 10 {
		t.Errorf("%d rows, %d input tokens", rows, input)
	}
	// Records from before the day stay when a later ingest starts at that day.
	RunUsageIngest(s, cfg, IngestArgs{Source: store.FromClaudeCode})
	RunUsageIngest(s, cfg, IngestArgs{Source: store.FromClaudeCode, Since: "2026-08-15"})
	if rows, input, _ := total(s); rows != 2 || input != 11 {
		t.Errorf("%d rows, %d input tokens", rows, input)
	}
	cfg.ClaudeCodeDataDir = filepath.Join(t.TempDir(), "none")
	if msg, code := RunUsageIngest(s, cfg, IngestArgs{Source: store.FromClaudeCode}); code != 1 || !strings.Contains(msg, "not found") {
		t.Errorf("without a data folder: %q, %d", msg, code)
	}
}

func TestReadCcusage(t *testing.T) {
	// The format in the documentation of ccusage, and the one of its older versions.
	const report = `{"daily": [
		{"agent": "all", "period": "2026-04-21", "inputTokens": 1000, "outputTokens": 500, "cacheCreationTokens": 0, "cacheReadTokens": 2000,
		 "totalTokens": 3500, "totalCost": 0.5, "modelsUsed": ["a", "b"], "metadata": {"agents": ["claude"]}, "modelBreakdowns": [
			{"modelName": "a", "inputTokens": 900, "outputTokens": 400, "cacheCreationTokens": 0, "cacheReadTokens": 2000, "cost": 0.4},
			{"modelName": "b", "inputTokens": 100, "outputTokens": 100, "cacheCreationTokens": 0, "cacheReadTokens": 0, "cost": 0.1}]},
		{"date": "2026-04-22", "inputTokens": 7, "outputTokens": 8, "cacheCreationTokens": 9, "cacheReadTokens": 10, "totalCost": 0.25, "modelsUsed": ["a", "c"]}],
		"totals": {"inputTokens": 1007}}`
	rows, err := readCcusage([]byte("\xef\xbb\xbf" + report))
	if err != nil || len(rows) != 3 {
		t.Fatalf("rows = %+v, %v", rows, err)
	}
	if r := rows[0]; r.Model != "a" || r.InputTokens != 900 || r.CacheReadTokens != 2000 || r.CostUSD != 0.4 || util.LocalDay(r.Timestamp) != "2026-04-21" {
		t.Errorf("first row = %+v", r)
	}
	if r := rows[2]; r.Model != "a, c" || r.OutputTokens != 8 || r.CacheWriteTokens != 9 || r.CostUSD != 0.25 || r.SessionID != "ccusage-2026-04-22" {
		t.Errorf("row without a breakdown = %+v", r)
	}
	for in, want := range map[string]string{
		`{"daily": []}`: "", `{"data": []}`: "no daily data", `[]`: "", `[1]`: "cannot unmarshal array", "No usage data found": "not valid JSON",
		`{"daily": [{"inputTokens": 5}]}`: "is not a day",
	} {
		rows, err := readCcusage([]byte(in))
		if len(rows) != 0 || (want == "") != (err == nil) || err != nil && !strings.Contains(err.Error(), want) {
			t.Errorf("readCcusage(%s) = %+v, %v", in, rows, err)
		}
	}
}

func TestUsageLog(t *testing.T) {
	s, _ := logs(t, nil)
	if msg, code := RunUsageLog(s, ManualLogArgs{Model: "claude-sonnet-5-6", Input: 1000, Output: 5, Cost: 0.5}); code != 0 || msg != "Logged: claude-sonnet-5-6 | 1,000 in + 5 out | $0.50" {
		t.Errorf("log = %q, exit %d", msg, code)
	}
	if r := s.ReadAIUsage(); len(r) != 1 || r[0].Source != store.FromUser || r[0].CostUSD != 0.5 || len(r[0].SessionID) != 36 {
		t.Errorf("records = %+v", r)
	}
	if models := RunUsageModels(s); !strings.Contains(models, "$0.50") {
		t.Errorf("models = %q", models)
	}
}
