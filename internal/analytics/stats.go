package analytics

import (
	"fmt"
	"sort"
	"strconv"
	"strings"

	"github.com/Kevalgor12/tok-proxy/internal/store"
	"github.com/Kevalgor12/tok-proxy/internal/util"
)

type StatsArgs struct {
	Model   string
	Daily   bool
	Weekly  bool
	Monthly bool
	Graph   bool
	Export  string // "json" | "csv"
}

// RunStats reports AI token consumption. Views: summary (default), per-period tables,
// a daily graph, and JSON/CSV exports.
func RunStats(s *store.Store, args StatsArgs) string {
	switch {
	case args.Export == "json":
		return statsExportJSON(s, args)
	case args.Export == "csv":
		return statsExportCSV(s, args)
	case args.Graph:
		return statsGraphView(s, args)
	case args.Daily:
		return statsPeriodView(s, args, "day")
	case args.Weekly:
		return statsPeriodView(s, args, "week")
	case args.Monthly:
		return statsPeriodView(s, args, "month")
	default:
		return statsSummaryView(s, args)
	}
}

// statsSelectRows returns the records of the models asked for, from the last days or, when
// days is 0, from any time. The newest come first.
func statsSelectRows(s *store.Store, args StatsArgs, days int) []store.AIUsageRecord {
	needle := strings.ToLower(args.Model)
	out := []store.AIUsageRecord{} // non-nil so the JSON export renders [] not null
	for _, r := range s.ReadAIUsage() {
		if args.Model != "" && !strings.Contains(strings.ToLower(r.Model), needle) {
			continue
		}
		if days > 0 && !util.WithinDays(r.Timestamp, days) {
			continue
		}
		out = append(out, r)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Timestamp > out[j].Timestamp })
	return out
}

func sumUsage(rows []store.AIUsageRecord) (sum usageSum) {
	for _, r := range rows {
		sum.add(r)
	}
	return sum
}

// usageHead and usageRow are the lines of a table of AI usage.
func usageHead(label string) string {
	return fmt.Sprintf("%-13s %11s %11s %14s %13s %10s", label, "Input", "Output", "Cache reads", "Cache writes", "Cost")
}

func usageRow(label string, u usageSum) string {
	return fmt.Sprintf("%-13s %11s %11s %14s %13s %10s", label, util.FormatNumber(u.input), util.FormatNumber(u.output),
		util.FormatNumber(u.cacheRead), util.FormatNumber(u.cacheWrite), u.costText())
}

var usageRule = strings.Repeat("─", len(usageHead("")))

func statsSummaryView(s *store.Store, args StatsArgs) string {
	month := statsSelectRows(s, args, 30)
	newest := statsSelectRows(s, args, 0)
	if len(newest) == 0 {
		return noUsage
	}
	total := sumUsage(month)
	lines := []string{
		"AI token consumption",
		usageRule,
		usageHead("Period"),
		usageRow("Today", sumUsage(statsSelectRows(s, args, 1))),
		usageRow("Last 7 days", sumUsage(statsSelectRows(s, args, 7))),
		usageRow("Last 30 days", total),
	}
	if total.unpriced {
		lines = append(lines, "", costHint)
	}

	models := newGroups[usageSum]()
	for _, r := range month {
		models.get(r.Model).add(r)
	}
	byTokens := models.entries()
	tokens := func(u usageSum) int { return u.input + u.output }
	sort.SliceStable(byTokens, func(i, j int) bool { return tokens(*byTokens[i].val) > tokens(*byTokens[j].val) })
	if len(byTokens) > 0 {
		lines = append(lines, "", "Models used (last 30 days):")
	}
	for _, m := range head(byTokens, 10) {
		share := 0.0
		if all := tokens(total); all > 0 {
			share = float64(tokens(*m.val)) / float64(all) * 100
		}
		lines = append(lines, fmt.Sprintf("  %-28s %11s tokens %5s  %s",
			m.key, util.FormatNumber(tokens(*m.val)), util.Percent(share, 0), m.val.costText()))
	}

	if cached := total.cacheRead + total.cacheWrite; cached > 0 {
		lines = append(lines, "",
			"Prompt cache (last 30 days): "+util.Percent(float64(total.cacheRead)/float64(cached)*100, 1)+" of the cached tokens were reads.")
	}
	lines = append(lines, "", fmt.Sprintf("Newest record: %s, from %s.", util.RelativeTime(newest[0].Timestamp), newest[0].Source))
	return strings.Join(lines, "\n")
}

func statsPeriodView(s *store.Store, args StatsArgs, period string) string {
	rows := statsSelectRows(s, args, 0)
	if len(rows) == 0 {
		return noUsage
	}
	groups := newGroups[usageSum]()
	for _, r := range rows {
		groups.get(periodKey(r.Timestamp, period)).add(r)
	}
	lines := []string{"AI usage by " + period, usageRule, usageHead(period)}
	unpriced := false
	for _, g := range newestFirst(groups) {
		lines = append(lines, usageRow(g.key, *g.val))
		unpriced = unpriced || g.val.unpriced
	}
	if unpriced {
		lines = append(lines, "", costHint)
	}
	return strings.Join(lines, "\n")
}

func statsGraphView(s *store.Store, args StatsArgs) string {
	byDay := newGroups[int]()
	for _, r := range statsSelectRows(s, args, 30) {
		*byDay.get(util.LocalDay(r.Timestamp)) += r.InputTokens + r.OutputTokens
	}
	return graph("Input and output tokens for each day (last 30 days):", byDay)
}

func statsExportJSON(s *store.Store, args StatsArgs) string {
	return jsonPretty(statsSelectRows(s, args, 0))
}

func statsExportCSV(s *store.Store, args StatsArgs) string {
	rows := statsSelectRows(s, args, 0)
	lines := []string{strings.Join([]string{
		"timestamp", "session_id", "model", "source",
		"input_tokens", "output_tokens", "cache_write_tokens", "cache_read_tokens",
		"cost_usd", "day", "week", "month", "total_tokens",
	}, ",")}
	for _, r := range rows {
		total := r.InputTokens + r.OutputTokens + r.CacheWriteTokens + r.CacheReadTokens
		lines = append(lines, strings.Join([]string{
			r.Timestamp,
			util.EscapeCsv(r.SessionID),
			util.EscapeCsv(r.Model),
			util.EscapeCsv(r.Source),
			strconv.Itoa(r.InputTokens),
			strconv.Itoa(r.OutputTokens),
			strconv.Itoa(r.CacheWriteTokens),
			strconv.Itoa(r.CacheReadTokens),
			jsNumber(r.CostUSD),
			util.LocalDay(r.Timestamp),
			util.LocalWeek(r.Timestamp),
			util.LocalMonth(r.Timestamp),
			strconv.Itoa(total),
		}, ","))
	}
	return strings.Join(lines, "\n")
}
