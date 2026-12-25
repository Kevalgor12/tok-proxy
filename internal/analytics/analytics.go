// Package analytics renders the reports about tok's savings and the AI usage: gain, stats,
// econ, session, and discover. Days, weeks, and months follow the user's time zone.
package analytics

import (
	"bytes"
	"encoding/json"
	"math"
	"sort"
	"strconv"
	"strings"

	"github.com/Kevalgor12/tok-proxy/internal/store"
	"github.com/Kevalgor12/tok-proxy/internal/util"
)

// usageSum adds up AI usage records.
type usageSum struct {
	input, output, cacheWrite, cacheRead int
	cost                                 float64
	priced                               float64 // tokens of the records with a cost, as new input
	unpriced                             bool    // whether a record doesn't say what it cost
}

func (u *usageSum) add(r store.AIUsageRecord) {
	u.input += r.InputTokens
	u.output += r.OutputTokens
	u.cacheWrite += r.CacheWriteTokens
	u.cacheRead += r.CacheReadTokens
	// The prices of other tokens, next to the price of new input.
	weight := float64(r.InputTokens) + 5*float64(r.OutputTokens) + 1.25*float64(r.CacheWriteTokens) + cacheReadWeight(r.Model)*float64(r.CacheReadTokens)
	if r.CostUSD > 0 {
		u.cost += r.CostUSD
		u.priced += weight
	} else if weight > 0 {
		u.unpriced = true
	}
}

// cacheReadWeight is the price of a cache read next to that of new input: 5% for the 5.6 models
// of Claude, and 10% for the ones before.
func cacheReadWeight(model string) float64 {
	if strings.Contains(model, "-5-6") {
		return 0.05
	}
	return 0.1
}

// costText shows the cost, with a plus sign when it isn't known for every record.
func (u usageSum) costText() string {
	switch {
	case !u.unpriced:
		return util.Dollar(u.cost)
	case u.cost == 0:
		return "unknown"
	}
	return util.Dollar(u.cost) + "+"
}

const (
	noUsage  = "No AI usage data yet. Import it with: tok usage ingest --ccusage (or --claude-code)"
	costHint = "The cost is not known for every record. Import it with: tok usage ingest --ccusage"
)

// periodKey returns the day, week, or month of a timestamp.
func periodKey(ts, period string) string {
	switch period {
	case "day":
		return util.LocalDay(ts)
	case "week":
		return util.LocalWeek(ts)
	}
	return util.LocalMonth(ts)
}

// graph draws one bar for each day.
func graph(title string, byDay *orderedGroups[int]) string {
	days := byDay.entries()
	if len(days) == 0 {
		return "No data yet."
	}
	sort.SliceStable(days, func(i, j int) bool { return days[i].key < days[j].key })
	most := 0
	for _, d := range days {
		most = max(most, *d.val)
	}
	lines := []string{title, ""}
	for _, d := range days {
		lines = append(lines, "  "+d.key+" "+bar(*d.val, most, 40)+" "+util.FormatNumber(*d.val))
	}
	return strings.Join(lines, "\n")
}

// orderedGroups is a map that remembers first-insertion order, so aggregations stay
// deterministic before an explicit sort is applied.
type orderedGroups[V any] struct {
	order []string
	m     map[string]*V
}

func newGroups[V any]() *orderedGroups[V] {
	return &orderedGroups[V]{m: map[string]*V{}}
}

// get returns the bucket for key, creating a zero one (and recording its order) on first use.
func (g *orderedGroups[V]) get(key string) *V {
	if v, ok := g.m[key]; ok {
		return v
	}
	v := new(V)
	g.m[key] = v
	g.order = append(g.order, key)
	return v
}

type groupEntry[V any] struct {
	key string
	val *V
}

func (g *orderedGroups[V]) entries() []groupEntry[V] {
	out := make([]groupEntry[V], len(g.order))
	for i, k := range g.order {
		out[i] = groupEntry[V]{key: k, val: g.m[k]}
	}
	return out
}

// newestFirst returns the last 30 periods of a report by day, week, or month.
func newestFirst[V any](g *orderedGroups[V]) []groupEntry[V] {
	all := g.entries()
	sort.SliceStable(all, func(i, j int) bool { return all[i].key > all[j].key })
	return head(all, 30)
}

func head[T any](s []T, n int) []T {
	if len(s) > n {
		return s[:n]
	}
	return s
}

func tail[T any](s []T, n int) []T {
	if len(s) > n {
		return s[len(s)-n:]
	}
	return s
}

func reversed[T any](s []T) []T {
	out := make([]T, len(s))
	for i, v := range s {
		out[len(s)-1-i] = v
	}
	return out
}

// bar renders a horizontal bar of block glyphs, scaled so max maps to width columns.
func bar(value, max, width int) string {
	if max <= 0 || value <= 0 {
		return ""
	}
	n := int(math.Round(float64(value) / float64(max) * float64(width)))
	return strings.Repeat("█", n)
}

// jsNumber formats a float for the CSV columns: plain decimal, no trailing zeros, and no
// exponent for the cost magnitudes tok deals with.
func jsNumber(f float64) string {
	return strconv.FormatFloat(f, 'f', -1, 64)
}

// jsonPretty marshals with a 2-space indent and no HTML escaping.
func jsonPretty(v any) string {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(v); err != nil {
		return ""
	}
	return strings.TrimRight(buf.String(), "\n")
}
