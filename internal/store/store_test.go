package store

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/Kevalgor12/tok-proxy/internal/util"
)

// Some tests read files that are broken on purpose. That must not show up in the error log of
// whoever runs them.
func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "tok-store")
	if err != nil {
		panic(err)
	}
	os.Setenv("TOK_HOME", dir)
	code := m.Run()
	os.RemoveAll(dir)
	os.Exit(code)
}

func TestCommandsRoundTrip(t *testing.T) {
	s := newStore(t.TempDir())
	s.AppendCommand(CommandRow{Timestamp: "2026-01-01T00:00:00.000Z", CmdType: "git status", InputBytes: 100, OutBytes: 10, SavedBytes: 90, SavingsPct: 90})
	s.AppendCommand(CommandRow{Timestamp: "2026-01-01T00:01:00.000Z", CmdType: "ls", InputBytes: 50, OutBytes: 20, SavedBytes: 30, SavingsPct: 60})

	rows := s.ReadCommands()
	if len(rows) != 2 {
		t.Fatalf("ReadCommands len = %d, want 2", len(rows))
	}
	if rows[0].CmdType != "git status" || rows[1].SavedBytes != 30 {
		t.Errorf("unexpected rows: %+v", rows)
	}
	if c, _ := s.RowCounts(); c.Commands != 2 {
		t.Errorf("RowCounts.Commands = %d, want 2", c.Commands)
	}
}

// A row stays a line of its own after one that a full disk cut short.
func TestRowAfterHalfALine(t *testing.T) {
	s := newStore(t.TempDir())
	s.AppendCommand(CommandRow{CmdType: "ls"})
	f, err := os.OpenFile(s.commandsFile, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	f.WriteString(`{"cmd_type":"gi`)
	f.Close()
	s.AppendCommand(CommandRow{CmdType: "grep"})
	s.AppendCommand(CommandRow{CmdType: "find"})
	if rows := s.ReadCommands(); len(rows) != 3 || rows[1].CmdType != "grep" || rows[2].CmdType != "find" {
		t.Errorf("rows = %+v", rows)
	}
}

func TestReplaceAIUsage(t *testing.T) {
	s := newStore(t.TempDir())
	row := func(source, session, ts string, tokens int) AIUsageRecord {
		return AIUsageRecord{Timestamp: ts, Source: source, SessionID: session, Model: "opus", InputTokens: tokens}
	}
	total := func() (n int) {
		for _, r := range s.ReadAIUsage() {
			n += r.InputTokens
		}
		return n
	}
	s.AppendAIUsage(row(FromUser, "u", "2026-01-01T12:00:00.000Z", 1))
	s.AppendAIUsage(row(FromClaudeCode, "one", "2026-01-01T12:00:00.000Z", 10)) // counted three times
	s.AppendAIUsage(row(FromClaudeCode, "one", "2026-01-01T12:00:01.000Z", 10))
	s.AppendAIUsage(row(FromClaudeCode, "one", "2026-01-01T12:00:02.000Z", 10))
	s.AppendAIUsage(row(FromClaudeCode, "gone", "2026-01-02T12:00:00.000Z", 100))

	fresh := []AIUsageRecord{row(FromClaudeCode, "one", "2026-01-01T12:00:00.000Z", 12), row(FromClaudeCode, "two", "2026-01-03T12:00:00.000Z", 1000)}
	added, err := s.ReplaceAIUsage(fresh, func(r AIUsageRecord) bool { return r.Source == FromClaudeCode && r.SessionID == "one" })
	if err != nil || added != 1 {
		t.Errorf("added %d, %v", added, err)
	}
	if got := total(); got != 1+12+100+1000 {
		t.Errorf("tokens = %d, rows %+v", got, s.ReadAIUsage())
	}

	// ccusage counts the same tokens again, so its records win on the days they cover.
	noon := util.IsoAt(time.Date(2026, 1, 1, 12, 0, 0, 0, time.Local))
	if _, err := s.ReplaceAIUsage([]AIUsageRecord{row(FromCcusage, CcusageDay+util.LocalDay(noon), noon, 5)}, func(AIUsageRecord) bool { return false }); err != nil {
		t.Fatal(err)
	}
	if got := total(); got != 1+5+100+1000 {
		t.Errorf("tokens with ccusage = %d, rows %+v", got, s.ReadAIUsage())
	}
	if c, _ := s.RowCounts(); c.AIUsage != 5 {
		t.Errorf("rows in the file = %d, want 5", c.AIUsage)
	}
}

func TestFilesAreForTheUserAlone(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows has no such modes")
	}
	dir := filepath.Join(t.TempDir(), "tok")
	s := newStore(dir)
	s.AppendCommand(CommandRow{CmdType: "ls"})
	s.AppendAIUsage(AIUsageRecord{Model: "opus"})
	s.SetMeta("k", "v")
	s.SaveCacheEntry(CacheRow{CacheKey: "a"}, 0, "")
	if info, _ := os.Stat(dir); info.Mode().Perm() != 0o700 {
		t.Errorf("folder mode = %v", info.Mode())
	}
	files, _ := os.ReadDir(dir)
	if len(files) != 4 {
		t.Errorf("files = %v", files)
	}
	for _, f := range files {
		if info, _ := f.Info(); info.Mode().Perm() != 0o600 {
			t.Errorf("%s has mode %v", f.Name(), info.Mode())
		}
	}
}

func TestMetaAndCache(t *testing.T) {
	s := newStore(t.TempDir())
	s.SetMeta("k", "v")
	if v, ok := s.GetMeta("k"); !ok || v != "v" {
		t.Errorf("GetMeta = %q, %v", v, ok)
	}

	s.SaveCacheEntry(CacheRow{CacheKey: "a", CmdType: "git status", OutputHash: "h", FilteredBytes: 10, FirstSeen: "t", LastSeen: "t"}, 0, "")
	s.BumpCacheHit("a", "t2", 7)
	if e, ok := s.GetCacheEntry("a"); !ok || e.HitCount != 1 || e.LastSeen != "t2" {
		t.Errorf("cache entry after bump = %+v ok=%v", e, ok)
	}
	if st := s.CacheStats(); st.Entries != 1 || st.Hits != 1 || st.SavedBytes != 7 {
		t.Errorf("CacheStats = %+v", st)
	}
	// Later sizes of the output don't change what earlier markers saved.
	e, _ := s.GetCacheEntry("a")
	e.FilteredBytes = 1000
	s.SaveCacheEntry(e, 0, "")
	if st := s.CacheStats(); st.SavedBytes != 7 {
		t.Errorf("CacheStats after a longer output = %+v", st)
	}
}

func TestDamagedFiles(t *testing.T) {
	dir := t.TempDir()
	for _, content := range []string{"null", "[]", "", "{", "\"x\""} {
		for _, name := range []string{"meta.json", "cache.json", "sessions.json"} {
			if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		s := newStore(dir)
		s.SetMeta("k", "v")
		s.SaveCacheEntry(CacheRow{CacheKey: "a"}, 0, "")
		s.RecordSessionReset("one", time.Now())
		s = newStore(dir)
		_, meta := s.GetMeta("k")
		_, entry := s.GetCacheEntry("a")
		_, reset := s.SessionReset("one")
		if !meta || !entry || !reset {
			t.Errorf("after %q: meta %v, cache %v, sessions %v", content, meta, entry, reset)
		}
	}
}

// A file that can't be read right now keeps its content.
func TestUnreadableFilesStayAsTheyAre(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"meta.json", "cache.json", "sessions.json"} {
		if err := os.Mkdir(filepath.Join(dir, name), 0o700); err != nil { // reading a folder fails
			t.Fatal(err)
		}
	}
	s := newStore(dir)
	s.SetMeta("k", "v")
	s.SaveCacheEntry(CacheRow{CacheKey: "a"}, 0, "")
	s.RecordSessionReset("one", time.Now())
	for name := range s.frozen {
		if info, err := os.Stat(name); err != nil || !info.IsDir() || !s.frozen[name] {
			t.Errorf("%s was replaced: %v", name, err)
		}
	}
	if len(s.frozen) != 3 {
		t.Errorf("frozen = %v", s.frozen)
	}
	if _, ok := s.SessionReset("two"); !ok {
		t.Error("without the sessions file, the conversation may have been cleared")
	}
}

func TestSaveCacheEntryPrunesAndKeepsStats(t *testing.T) {
	s := newStore(t.TempDir())
	s.SaveCacheEntry(CacheRow{CacheKey: "old", OutputHash: "h", FilteredBytes: 100, HitCount: 3, ShownAt: "2026-01-01T00:00:00.000Z", LastSeen: "2026-01-01T00:00:00.000Z"}, 0, "")
	s.SaveCacheEntry(CacheRow{CacheKey: "legacy", OutputHash: "h", FilteredBytes: 50, HitCount: 1, LastSeen: "2026-01-01T00:00:00.000Z"}, 0, "")
	s.SaveCacheEntry(CacheRow{CacheKey: "new", OutputHash: "h", FilteredBytes: 10, ShownAt: "2026-06-01T00:00:00.000Z", LastSeen: "2026-06-01T00:00:00.000Z"}, 100, "2026-05-01T00:00:00.000Z")
	if _, ok := s.GetCacheEntry("old"); ok {
		t.Error("expired row kept")
	}
	if _, ok := s.GetCacheEntry("legacy"); ok {
		t.Error("row with no shown time kept")
	}
	if st := s.CacheStats(); st.Entries != 1 || st.Hits != 4 || st.SavedBytes != 350 {
		t.Errorf("stats after pruning = %+v, want 1 entry, 4 hits, 350 bytes", st)
	}
	reopened := newStore(s.Dir)
	if st := reopened.CacheStats(); st.Hits != 4 {
		t.Errorf("retired hits not persisted: %+v", st)
	}
	if n := reopened.ClearCache(); n != 1 {
		t.Errorf("cleared %d, want 1", n)
	}
	if st := reopened.CacheStats(); st.Hits != 0 || st.Entries != 0 {
		t.Errorf("clear should reset stats: %+v", st)
	}
}

func TestSaveCacheEntryCapsEntries(t *testing.T) {
	s := newStore(t.TempDir())
	for i, ts := range []string{"2026-01-01T00:00:01.000Z", "2026-01-01T00:00:02.000Z", "2026-01-01T00:00:03.000Z"} {
		s.SaveCacheEntry(CacheRow{CacheKey: string(rune('a' + i)), ShownAt: ts, LastSeen: ts}, 2, "")
	}
	if _, ok := s.GetCacheEntry("a"); ok {
		t.Error("oldest row should be dropped past the cap")
	}
	if _, ok := s.GetCacheEntry("c"); !ok {
		t.Error("newest row missing")
	}
}

func TestSetMetaSkipsUnchangedWrites(t *testing.T) {
	s := newStore(t.TempDir())
	s.SetMeta("k", "v")
	info1, _ := os.Stat(s.metaFile)
	os.Remove(s.metaFile)
	s.SetMeta("k", "v")
	if _, err := os.Stat(s.metaFile); err == nil || info1 == nil {
		t.Error("unchanged value should not rewrite meta.json")
	}
}

func TestPersistsAcrossReopen(t *testing.T) {
	dir := t.TempDir()
	s1 := newStore(dir)
	s1.AppendCommand(CommandRow{Timestamp: "2026-01-01T00:00:00.000Z", CmdType: "ls"})
	s1.SetMeta("install_at", "then")

	s2 := newStore(dir) // fresh instance, same directory
	if got := len(s2.ReadCommands()); got != 1 {
		t.Errorf("reopened commands = %d, want 1", got)
	}
	if v, _ := s2.GetMeta("install_at"); v != "then" {
		t.Errorf("reopened meta install_at = %q, want %q", v, "then")
	}
}

// Records that tok can't read stay, and a file that it can't read keeps all of them.
func TestReplaceAIUsageLosesNothing(t *testing.T) {
	s := newStore(t.TempDir())
	if err := os.WriteFile(s.aiUsageFile, []byte("not JSON\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	all := func(AIUsageRecord) bool { return true }
	if added, err := s.ReplaceAIUsage([]AIUsageRecord{{Source: FromClaudeCode, Model: "opus"}}, all); added != 1 || err != nil {
		t.Errorf("added %d, %v", added, err)
	}
	if data, _ := os.ReadFile(s.aiUsageFile); !strings.HasPrefix(string(data), "not JSON\n{") {
		t.Errorf("file = %s", data)
	}

	s = newStore(t.TempDir())
	if err := os.Mkdir(s.aiUsageFile, 0o700); err != nil { // reading a folder fails
		t.Fatal(err)
	}
	if _, err := s.ReplaceAIUsage(nil, all); err == nil {
		t.Error("replaced records that it could not read")
	}
	if _, err := s.RowCounts(); err == nil {
		t.Error("counted the rows of a file that it could not read")
	}
}
