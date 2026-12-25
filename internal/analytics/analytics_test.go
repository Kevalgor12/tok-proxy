package analytics

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Kevalgor12/tok-proxy/internal/config"
	"github.com/Kevalgor12/tok-proxy/internal/store"
	"github.com/Kevalgor12/tok-proxy/internal/util"
)

// setZone runs a test in a time zone other than UTC, where a day starts at another hour.
func setZone(t *testing.T, name string, offset int) {
	old := time.Local
	time.Local = time.FixedZone(name, offset)
	t.Cleanup(func() { time.Local = old })
}

func openStore(t *testing.T) *store.Store {
	t.Setenv("TOK_HOME", t.TempDir())
	t.Setenv("CLAUDE_CONFIG_DIR", t.TempDir())
	return store.Open()
}

func has(t *testing.T, name, out string, want ...string) {
	t.Helper()
	for _, w := range want {
		if !strings.Contains(out, w) {
			t.Errorf("%s lacks %q:\n%s", name, w, out)
		}
	}
}

func hasNot(t *testing.T, name, out string, bad ...string) {
	t.Helper()
	for _, b := range bad {
		if strings.Contains(out, b) {
			t.Errorf("%s has %q:\n%s", name, b, out)
		}
	}
}

func TestPureHelpers(t *testing.T) {
	if got := bar(5, 10, 40); got != strings.Repeat("█", 20) {
		t.Errorf("bar half = %q", got)
	}
	if bar(1, 0, 40) != "" {
		t.Error("bar with zero max should be empty")
	}
	if jsNumber(0) != "0" || jsNumber(1.5) != "1.5" {
		t.Errorf("jsNumber = %q %q", jsNumber(0), jsNumber(1.5))
	}
}

func TestReportsWithoutData(t *testing.T) {
	s := openStore(t)
	cfg := config.Defaults()
	cfg.ClaudeCodeDataDir = t.TempDir()
	has(t, "gain", RunGain(s, cfg, GainArgs{}), "(no data yet)", "$0.00")
	has(t, "gain --graph", RunGain(s, cfg, GainArgs{Graph: true}), "No data yet.")
	has(t, "gain --history", RunGain(s, cfg, GainArgs{History: true}), "No history yet.")
	has(t, "gain --daily", RunGain(s, cfg, GainArgs{Daily: true}), "No data yet.")
	has(t, "gain json", RunGain(s, cfg, GainArgs{JSON: true}), `"rows": []`)
	has(t, "stats", RunStats(s, StatsArgs{}), noUsage)
	has(t, "stats --daily", RunStats(s, StatsArgs{Daily: true}), noUsage)
	has(t, "stats json", RunStats(s, StatsArgs{Export: "json"}), "[]")
	has(t, "econ", RunEcon(s, cfg, EconArgs{}), noUsage)
	has(t, "session", RunSession(s), "No commands logged yet.")
	has(t, "discover", RunDiscover(s, cfg, DiscoverArgs{}), "No Claude Code transcripts")
}

func TestReports(t *testing.T) {
	s := openStore(t)
	now := util.NowIso()
	s.AppendCommand(store.CommandRow{Timestamp: now, CmdType: "git status", InputBytes: 1000, OutBytes: 200, SavedBytes: 800, SavingsPct: 80})
	s.AppendCommand(store.CommandRow{Timestamp: now, CmdType: "tail", InputBytes: 500, OutBytes: 500})
	cfg := config.Defaults()
	cfg.ClaudeCodeDataDir = t.TempDir()

	has(t, "gain", RunGain(s, cfg, GainArgs{}), "tok savings", "git status", "$2.00 per million tokens", "an assumed price")
	has(t, "gain json", RunGain(s, cfg, GainArgs{JSON: true}), `"rows"`, "git status")
	has(t, "gain --daily", RunGain(s, cfg, GainArgs{Daily: true}), util.LocalDay(now), "1,500", "800")
	has(t, "gain --history", RunGain(s, cfg, GainArgs{History: true}), util.LocalTime(now), "git status")
	has(t, "session", RunSession(s), "50% shortened (1 of 2 commands)", "Not shortened in the last 7 days:", "tail (×1)")
	for i := 0; i < 3; i++ {
		s.AppendCommand(store.CommandRow{Timestamp: now, CmdType: "tail", InputBytes: 5000, OutBytes: 4990})
	}
	has(t, "discover", RunDiscover(s, cfg, DiscoverArgs{}), "No Claude Code transcripts", "barely shortened", "tail")
}

// Late in the evening in New York it is already the next day in UTC.
func TestReportsUseLocalDays(t *testing.T) {
	setZone(t, "EST", -5*3600)
	s := openStore(t)
	const evening = "2026-12-01T03:30:00.000Z" // November 30, 22:30
	s.AppendCommand(store.CommandRow{Timestamp: evening, CmdType: "ls", InputBytes: 4000, OutBytes: 400})
	s.AppendAIUsage(store.AIUsageRecord{Timestamp: evening, Model: "m", Source: store.FromUser, InputTokens: 10, CostUSD: 1})
	cfg := config.Defaults()
	for name, out := range map[string]string{
		"gain --daily":   RunGain(s, cfg, GainArgs{Daily: true}),
		"gain --history": RunGain(s, cfg, GainArgs{History: true}),
		"stats --daily":  RunStats(s, StatsArgs{Daily: true}),
		"econ --daily":   RunEcon(s, cfg, EconArgs{Daily: true}),
		"stats csv":      RunStats(s, StatsArgs{Export: "csv"}),
		"econ csv":       RunEcon(s, cfg, EconArgs{Export: "csv"}),
	} {
		has(t, name, out, "2026-11-30")
	}
	has(t, "gain --history", RunGain(s, cfg, GainArgs{History: true}), "2026-11-30 22:30:00")
	has(t, "stats --monthly", RunStats(s, StatsArgs{Monthly: true}), "2026-11 ")
	has(t, "stats --weekly", RunStats(s, StatsArgs{Weekly: true}), "2026-W49")
}

func TestStatsRespectsTheModel(t *testing.T) {
	s := openStore(t)
	now := util.NowIso()
	s.AppendAIUsage(store.AIUsageRecord{Timestamp: now, Model: "claude-opus-5-6", Source: store.FromUser, InputTokens: 1000, OutputTokens: 200, CostUSD: 0.05})
	s.AppendAIUsage(store.AIUsageRecord{Timestamp: now, Model: "claude-haiku-5-5", Source: store.FromClaudeCode, InputTokens: 7000, CacheReadTokens: 300, CacheWriteTokens: 100})

	all := RunStats(s, StatsArgs{})
	has(t, "stats", all, "claude-opus-5-6", "claude-haiku-5-5", "8,000", "$0.05+", "unknown", costHint, "75.0% of the cached tokens were reads",
		"Newest record: 0s ago")
	hasNot(t, "stats", all, "No data yet?", "savings")

	opus := RunStats(s, StatsArgs{Model: "OPUS"})
	has(t, "stats --model", opus, "claude-opus-5-6", "$0.05", "100%", "from manual")
	hasNot(t, "stats --model", opus, "haiku", "7,000", "unknown", "$0.05+", costHint, "Prompt cache")

	graph := RunStats(s, StatsArgs{Model: "opus", Graph: true})
	has(t, "stats --model --graph", graph, util.LocalDay(now), " 1,200")
	hasNot(t, "stats --model --graph", graph, "8,200", "7,000")
	has(t, "stats --model", RunStats(s, StatsArgs{Model: "gpt"}), noUsage)
}

func TestEcon(t *testing.T) {
	s := openStore(t)
	cfg := config.Defaults()
	now := util.NowIso()
	s.AppendCommand(store.CommandRow{Timestamp: now, CmdType: "git diff", InputBytes: 4_400_000, OutBytes: 400_000})
	// Without a known cost, the price is an assumption and there is no share of the bill.
	s.AppendAIUsage(store.AIUsageRecord{Timestamp: now, Model: "claude-opus-5-6", Source: store.FromClaudeCode, InputTokens: 100, OutputTokens: 50})
	out := RunEcon(s, cfg, EconArgs{})
	has(t, "econ", out, "unknown", costHint, "1,000,000 tokens", "$2.00\n", "$2.00 per million tokens, an assumed price")
	hasNot(t, "econ", out, "Share of bill", "actual", "Sonnet", "Opus", "CONTEXT")
	daily := RunEcon(s, cfg, EconArgs{Daily: true})
	has(t, "econ --daily", daily, "unknown", "$2.00", " - ", "an assumed price")

	// With costs, the price is their average: $12 for the weight of 3 million input tokens.
	s = openStore(t)
	s.AppendCommand(store.CommandRow{Timestamp: now, CmdType: "git diff", InputBytes: 4_400_000, OutBytes: 400_000})
	s.AppendAIUsage(store.AIUsageRecord{Timestamp: now, Model: "claude-opus-5-6", Source: store.FromCcusage, SessionID: store.CcusageDay + util.LocalDay(now),
		InputTokens: 1_000_000, OutputTokens: 200_000, CacheReadTokens: 20_000_000, CostUSD: 12})
	out = RunEcon(s, cfg, EconArgs{})
	has(t, "econ", out, "$12.00", "Share of bill", "25.0%", "$4.00 per million tokens, worked out from what your AI usage cost")
	hasNot(t, "econ", out, "unknown", "assumed", costHint)
	has(t, "econ --monthly", RunEcon(s, cfg, EconArgs{Monthly: true}), util.LocalMonth(now), "$12.00", "$4.00", "25.0%", "1,200,000")

	export := RunEcon(s, cfg, EconArgs{Export: "json"})
	has(t, "econ json", export, `"cost_usd": 12`, `"saved_usd_estimated": 4`, `"saved_tokens": 1000000`, `"cost_estimated": false`, `"cost_complete": true`)
	csv := strings.Split(RunEcon(s, cfg, EconArgs{Export: "csv"}), "\n")
	if len(csv) != 2 || csv[1] != util.LocalDay(now)+",1000000,200000,0,20000000,12,true,4000000,1000000" {
		t.Errorf("econ csv = %q", csv)
	}
	// The savings are there without any AI usage as well.
	s = openStore(t)
	s.AppendCommand(store.CommandRow{Timestamp: now, CmdType: "git diff", InputBytes: 800, OutBytes: 400})
	s.AppendCommand(store.CommandRow{Timestamp: now, CmdType: "git diff", InputBytes: 800, OutBytes: 400})
	if csv := RunEcon(s, cfg, EconArgs{Export: "csv"}); !strings.HasSuffix(csv, "\n"+util.LocalDay(now)+",0,0,0,0,0,true,800,200") {
		t.Errorf("econ csv without AI usage = %q", csv)
	}
	if old, now := cacheReadWeight("claude-opus-4-5"), cacheReadWeight("claude-sonnet-5-6"); old != 0.1 || now != 0.05 {
		t.Errorf("cache reads weigh %v and %v", old, now)
	}
}

func TestScanTranscripts(t *testing.T) {
	root := t.TempDir()
	now := util.NowIso()
	line := func(role, content string) string {
		return `{"type":"` + role + `","timestamp":"` + now + `","message":{"content":` + content + `}}` + "\n"
	}
	use := func(id, cmd string) string {
		return line("assistant", `[{"type":"tool_use","id":"`+id+`","name":"Bash","input":{"command":"`+cmd+`"}}]`)
	}
	result := func(id string, size int) string {
		return line("user", `[{"type":"tool_result","tool_use_id":"`+id+`","content":"`+strings.Repeat("x", size)+`"}]`)
	}
	session := use("a", "git status") + result("a", 400) +
		use("b", "python train.py --epochs 3") + result("b", 4000) +
		use("c", "cd web && python -m pytest -q") + result("c", 1000) +
		use("d", "git log | grep fix") + result("d", 800) +
		use("e", "npm run dev") + result("e", 200) +
		line("assistant", `[{"type":"tool_use","id":"k","name":"Bash","input":{"command":"npm test","run_in_background":true}}]`) + result("k", 60) +
		line("assistant", `[{"type":"tool_use","id":"f","name":"Read","input":{"file_path":"x"}}]`) + result("f", 9000) +
		`{"type":"user","timestamp":"2020-01-01T00:00:00.000Z","message":{"content":[{"type":"tool_use","id":"g","name":"Bash","input":{"command":"make"}}]}}` + "\n" +
		`not json` + "\n" +
		line("user", `"a plain prompt"`)
	// A session that was forked starts with the lines of the first one.
	fork := session + use("h", "ls") + result("h", 100)
	for name, text := range map[string]string{"p/one.jsonl": session, "p/two.jsonl": fork, "p/chat.jsonl": line("user", `"hi"`), "notes.txt": use("i", "ls")} {
		path := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	scan := scanTranscripts(root, time.Now().Add(-time.Hour), nil)
	if scan.files < 1 || scan.files > 2 {
		t.Errorf("transcripts with Bash calls = %d", scan.files)
	}
	// git status, python -m pytest, and ls are all handled by tok.
	if scan.handled != (bucket{3, 1500}) {
		t.Errorf("handled = %+v, want 3 runs, 1500 bytes", scan.handled)
	}
	want := map[string]bucket{
		"python\x00no-rule":      {1, 4000},
		"npm test\x00background": {1, 60},
		"git log\x00shell":       {1, 800},
		"npm run\x00left-alone":  {1, 200},
	}
	for k, w := range want {
		if got := scan.missed[k]; got == nil || *got != w {
			t.Errorf("missed[%q] = %v, want %+v", k, got, w)
		}
	}
	if len(scan.missed) != len(want) {
		t.Errorf("unexpected buckets (Read calls and old lines must be skipped): %v", scan.missed)
	}
	if later := scanTranscripts(root, time.Now().Add(time.Hour), nil); later.files != 0 {
		t.Errorf("transcripts from before the period were read: %+v", later)
	}
}

func TestCommandType(t *testing.T) {
	cases := map[string][2]string{
		"git -C repo status":         {"git", "git status"},
		"npm --prefix web -s test":   {"npm", "npm test"},
		"git --version && ls":        {"git", "git"},
		"npm test":                   {"npm", "npm test"},
		"cd app && make build":       {"make", "make build"},
		"/usr/bin/python3 -m pip ls": {"python3", "python3 -m pip"},
		"python secret_name.py":      {"python", "python"},
	}
	for cmd, c := range cases {
		if got := commandType(cmd, c[0]); got != c[1] {
			t.Errorf("commandType(%q) = %q, want %q", cmd, got, c[1])
		}
	}
}

// Rows written before net accounting clamped saved_bytes at zero when tok's output came out
// longer. Reports must total the byte counts so those runs count against the savings.
func TestGainUsesNetSavings(t *testing.T) {
	s := openStore(t)
	now := util.NowIso()
	s.AppendCommand(store.CommandRow{Timestamp: now, CmdType: "git status", InputBytes: 4000, OutBytes: 400, SavedBytes: 3600, SavingsPct: 90})
	s.AppendCommand(store.CommandRow{Timestamp: now, CmdType: "ls", InputBytes: 400, OutBytes: 2000, SavedBytes: 0, SavingsPct: 0})
	cfg := config.Defaults()

	got := RunGain(s, cfg, GainArgs{})
	if !strings.Contains(got, "saved 45%") {
		t.Errorf("gain should report net 45%% (2000 of 4400 bytes):\n%s", got)
	}
	if !strings.Contains(got, "Little or no savings") || !strings.Contains(got, "ls (×1)") {
		t.Errorf("ls made output bigger and should be flagged:\n%s", got)
	}

	s.AppendCommand(store.CommandRow{Timestamp: now, CmdType: "ls", InputBytes: 100, OutBytes: 4000})
	if got := RunGain(s, cfg, GainArgs{}); !strings.Contains(got, "net: tok added ~") {
		t.Errorf("a negative total should say tok added tokens:\n%s", got)
	}
	if g := RunGain(s, cfg, GainArgs{Graph: true}); g == "" {
		t.Error("graph view with a negative day should still render")
	}
	if r := (store.CommandRow{InputBytes: 100, OutBytes: 150}); r.Net() != -50 || r.NetPct() != -50 {
		t.Errorf("Net = %d, NetPct = %v", r.Net(), r.NetPct())
	}
	if r := (store.CommandRow{OutBytes: 2}); r.NetPct() != 0 {
		t.Errorf("NetPct with no input = %v, want 0", r.NetPct())
	}
}
