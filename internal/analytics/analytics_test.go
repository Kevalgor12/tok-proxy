package analytics

import (
	"math"
	"strings"
	"testing"
	"time"

	"github.com/Kevalgor12/tok-proxy/internal/config"
	"github.com/Kevalgor12/tok-proxy/internal/store"
	"github.com/Kevalgor12/tok-proxy/internal/util"
)

func TestPureHelpers(t *testing.T) {
	if cpt, est := calcWeightedCpt(periodStats{in: 1000, out: 100, cost: 0}, 0.015); !est || math.Abs(cpt-0.000015) > 1e-12 {
		t.Errorf("calcWeightedCpt fallback = %v est=%v", cpt, est)
	}
	if cpt, est := calcWeightedCpt(periodStats{in: 1000, cost: 1.5}, 0.015); est || math.Abs(cpt-0.0015) > 1e-12 {
		t.Errorf("calcWeightedCpt verified = %v est=%v", cpt, est)
	}
	if got := bar(5, 10, 40); got != strings.Repeat("█", 20) {
		t.Errorf("bar half = %q", got)
	}
	if bar(1, 0, 40) != "" {
		t.Error("bar with zero max should be empty")
	}
	if maxInt([]int{3, 9, 4}) != 9 {
		t.Error("maxInt")
	}
	if jsNumber(0) != "0" || jsNumber(1.5) != "1.5" {
		t.Errorf("jsNumber = %q %q", jsNumber(0), jsNumber(1.5))
	}
}

func TestReportsSmoke(t *testing.T) {
	t.Setenv("TOK_HOME", t.TempDir())
	s := store.Open()
	now := util.NowIso()
	s.AppendCommand(store.CommandRow{Timestamp: now, CmdType: "git status", InputBytes: 1000, OutBytes: 200, SavedBytes: 800, SavingsPct: 80})
	s.AppendCommand(store.CommandRow{Timestamp: now, CmdType: "tail", InputBytes: 500, OutBytes: 500, SavedBytes: 0, SavingsPct: 0})
	s.AppendAIUsage(store.AIUsageRecord{Timestamp: now, SessionID: "sess1", Model: "claude-opus-4-5", Source: "manual", InputTokens: 1000, OutputTokens: 200, CostUSD: 0.05})

	cfg := config.Defaults()
	if g := RunGain(s, cfg, GainArgs{}); !strings.Contains(g, "tok savings") || !strings.Contains(g, "git status") {
		t.Errorf("gain summary = %q", g)
	}
	if j := RunGain(s, cfg, GainArgs{Format: "json"}); !strings.Contains(j, `"rows"`) || !strings.Contains(j, "git status") {
		t.Errorf("gain json = %q", j)
	}
	if st := RunStats(s, cfg, StatsArgs{}); !strings.Contains(st, "AI token consumption") || !strings.Contains(st, "claude-opus-4-5") {
		t.Errorf("stats = %q", st)
	}
	if e := RunEcon(s, cfg, EconArgs{}); !strings.Contains(e, "tok economics dashboard") {
		t.Errorf("econ = %q", e)
	}
	if se := RunSession(s); !strings.Contains(se, "Recent sessions") {
		t.Errorf("session = %q", se)
	}
	cfg.ClaudeCodeDataDir = t.TempDir()
	for i := 0; i < 3; i++ {
		s.AppendCommand(store.CommandRow{Timestamp: now, CmdType: "tail", InputBytes: 5000, OutBytes: 4990})
	}
	d := RunDiscover(s, cfg, DiscoverArgs{})
	if !strings.Contains(d, "No Claude Code transcripts") || !strings.Contains(d, "barely compressed") || !strings.Contains(d, "tail") {
		t.Errorf("discover = %q", d)
	}
}

func TestScanTranscript(t *testing.T) {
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
	transcript := use("a", "git status") + result("a", 400) +
		use("b", "python train.py --epochs 3") + result("b", 4000) +
		use("c", "cd web && python -m pytest -q") + result("c", 1000) +
		use("d", "git log | grep fix") + result("d", 800) +
		use("e", "npm run dev") + result("e", 200) +
		line("assistant", `[{"type":"tool_use","id":"f","name":"Read","input":{"file_path":"x"}}]`) + result("f", 9000) +
		`{"type":"user","timestamp":"2020-01-01T00:00:00.000Z","message":{"content":[{"type":"tool_use","id":"g","name":"Bash","input":{"command":"make"}}]}}` + "\n" +
		`not json` + "\n" +
		line("user", `"a plain prompt"`)

	scan := transcriptScan{missed: map[string]*bucket{}}
	if !scanTranscript(strings.NewReader(transcript), util.IsoAt(time.Now().Add(-time.Hour)), &scan) {
		t.Fatal("transcript with Bash calls not counted")
	}
	// git status and python -m pytest are both handled by tok.
	if scan.handled != (bucket{2, 1400}) {
		t.Errorf("handled = %+v, want 2 runs, 1400 bytes", scan.handled)
	}
	want := map[string]bucket{
		"python\x00no-rule":             {1, 4000},
		"python -m pytest\x00rewritten": {},
		"git log\x00shell":              {1, 800},
		"npm run\x00left-alone":         {1, 200},
	}
	for k, w := range want {
		got := scan.missed[k]
		if w == (bucket{}) {
			if got != nil {
				t.Errorf("%q should count as handled, got %+v", k, *got)
			}
			continue
		}
		if got == nil || *got != w {
			t.Errorf("missed[%q] = %v, want %+v", k, got, w)
		}
	}
	if len(scan.missed) != 3 {
		t.Errorf("unexpected buckets (Read calls and old lines must be skipped): %v", scan.missed)
	}
}

func TestCommandType(t *testing.T) {
	cases := map[string][2]string{
		"git -C repo status":         {"git", "git"},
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
	t.Setenv("TOK_HOME", t.TempDir())
	s := store.Open()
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
