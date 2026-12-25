package cache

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

func TestIsCacheableAndKey(t *testing.T) {
	cfg := config.Defaults()
	if !IsCacheable("git status", cfg) {
		t.Error("git status should be cacheable")
	}
	if !IsCacheable("cat", cfg) {
		t.Error("cat should be cacheable")
	}
	if !IsCacheable("cat:file.go", cfg) {
		t.Error("cat:file.go should be cacheable via its head")
	}
	if IsCacheable("npm install", cfg) {
		t.Error("npm install must NOT be cacheable")
	}
	k1 := CacheKey("cat", []string{"a.txt"}, "/x", "")
	k2 := CacheKey("cat", []string{"a.txt"}, "/y", "")
	k3 := CacheKey("cat", []string{"a.txt"}, "/x", "s1")
	if len(k1) != 24 || k1 == k2 || k1 == k3 {
		t.Errorf("keys: %q %q %q", k1, k2, k3)
	}
}

func TestConsult(t *testing.T) {
	t.Setenv("TOK_HOME", t.TempDir())
	t.Setenv("TOK_SESSION", "aaaa1111")
	s := store.Open()
	cfg := config.Defaults()
	filtered := strings.Repeat("status line here\n", 40) // ~680 bytes, longer than the marker

	if d := Consult(s, cfg, "git status", nil, "/repo", filtered, "", 0); d.Hit {
		t.Error("first consult should miss")
	}
	d := Consult(s, cfg, "git status", nil, "/repo", filtered, "", 0)
	if !d.Hit || !strings.Contains(d.Output, "unchanged") || d.SavedBytes <= 0 {
		t.Errorf("second consult should hit with a marker: %+v", d)
	}
	// A failing command is never cached.
	if d := Consult(s, cfg, "git status", nil, "/repo", filtered, "", 1); d.Hit {
		t.Error("failures must not be served from cache")
	}
}

// A marker is only right when the model has seen all of the same output before.
func TestConsultShowsWhatMayBeNew(t *testing.T) {
	t.Setenv("TOK_HOME", t.TempDir())
	t.Setenv("TOK_SESSION", "aaaa1111")
	s := store.Open()
	cfg := config.Defaults()
	shown := strings.Repeat("status line here\n", 40)

	Consult(s, cfg, "git diff", nil, "/repo", shown, "line 500 is a", 0)
	if d := Consult(s, cfg, "git diff", nil, "/repo", shown, "line 500 is b", 0); d.Hit {
		t.Error("a change in the part that tok left out was called unchanged")
	}
	long := strings.Repeat("x", maxShown+1)
	cfg.Cache.MaxOutputBytes = 1 << 20
	Consult(s, cfg, "git diff", nil, "/long", long, "", 0)
	if d := Consult(s, cfg, "git diff", nil, "/long", long, "", 0); d.Hit {
		t.Error("Claude Code may not have shown all of an output this long")
	}
	t.Setenv("BASH_MAX_OUTPUT_LENGTH", "600") // the user lets Claude Code show less
	Consult(s, cfg, "git diff", nil, "/less", shown, "", 0)
	if d := Consult(s, cfg, "git diff", nil, "/less", shown, "", 0); d.Hit {
		t.Error("a marker for output that Claude Code has cut")
	}
	t.Setenv("BASH_MAX_OUTPUT_LENGTH", "150000")
	if d := Consult(s, cfg, "git diff", nil, "/long", long, "", 0); d.Hit {
		t.Error("the limit went up")
	}
	Consult(s, cfg, "git diff", nil, "/less", shown, "", 0)
	if d := Consult(s, cfg, "git diff", nil, "/less", shown, "", 0); !d.Hit {
		t.Error("no marker below the limit")
	}
	t.Setenv("TOK_SESSION", "") // a caller tok knows nothing about
	Consult(s, cfg, "git diff", nil, "/repo", shown, "", 0)
	if d := Consult(s, cfg, "git diff", nil, "/repo", shown, "", 0); d.Hit {
		t.Error("a marker without a session")
	}
}

func TestConsultOnlyPointsAtOutputStillInContext(t *testing.T) {
	t.Setenv("TOK_HOME", t.TempDir())
	t.Setenv("TOK_SESSION", "aaaa1111")
	s := store.Open()
	cfg := config.Defaults()
	filtered := strings.Repeat("status line here\n", 40)
	consult := func() Decision { return Consult(s, cfg, "git status", nil, "/repo", filtered, "", 0) }

	consult()
	if d := consult(); !d.Hit {
		t.Fatal("repeat in the same session should hit")
	}
	if d := consult(); !strings.Contains(d.Output, "unchanged 2×") {
		t.Errorf("second marker should count the streak: %q", d.Output)
	}

	// Another session never saw the output.
	t.Setenv("TOK_SESSION", "bbbb2222")
	if d := consult(); d.Hit {
		t.Error("a different session must get the full output")
	}
	if d := consult(); !d.Hit || strings.Contains(d.Output, "2×") {
		t.Errorf("the new session's own repeat should hit with a fresh streak: %+v", d)
	}
	// Sessions in the same repo keep their own entries.
	t.Setenv("TOK_SESSION", "aaaa1111")
	if d := consult(); !strings.Contains(d.Output, "unchanged 3×") {
		t.Errorf("the first session's entry should survive the second session's runs: %q", d.Output)
	}
	t.Setenv("TOK_SESSION", "bbbb2222")

	// After a compaction the earlier output is gone from the model's context.
	time.Sleep(2 * time.Millisecond)
	s.RecordSessionReset("bbbb2222", time.Now())
	time.Sleep(2 * time.Millisecond)
	if d := consult(); d.Hit {
		t.Error("output shown before a compaction must be shown again")
	}
	if d := consult(); !d.Hit {
		t.Error("repeat after the compaction should hit again")
	}
}

func TestConsultTTL(t *testing.T) {
	t.Setenv("TOK_HOME", t.TempDir())
	t.Setenv("TOK_SESSION", "aaaa1111")
	s := store.Open()
	cfg := config.Defaults()
	filtered := strings.Repeat("status line here\n", 40)
	key := CacheKey("git status", nil, "/repo", "aaaa1111")

	Consult(s, cfg, "git status", nil, "/repo", filtered, "", 0)
	row, _ := s.GetCacheEntry(key)
	row.ShownAt = util.IsoAt(time.Now().Add(-time.Duration(cfg.Cache.TTLMinutes+1) * time.Minute))
	s.SaveCacheEntry(row, 0, "")
	if d := Consult(s, cfg, "git status", nil, "/repo", filtered, "", 0); d.Hit {
		t.Error("output shown longer ago than the TTL must be shown again")
	}
	cfg.Cache.TTLMinutes = 0 // no limit
	if d := Consult(s, cfg, "git status", nil, "/repo", filtered, "", 0); !d.Hit {
		t.Error("with no TTL the repeat should hit")
	}
}

func TestHandleSessionStart(t *testing.T) {
	t.Setenv("TOK_HOME", t.TempDir())
	envFile := filepath.Join(t.TempDir(), "env.sh")
	t.Setenv("CLAUDE_ENV_FILE", envFile)
	s := store.Open()

	HandleSessionStart(`{"session_id":"abc-123","source":"resume"}`, s)
	got, _ := os.ReadFile(envFile)
	tag := SessionTag("abc-123")
	if string(got) != "export TOK_SESSION="+tag+"\n" {
		t.Errorf("env file = %q", got)
	}
	if _, ok := s.SessionReset(tag); ok {
		t.Error("a resumed session keeps its context: no reset")
	}
	HandleSessionStart(`{"session_id":"abc-123","source":"compact"}`, s)
	if _, ok := s.SessionReset(tag); !ok {
		t.Error("compaction should record a reset")
	}
	HandleSessionStart(`not json`, s) // must not panic or write
}

func TestSessionSanitized(t *testing.T) {
	t.Setenv("TOK_SESSION", "ok123")
	if Session() != "ok123" {
		t.Error("plain tag rejected")
	}
	t.Setenv("TOK_SESSION", "bad;rm")
	if Session() != "" {
		t.Error("unexpected characters must be rejected")
	}
}
