package analytics

import (
	"fmt"
	"strings"

	"github.com/Kevalgor12/tok-proxy/internal/config"
	"github.com/Kevalgor12/tok-proxy/internal/store"
	"github.com/Kevalgor12/tok-proxy/internal/util"
)

type EconArgs struct {
	Daily   bool
	Weekly  bool
	Monthly bool
	Export  string // "json" | "csv"
}

// RunEcon reports what the AI usage cost and what the tokens tok saved are worth.
func RunEcon(s *store.Store, cfg config.Config, args EconArgs) string {
	switch {
	case args.Export == "json":
		return econExportJSON(s, cfg)
	case args.Export == "csv":
		return econExportCSV(s)
	case args.Daily:
		return econPeriodView(s, cfg, "day")
	case args.Weekly:
		return econPeriodView(s, cfg, "week")
	case args.Monthly:
		return econPeriodView(s, cfg, "month")
	}
	return econSummaryView(s, cfg)
}

// econSum is the AI usage of a period and the bytes tok saved in it.
type econSum struct {
	usage usageSum
	saved int
}

func (e econSum) savedTokens() int { return e.saved / 4 }

// share is the part of the bill that the savings took off, for a period whose cost is known.
func (e econSum) share(p price) string {
	worth := float64(e.savedTokens()) * p.perToken
	if e.usage.unpriced || e.usage.cost <= 0 || worth <= 0 {
		return "-"
	}
	return util.Percent(worth/(e.usage.cost+worth)*100, 1)
}

func lastMonth(s *store.Store) (e econSum) {
	for _, r := range s.ReadAIUsage() {
		if util.WithinDays(r.Timestamp, 30) {
			e.usage.add(r)
		}
	}
	for _, r := range s.ReadCommands() {
		if util.WithinDays(r.Timestamp, 30) {
			e.saved += r.Net()
		}
	}
	return e
}

// price is what a token of new input costs.
type price struct {
	perToken float64
	known    bool // worked out from real costs
}

// inputPrice works the price out from the usage with a known cost, or takes the one in the
// config. Command output is new input the first time the model reads it.
func inputPrice(u usageSum, cfg config.Config) price {
	if u.cost > 0 && u.priced > 0 {
		return price{u.cost / u.priced, true}
	}
	return price{perToken: cfg.TokenPricePer1k / 1000}
}

func (p price) String() string {
	text := util.Dollar(p.perToken*1e6) + " per million tokens"
	if p.known {
		return text + ", worked out from what your AI usage cost"
	}
	return text + ", an assumed price (tokenPricePer1k in config.json)"
}

func econSummaryView(s *store.Store, cfg config.Config) string {
	month := lastMonth(s)
	u, p := month.usage, inputPrice(month.usage, cfg)
	row := func(label, value string) string { return fmt.Sprintf("  %-14s %15s", label, value) }
	lines := []string{"tok economics (last 30 days)", strings.Repeat("═", 58), "AI usage"}
	if u == (usageSum{}) {
		lines = append(lines, "  "+noUsage)
	} else {
		lines = append(lines,
			row("New input", util.FormatNumber(u.input))+" tokens",
			row("Output", util.FormatNumber(u.output))+" tokens",
			row("Cache reads", util.FormatNumber(u.cacheRead))+" tokens",
			row("Cache writes", util.FormatNumber(u.cacheWrite))+" tokens",
			row("Cost", u.costText()))
		if u.unpriced {
			lines = append(lines, "  "+costHint)
		}
	}
	lines = append(lines, "", "Saved by tok",
		row("Input", util.FormatNumber(month.savedTokens()))+" tokens",
		row("Worth", util.Dollar(float64(month.savedTokens())*p.perToken)))
	if share := month.share(p); share != "-" {
		lines = append(lines, row("Share of bill", share))
	}
	return strings.Join(append(lines, "", "Saved tokens count "+p.String()+"."), "\n")
}

func econGroups(s *store.Store, period string) *orderedGroups[econSum] {
	groups := newGroups[econSum]()
	for _, r := range s.ReadAIUsage() {
		groups.get(periodKey(r.Timestamp, period)).usage.add(r)
	}
	for _, r := range s.ReadCommands() {
		groups.get(periodKey(r.Timestamp, period)).saved += r.Net()
	}
	return groups
}

func econPeriodView(s *store.Store, cfg config.Config, period string) string {
	groups := econGroups(s, period)
	p := inputPrice(sumUsage(s.ReadAIUsage()), cfg)
	header := fmt.Sprintf("%-10s %10s %10s %7s %16s %14s", period, "Cost", "Saved", "Share", "Tokens in+out", "Saved tokens")
	rule := strings.Repeat("─", len(header))
	lines := []string{"Economics by " + period, rule, header, rule}
	unpriced := false
	for _, g := range newestFirst(groups) {
		u := g.val.usage
		cost := u.costText()
		if u == (usageSum{}) {
			cost = "-"
		}
		unpriced = unpriced || u.unpriced
		lines = append(lines, fmt.Sprintf("%-10s %10s %10s %7s %16s %14s", g.key, cost,
			util.Dollar(float64(g.val.savedTokens())*p.perToken), g.val.share(p),
			util.FormatNumber(u.input+u.output), util.FormatNumber(g.val.savedTokens())))
	}
	lines = append(lines, "", "Saved tokens count "+p.String()+".")
	if unpriced {
		lines = append(lines, costHint)
	}
	return strings.Join(lines, "\n")
}

func econExportJSON(s *store.Store, cfg config.Config) string {
	month := lastMonth(s)
	u, p := month.usage, inputPrice(month.usage, cfg)
	return jsonPretty(map[string]any{
		"period":              "last_30_days",
		"input_tokens":        u.input,
		"output_tokens":       u.output,
		"cache_write_tokens":  u.cacheWrite,
		"cache_read_tokens":   u.cacheRead,
		"cost_usd":            u.cost,
		"cost_complete":       !u.unpriced,
		"saved_bytes":         month.saved,
		"saved_tokens":        month.savedTokens(),
		"weighted_input_cpt":  p.perToken,
		"saved_usd_estimated": float64(month.savedTokens()) * p.perToken,
		"cost_estimated":      !p.known,
	})
}

// econExportCSV has one line for each day with AI usage or savings.
func econExportCSV(s *store.Store) string {
	days := econGroups(s, "day")
	lines := []string{"day,input_tokens,output_tokens,cache_write_tokens,cache_read_tokens,cost_usd,cost_complete,saved_bytes,saved_tokens"}
	for _, g := range newestFirst(days) {
		u := g.val.usage
		lines = append(lines, fmt.Sprintf("%s,%d,%d,%d,%d,%s,%t,%d,%d", g.key, u.input, u.output, u.cacheWrite, u.cacheRead,
			jsNumber(u.cost), !u.unpriced, g.val.saved, g.val.savedTokens()))
	}
	return strings.Join(lines, "\n")
}
