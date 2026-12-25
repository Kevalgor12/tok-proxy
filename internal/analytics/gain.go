package analytics

import (
	"fmt"
	"sort"
	"strings"

	"github.com/Kevalgor12/tok-proxy/internal/config"
	"github.com/Kevalgor12/tok-proxy/internal/store"
	"github.com/Kevalgor12/tok-proxy/internal/util"
)

type GainArgs struct {
	Graph   bool
	History bool
	Daily   bool
	JSON    bool
}

// RunGain reports how much tok shortened the output of commands.
func RunGain(s *store.Store, cfg config.Config, args GainArgs) string {
	switch {
	case args.JSON:
		return jsonPretty(map[string]any{"rows": reversed(s.ReadCommands())})
	case args.Graph:
		return gainGraphView(s)
	case args.History:
		return gainHistoryView(s)
	case args.Daily:
		return gainDailyView(s)
	}
	return gainSummaryView(s, cfg)
}

// runSum adds up runs of commands, with their output in bytes.
type runSum struct{ runs, in, out int }

func (r *runSum) add(c store.CommandRow) {
	r.runs++
	r.in += c.InputBytes
	r.out += c.OutBytes
}

func (r runSum) saved() int { return r.in - r.out }

func (r runSum) percent() float64 {
	if r.in == 0 {
		return 0
	}
	return float64(r.saved()) / float64(r.in) * 100
}

func (r runSum) text(cfg config.Config) string {
	sizes := util.FormatNumber(util.BytesToTokens(r.in)) + " → " + util.FormatNumber(util.BytesToTokens(r.out)) + " tokens   "
	if r.saved() < 0 {
		return sizes + "net: tok added ~" + util.FormatNumber(util.BytesToTokens(-r.saved())) + " tokens"
	}
	worth := float64(util.BytesToTokens(r.saved())) / 1000 * cfg.TokenPricePer1k
	return sizes + "saved " + util.Percent(r.percent(), 0) + "  (~" + util.Dollar(worth) + ")"
}

func gainSummaryView(s *store.Store, cfg config.Config) string {
	var today, week, all runSum
	todayByType, weekByType := newGroups[runSum](), newGroups[runSum]()
	for _, r := range s.ReadCommands() {
		all.add(r)
		if util.WithinDays(r.Timestamp, 7) {
			week.add(r)
			if r.InputBytes > 0 { // a command without output leaves nothing to save
				weekByType.get(r.CmdType).add(r)
			}
		}
		if util.WithinDays(r.Timestamp, 1) {
			today.add(r)
			todayByType.get(r.CmdType).add(r)
		}
	}
	lines := []string{
		"tok savings - shorter command output",
		strings.Repeat("═", 58),
		"Today:        " + today.text(cfg),
		"Last 7 days:  " + week.text(cfg),
		"All time:     " + all.text(cfg),
		"",
		"Top commands today:",
	}
	mostRuns := func(g *orderedGroups[runSum]) []groupEntry[runSum] {
		types := g.entries()
		sort.SliceStable(types, func(i, j int) bool { return types[i].val.runs > types[j].val.runs })
		return types
	}
	if today.runs == 0 {
		lines = append(lines, "  (no data yet)")
	}
	for _, t := range head(mostRuns(todayByType), 8) {
		lines = append(lines, fmt.Sprintf("  %-20s %5s  %d %s", t.key, util.Percent(t.val.percent(), 0), t.val.runs, plural(t.val.runs, "run", "runs")))
	}

	var little []string
	for _, t := range mostRuns(weekByType) {
		if t.val.percent() < 1 {
			little = append(little, fmt.Sprintf("%s (×%d)", t.key, t.val.runs))
		}
	}
	if len(little) > 0 {
		lines = append(lines, "", "Little or no savings (last 7 days):", "  "+strings.Join(head(little, 5), "  "),
			"  → tok discover shows what else puts out a lot")
	}
	return strings.Join(append(lines, "", "Estimates: 4 bytes count as one token, "+price{perToken: cfg.TokenPricePer1k / 1000}.String()+"."), "\n")
}

func gainGraphView(s *store.Store) string {
	byDay := newGroups[int]()
	for _, r := range s.ReadCommands() {
		if util.WithinDays(r.Timestamp, 30) {
			*byDay.get(util.LocalDay(r.Timestamp)) += r.Net()
		}
	}
	return graph("Daily savings (last 30 days, bytes):", byDay)
}

func gainHistoryView(s *store.Store) string {
	rows := reversed(tail(s.ReadCommands(), 20))
	if len(rows) == 0 {
		return "No history yet."
	}
	lines := []string{"Last 20 commands (bytes before and after):", ""}
	for _, r := range rows {
		lines = append(lines, fmt.Sprintf("  %s  %-20s %9s → %9s  %5s", util.LocalTime(r.Timestamp), r.CmdType,
			util.FormatNumber(r.InputBytes), util.FormatNumber(r.OutBytes), util.Percent(r.NetPct(), 0)))
	}
	return strings.Join(lines, "\n")
}

func gainDailyView(s *store.Store) string {
	byDay := newGroups[runSum]()
	for _, r := range s.ReadCommands() {
		byDay.get(util.LocalDay(r.Timestamp)).add(r)
	}
	days := newestFirst(byDay)
	if len(days) == 0 {
		return "No data yet."
	}
	header := fmt.Sprintf("%-10s %6s %13s %13s %13s %6s", "Day", "Runs", "Before", "After", "Saved", "%")
	rule := strings.Repeat("─", len(header))
	lines := []string{"Daily savings in bytes (last 30 days with commands)", rule, header, rule}
	for _, d := range days {
		lines = append(lines, fmt.Sprintf("%-10s %6d %13s %13s %13s %6s", d.key, d.val.runs, util.FormatNumber(d.val.in),
			util.FormatNumber(d.val.out), util.FormatNumber(d.val.saved()), util.Percent(d.val.percent(), 0)))
	}
	return strings.Join(lines, "\n")
}
