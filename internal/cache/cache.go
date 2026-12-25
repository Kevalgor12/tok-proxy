// Package cache implements tok's output cache: when an idempotent read command produces
// byte-identical output to a previous run, tok returns a tiny "unchanged" marker instead of
// re-sending the whole payload to the model. The real command always runs, so exit codes and
// side effects are never skipped - only what the model sees shrinks.
package cache

import (
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/Kevalgor12/tok-proxy/internal/config"
	"github.com/Kevalgor12/tok-proxy/internal/store"
	"github.com/Kevalgor12/tok-proxy/internal/util"
)

type Decision struct {
	Output     string // what to show the caller (the compact marker on a hit)
	Hit        bool
	SavedBytes int
}

func normalizeArgs(args []string) string {
	parts := make([]string, 0, len(args))
	for _, a := range args {
		if t := strings.TrimSpace(a); t != "" {
			parts = append(parts, t)
		}
	}
	return strings.Join(parts, " ")
}

// IsCacheable reports whether a command type is on the read-only allowlist and caching is on.
func IsCacheable(cmdType string, cfg config.Config) bool {
	if !cfg.Cache.Enabled {
		return false
	}
	head := cmdType
	if i := strings.IndexAny(cmdType, " :"); i >= 0 {
		head = cmdType[:i]
	}
	for _, c := range cfg.Cache.Commands {
		if c == cmdType || c == head {
			return true
		}
	}
	return false
}

// CacheKey folds the command type, working directory, args, and agent session into a 24-char
// fingerprint, so the same command in two repos, or in two sessions, never collides.
func CacheKey(cmdType string, args []string, cwd, session string) string {
	sum := sha1.Sum([]byte(cmdType + " " + cwd + " " + normalizeArgs(args) + " @" + session))
	return hex.EncodeToString(sum[:])[:24]
}

// maxShown is the longest output a marker may point back at, whatever the config says. Claude
// Code shows about 30,000 characters of what one Bash call prints and saves the rest to a
// file, so the model may never have seen all of a longer one.
const maxShown = 16000

// shownLimit is maxShown, or less for a user who lets Claude Code show less.
func shownLimit() int {
	if n, err := strconv.Atoi(os.Getenv("BASH_MAX_OUTPUT_LENGTH")); err == nil && n > 0 {
		return min(n, maxShown)
	}
	return maxShown
}

// Direct reports whether what tok prints goes straight to Claude Code, which collects stdout and
// stderr in one file. Behind a pipe or a redirect another program gets the output, and a marker
// would tell it nothing.
func Direct() bool {
	out, err := os.Stdout.Stat()
	if err != nil || !out.Mode().IsRegular() {
		return false
	}
	errOut, err := os.Stderr.Stat()
	return err == nil && os.SameFile(out, errOut)
}

// Consult is called after a command has run. On an identical repeat whose earlier output the
// model can still see, it records the hit and returns a compact marker; otherwise it stores
// the fresh fingerprint and returns the output unchanged. filtered is what the model would see.
// The command's raw output counts as well, since a change may be in a part that tok left out.
func Consult(s *store.Store, cfg config.Config, cmdType string, args []string, cwd, filtered, raw string, exitCode int) Decision {
	miss := Decision{Output: filtered}
	filteredBytes := len(filtered)
	session := Session()
	if session == "" || !IsCacheable(cmdType, cfg) || exitCode != 0 || filteredBytes > min(cfg.Cache.MaxOutputBytes, shownLimit()) {
		return miss
	}

	key := CacheKey(cmdType, args, cwd, session)
	outputHash := util.ShortHash(filtered + "\x00" + raw)
	now := time.Now()
	nowIso := util.IsoAt(now)
	existing, found := s.GetCacheEntry(key)

	if found && existing.OutputHash == outputHash && stillInContext(s, cfg, existing, session, now) {
		// Serve the marker only when it is actually smaller than the output it replaces
		// (already-tiny results stay as they are).
		if marker := unchangedMarker(cmdType, existing, filteredBytes); len(marker) < filteredBytes {
			saved := filteredBytes - len(marker)
			s.BumpCacheHit(key, nowIso, saved)
			return Decision{Output: marker, Hit: true, SavedBytes: saved}
		}
	}

	row := store.CacheRow{
		CacheKey:      key,
		CmdType:       cmdType,
		OutputHash:    outputHash,
		FilteredBytes: filteredBytes,
		FirstSeen:     nowIso,
		LastSeen:      nowIso,
		ShownAt:       nowIso,
		Session:       session,
	}
	if found {
		row.FirstSeen, row.HitCount, row.SavedBytes = existing.FirstSeen, existing.HitCount, existing.SavedBytes
	}
	s.SaveCacheEntry(row, cfg.Cache.MaxEntries, ttlCutoff(cfg, now))
	return miss
}

// stillInContext reports whether the full output a cache row points at is something the
// model can still see: it was shown in this same session, after the conversation was last
// compacted or cleared, and recently enough.
func stillInContext(s *store.Store, cfg config.Config, row store.CacheRow, session string, now time.Time) bool {
	if row.ShownAt == "" || row.Session != session {
		return false
	}
	if cutoff := ttlCutoff(cfg, now); cutoff != "" && row.ShownAt < cutoff {
		return false
	}
	if reset, ok := s.SessionReset(session); ok && row.ShownAt <= reset {
		return false
	}
	return true
}

func ttlCutoff(cfg config.Config, now time.Time) string {
	if cfg.Cache.TTLMinutes <= 0 {
		return ""
	}
	return util.IsoAt(now.Add(-time.Duration(cfg.Cache.TTLMinutes) * time.Minute))
}

// Session returns the tag of the agent session a command runs in. tok's SessionStart hook
// exports it to Claude Code's Bash commands as TOK_SESSION. Other callers have none, and get no
// markers, since tok can't know what they have seen.
func Session() string {
	v := os.Getenv("TOK_SESSION")
	if len(v) > 32 {
		return ""
	}
	for _, r := range v {
		if !(r >= '0' && r <= '9' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z') {
			return ""
		}
	}
	return v
}

// SessionTag is the short form of an agent session id that tok stores.
func SessionTag(sessionID string) string { return util.ShortHash(sessionID) }

// HandleSessionStart handles Claude Code's SessionStart hook. It tags the session's later
// Bash commands through CLAUDE_ENV_FILE, so a marker only points at output shown in the same
// session, and it records compactions and clears, after which earlier output is no longer
// in the model's context. It prints nothing: SessionStart output is added to that context.
func HandleSessionStart(payload string, s *store.Store) {
	var in struct {
		SessionID string `json:"session_id"`
		Source    string `json:"source"`
	}
	if json.Unmarshal([]byte(payload), &in) != nil || in.SessionID == "" {
		return
	}
	tag := SessionTag(in.SessionID)
	if envFile := os.Getenv("CLAUDE_ENV_FILE"); envFile != "" {
		if err := appendLine(envFile, "export TOK_SESSION="+tag); err != nil {
			util.AppendErrorLog("hook.session-start", err)
		}
	}
	// A resumed conversation still holds its earlier output. A new, compacted, or cleared
	// one does not.
	if in.Source != "resume" {
		s.RecordSessionReset(tag, time.Now())
	}
}

func appendLine(path, line string) error {
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	if _, err := f.WriteString(line + "\n"); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

func unchangedMarker(cmdType string, existing store.CacheRow, filteredBytes int) string {
	times := existing.Streak + 1
	repeat := ""
	if times > 1 {
		repeat = fmt.Sprintf(" %d×", times)
	}
	return fmt.Sprintf("◇ unchanged%s (%s, shown %s) - ~%d tok saved; already in context. Prefix with `%s --no-cache` to see it again.",
		repeat, cmdType, util.RelativeTime(existing.ShownAt), util.BytesToTokens(filteredBytes), util.SelfName())
}

// RunCache backs `tok cache`: inspect or clear the output cache.
func RunCache(s *store.Store, cfg config.Config, clear, list bool) string {
	if clear {
		n := s.ClearCache()
		return fmt.Sprintf("Cleared %s cache %s.", util.FormatNumber(n), plural(n, "entry", "entries"))
	}

	stats := s.CacheStats()
	lines := []string{
		"tok cache - unchanged-output detection",
		strings.Repeat("═", 58),
		"Status:        " + enabled(cfg.Cache.Enabled),
		fmt.Sprintf("Entries:       %s / %s max", util.FormatNumber(stats.Entries), util.FormatNumber(cfg.Cache.MaxEntries)),
		fmt.Sprintf("Cache hits:    %s  (repeats served as a marker)", util.FormatNumber(stats.Hits)),
		fmt.Sprintf("Tokens saved:  ~%s  (%s)", util.FormatNumber(util.BytesToTokens(stats.SavedBytes)), util.FormatBytes(stats.SavedBytes)),
	}

	if list || stats.Hits > 0 {
		var top []store.CacheRow
		for _, e := range s.TopCacheEntries(15) {
			if e.HitCount > 0 {
				top = append(top, e)
			}
		}
		if len(top) > 0 {
			lines = append(lines, "", "Most-reused commands:",
				fmt.Sprintf("  %s %s command (last seen)", util.Pad("hits", 6, false), util.Pad("bytes", 9, false)))
			for _, e := range top {
				lines = append(lines, fmt.Sprintf("  %s %s %s (%s)",
					util.Pad(strconv.Itoa(e.HitCount), 6, false),
					util.Pad(util.FormatBytes(e.FilteredBytes), 9, false),
					e.CmdType, util.RelativeTime(e.LastSeen)))
			}
		}
	}

	if stats.Entries == 0 {
		lines = append(lines, "",
			"No cached commands yet. The cache fills as idempotent reads",
			"(git status, ls, cat, grep, …) are run more than once.")
	}
	lines = append(lines, "", "Commands: tok cache --list | tok cache --clear")
	return strings.Join(lines, "\n")
}

func enabled(b bool) string {
	if b {
		return "enabled"
	}
	return "disabled"
}

func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}
