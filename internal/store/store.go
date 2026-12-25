// Package store is tok's zero-dependency local store. No database, no native modules -
// just files under ~/.tok:
//
//	commands.ndjson   append-only log of filtered-command savings (one JSON per line)
//	ai_usage.ndjson   AI token usage, imported or added by hand
//	meta.json         small key/value bag (versions, timestamps)
//	cache.json        output-cache index (unchanged-detection metadata, no payloads)
//	sessions.json     when each agent session was last compacted or cleared
//
// Event logs are append-only (fast hot path); analytics read them back and aggregate.
// meta/cache are tiny and rewritten atomically (temp file + rename).
package store

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/Kevalgor12/tok-proxy/internal/constants"
	"github.com/Kevalgor12/tok-proxy/internal/util"
)

// On-disk field names are snake_case to match the existing data files.

type CommandRow struct {
	Timestamp  string  `json:"timestamp"`
	CmdType    string  `json:"cmd_type"`
	InputBytes int     `json:"input_bytes"`
	OutBytes   int     `json:"out_bytes"`
	SavedBytes int     `json:"saved_bytes"`
	SavingsPct float64 `json:"savings_pct"`
	ExecMs     int     `json:"exec_ms"`
}

// Net is what tok actually saved on a run: bytes in minus bytes printed. It goes negative
// when tok's output came out longer than the command's own. Older rows clamped that case to
// zero in saved_bytes, so reports total Net instead of SavedBytes.
func (r CommandRow) Net() int { return r.InputBytes - r.OutBytes }

// NetPct is Net as a percentage of the input, or 0 when the command printed nothing.
func (r CommandRow) NetPct() float64 {
	if r.InputBytes <= 0 {
		return 0
	}
	return float64(r.Net()) / float64(r.InputBytes) * 100
}

type AIUsageRecord struct {
	Timestamp        string  `json:"timestamp"`
	SessionID        string  `json:"session_id"`
	Model            string  `json:"model"`
	Source           string  `json:"source"`
	InputTokens      int     `json:"input_tokens"`
	OutputTokens     int     `json:"output_tokens"`
	CacheWriteTokens int     `json:"cache_write_tokens"`
	CacheReadTokens  int     `json:"cache_read_tokens"`
	CostUSD          float64 `json:"cost_usd"`
}

type CacheRow struct {
	CacheKey      string `json:"cache_key"`
	CmdType       string `json:"cmd_type"`
	OutputHash    string `json:"output_hash"`
	FilteredBytes int    `json:"filtered_bytes"`
	HitCount      int    `json:"hit_count"`
	FirstSeen     string `json:"first_seen"`
	LastSeen      string `json:"last_seen"`
	// ShownAt is when the full output was last printed, Session the agent session it was
	// printed to, and Streak how many markers have pointed back at it since then.
	ShownAt string `json:"shown_at,omitempty"`
	Session string `json:"session,omitempty"`
	Streak  int    `json:"streak,omitempty"`
	// SavedBytes is what the markers saved. Earlier versions didn't record it.
	SavedBytes int `json:"saved_bytes,omitempty"`
}

// saved returns what the markers saved, estimated for a row of an earlier version.
func (r CacheRow) saved() int {
	if r.SavedBytes == 0 {
		return r.HitCount * r.FilteredBytes
	}
	return r.SavedBytes
}

type Counts struct {
	Commands int
	AIUsage  int
}

type CacheStatsResult struct {
	Entries    int
	Hits       int
	SavedBytes int
}

type Store struct {
	Dir          string
	commandsFile string
	aiUsageFile  string
	metaFile     string
	cacheFile    string
	sessionsFile string

	// Lazy in-memory caches; nil until first use (nil = not loaded).
	meta  map[string]string
	cache map[string]CacheRow
	// frozen holds the files that exist but could not be read. Writing them back would lose
	// what is in them.
	frozen map[string]bool
}

func newStore(dir string) *Store {
	util.EnsureDir(dir)
	return &Store{
		Dir:          dir,
		commandsFile: filepath.Join(dir, "commands.ndjson"),
		aiUsageFile:  filepath.Join(dir, "ai_usage.ndjson"),
		metaFile:     filepath.Join(dir, "meta.json"),
		cacheFile:    filepath.Join(dir, "cache.json"),
		sessionsFile: filepath.Join(dir, "sessions.json"),
		frozen:       map[string]bool{},
	}
}

var cached *Store

// Open returns the process-wide store, stamping version + install time on first use. It
// opens a fresh store if the data directory changed (TOK_HOME switched, as in tests).
func Open() *Store {
	dir := util.DataDir()
	if cached != nil && cached.Dir == dir {
		return cached
	}
	s := newStore(dir)
	s.SetMeta("tok_version", constants.Version)
	if _, ok := s.GetMeta("install_at"); !ok {
		s.SetMeta("install_at", util.NowIso())
	}
	cached = s
	return s
}

// DataDir is the store's directory, reported by `tok doctor`.
func DataDir() string { return util.DataDir() }

// ---- NDJSON event logs -----------------------------------------------------

// readFile reads a file, and nothing from one that doesn't exist. Windows refuses for a moment
// while another tok replaces the file, so it tries more than once.
func readFile(file string) ([]byte, error) {
	data, err := os.ReadFile(file)
	for i := 0; err != nil && !errors.Is(err, fs.ErrNotExist) && i < 10; i++ {
		time.Sleep(10 * time.Millisecond)
		data, err = os.ReadFile(file)
	}
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		util.AppendErrorLog("store.read", err)
	}
	return data, err
}

func readNdjson[T any](file string) []T {
	data, _ := readFile(file)
	var out []T
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		var row T
		if json.Unmarshal([]byte(line), &row) == nil {
			out = append(out, row)
		}
		// a torn/partial line is skipped rather than fatal
	}
	return out
}

func appendNdjson(file string, row any) error {
	b, err := json.Marshal(row)
	if err != nil {
		return err
	}
	f, err := os.OpenFile(file, os.O_APPEND|os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return err
	}
	// A full disk may have left half a line at the end. The row must not become a part of it.
	if info, err := f.Stat(); err == nil && info.Size() > 0 {
		last := make([]byte, 1)
		if _, err := f.ReadAt(last, info.Size()-1); err == nil && last[0] != '\n' {
			b = append([]byte{'\n'}, b...)
		}
	}
	_, err = f.Write(append(b, '\n'))
	return errors.Join(err, f.Close())
}

func (s *Store) ReadCommands() []CommandRow { return readNdjson[CommandRow](s.commandsFile) }

// AppendCommand records a command. A failure only goes to the error log.
func (s *Store) AppendCommand(row CommandRow) {
	if err := appendNdjson(s.commandsFile, row); err != nil {
		util.AppendErrorLog("store.append", err)
	}
}

func (s *Store) AppendAIUsage(row AIUsageRecord) error { return appendNdjson(s.aiUsageFile, row) }

// The sources of AI usage records.
const (
	FromClaudeCode = "claude-code"
	FromCcusage    = "ccusage"
	FromUser       = "manual"
)

// CcusageDay comes before the day in the session ID of a record from ccusage.
const CcusageDay = "ccusage-"

// ReadAIUsage returns the AI usage records. ccusage counts the same tokens as Claude Code's
// logs and also knows the cost, so on a day that has its records the others are left out.
func (s *Store) ReadAIUsage() []AIUsageRecord {
	all := readNdjson[AIUsageRecord](s.aiUsageFile)
	covered := ccusageDays(all)
	return slices.DeleteFunc(all, func(r AIUsageRecord) bool {
		return r.Source == FromClaudeCode && covered[util.LocalDay(r.Timestamp)]
	})
}

// CcusageDays returns the days that have records from ccusage.
func (s *Store) CcusageDays() map[string]bool {
	return ccusageDays(readNdjson[AIUsageRecord](s.aiUsageFile))
}

func ccusageDays(all []AIUsageRecord) map[string]bool {
	days := map[string]bool{}
	for _, r := range all {
		if r.Source == FromCcusage {
			days[strings.TrimPrefix(r.SessionID, CcusageDay)] = true
		}
	}
	return days
}

// ReplaceAIUsage writes rows in the place of the records that old picks, and returns how many
// of them are new. Lines that tok can't read stay in the file.
func (s *Store) ReplaceAIUsage(rows []AIUsageRecord, old func(AIUsageRecord) bool) (added int, err error) {
	data, err := readFile(s.aiUsageFile)
	if err != nil {
		return 0, err
	}
	id := func(r AIUsageRecord) string {
		return r.Source + "|" + r.Timestamp + "|" + r.Model
	}
	known := map[string]bool{}
	var out bytes.Buffer
	for _, line := range bytes.Split(data, []byte("\n")) {
		var r AIUsageRecord
		if line = bytes.TrimSpace(line); len(line) == 0 {
			continue
		}
		if json.Unmarshal(line, &r) == nil {
			known[id(r)] = true
			if old(r) {
				continue
			}
		}
		out.Write(append(line, '\n'))
	}
	for _, r := range rows {
		line, err := json.Marshal(r)
		if err != nil {
			return 0, err
		}
		out.Write(append(line, '\n'))
		if !known[id(r)] {
			added++
		}
	}
	return added, util.ReplaceFile(s.aiUsageFile, out.Bytes())
}

func countLines(file string) (n int, err error) {
	data, err := readFile(file)
	for _, line := range bytes.Split(data, []byte("\n")) {
		if len(bytes.TrimSpace(line)) > 0 {
			n++
		}
	}
	return n, err
}

func (s *Store) RowCounts() (c Counts, err error) {
	if c.Commands, err = countLines(s.commandsFile); err != nil {
		return c, err
	}
	c.AIUsage, err = countLines(s.aiUsageFile)
	return c, err
}

// ---- meta ------------------------------------------------------------------

func (s *Store) loadMeta() map[string]string {
	if s.meta == nil {
		s.meta, _ = readJSON[string](s, s.metaFile)
	}
	return s.meta
}

func (s *Store) GetMeta(key string) (string, bool) {
	v, ok := s.loadMeta()[key]
	return v, ok
}

// SetMeta stores a value. meta.json is only rewritten when the value actually changes.
func (s *Store) SetMeta(key, value string) {
	m := s.loadMeta()
	if old, ok := m[key]; ok && old == value {
		return
	}
	m[key] = value
	s.writeJSON(s.metaFile, m)
}

// ---- output cache index ----------------------------------------------------

func (s *Store) loadCache() map[string]CacheRow {
	if s.cache == nil {
		s.cache, _ = readJSON[CacheRow](s, s.cacheFile)
	}
	return s.cache
}

func (s *Store) saveCache() {
	if s.cache != nil {
		s.writeJSON(s.cacheFile, s.cache)
	}
}

func (s *Store) GetCacheEntry(key string) (CacheRow, bool) {
	e, ok := s.loadCache()[key]
	return e, ok
}

// SaveCacheEntry stores a row and writes the cache once. Rows whose output was last shown
// before cutoff can no longer produce a marker, so they are dropped, and so are the oldest
// rows past maxEntries (0 means no limit). The hits of dropped rows are added to running
// totals, which keeps the cache stats complete.
func (s *Store) SaveCacheEntry(row CacheRow, maxEntries int, cutoff string) {
	c := s.loadCache()
	c[row.CacheKey] = row
	var dropped []CacheRow
	if cutoff != "" {
		for k, e := range c {
			if e.ShownAt < cutoff {
				dropped = append(dropped, e)
				delete(c, k)
			}
		}
	}
	if maxEntries > 0 && len(c) > maxEntries {
		keys := make([]string, 0, len(c))
		for k := range c {
			keys = append(keys, k)
		}
		sort.Slice(keys, func(i, j int) bool { return c[keys[i]].LastSeen < c[keys[j]].LastSeen })
		for _, k := range keys[:len(c)-maxEntries] {
			dropped = append(dropped, c[k])
			delete(c, k)
		}
	}
	s.saveCache()
	s.retireHits(dropped)
}

const (
	metaRetiredHits  = "cache_retired_hits"
	metaRetiredSaved = "cache_retired_saved_bytes"
)

func (s *Store) retireHits(rows []CacheRow) {
	hits, saved := 0, 0
	for _, e := range rows {
		hits += e.HitCount
		saved += e.saved()
	}
	if hits == 0 {
		return
	}
	m := s.loadMeta()
	m[metaRetiredHits] = strconv.Itoa(s.metaInt(metaRetiredHits) + hits)
	m[metaRetiredSaved] = strconv.Itoa(s.metaInt(metaRetiredSaved) + saved)
	s.writeJSON(s.metaFile, m)
}

func (s *Store) metaInt(key string) int {
	n, _ := strconv.Atoi(s.loadMeta()[key])
	return n
}

// BumpCacheHit records that a marker took the place of an output and saved that many bytes.
func (s *Store) BumpCacheHit(key, lastSeen string, saved int) {
	c := s.loadCache()
	e, ok := c[key]
	if !ok {
		return
	}
	e.SavedBytes = e.saved() + saved
	e.HitCount++
	e.Streak++
	e.LastSeen = lastSeen
	c[key] = e // map values are copies in Go - write the mutated struct back
	s.saveCache()
}

func (s *Store) CacheStats() CacheStatsResult {
	st := CacheStatsResult{Hits: s.metaInt(metaRetiredHits), SavedBytes: s.metaInt(metaRetiredSaved)}
	for _, e := range s.loadCache() {
		st.Entries++
		st.Hits += e.HitCount
		st.SavedBytes += e.saved()
	}
	return st
}

// RecordSessionReset notes that an agent session's conversation was compacted or cleared,
// so cache markers stop pointing at output shown before then.
func (s *Store) RecordSessionReset(session string, at time.Time) {
	m, _ := readJSON[string](s, s.sessionsFile)
	stale := util.IsoAt(at.Add(-7 * 24 * time.Hour))
	for k, v := range m {
		if v < stale {
			delete(m, k)
		}
	}
	m[session] = util.IsoAt(at)
	s.writeJSON(s.sessionsFile, m)
}

// SessionReset returns when a session's conversation was last compacted or cleared. When that
// can't be read, it may have been just now.
func (s *Store) SessionReset(session string) (string, bool) {
	m, ok := readJSON[string](s, s.sessionsFile)
	if !ok {
		return util.NowIso(), true
	}
	v, ok := m[session]
	return v, ok
}

func (s *Store) TopCacheEntries(limit int) []CacheRow {
	c := s.loadCache()
	rows := make([]CacheRow, 0, len(c))
	for _, e := range c {
		rows = append(rows, e)
	}
	sort.Slice(rows, func(i, j int) bool {
		if rows[i].HitCount != rows[j].HitCount {
			return rows[i].HitCount > rows[j].HitCount
		}
		return rows[i].LastSeen > rows[j].LastSeen
	})
	if limit < len(rows) {
		rows = rows[:limit]
	}
	return rows
}

// ClearCache empties the cache and resets its stats.
func (s *Store) ClearCache() int {
	n := len(s.loadCache())
	s.cache = map[string]CacheRow{}
	s.saveCache()
	m := s.loadMeta()
	if _, ok := m[metaRetiredHits]; ok {
		delete(m, metaRetiredHits)
		delete(m, metaRetiredSaved)
		s.writeJSON(s.metaFile, m)
	}
	return n
}

// ---- json helpers ----------------------------------------------------------

// readJSON reads a file that holds one JSON object. It isn't ok when the file exists but can't
// be read, which Windows refuses for a moment while another tok replaces the file. A file with
// something else in it counts as empty.
func readJSON[T any](s *Store, file string) (m map[string]T, ok bool) {
	data, err := readFile(file)
	ok = err == nil
	s.frozen[file] = !ok
	if json.Unmarshal(data, &m) != nil || m == nil {
		m = map[string]T{}
	}
	return m, ok
}

// writeJSON writes to a per-process temp file then renames over the target, so a
// reader never sees a half-written file and concurrent tok processes don't clobber each
// other's temp file.
func (s *Store) writeJSON(file string, obj any) {
	if s.frozen[file] {
		return
	}
	b, err := json.Marshal(obj)
	if err != nil {
		util.AppendErrorLog("store.write", err)
		return
	}
	tmp := fmt.Sprintf("%s.%d.tmp", file, os.Getpid())
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		util.AppendErrorLog("store.write", err)
		_ = os.Remove(tmp)
		return
	}
	if err := util.Rename(tmp, file); err != nil {
		util.AppendErrorLog("store.write", err)
		_ = os.Remove(tmp)
	}
}
