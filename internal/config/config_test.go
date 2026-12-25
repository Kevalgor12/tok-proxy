package config

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/Kevalgor12/tok-proxy/internal/util"
)

// setup gives the test a config file with the given text, or none when text is empty.
func setup(t *testing.T, text string) {
	home := t.TempDir()
	for name, value := range map[string]string{
		"HOME": home, "USERPROFILE": home, "TOK_HOME": t.TempDir(), "CLAUDE_CONFIG_DIR": "", "TOK_PRICE": "", "TOK_ULTRA_COMPACT": "",
	} {
		t.Setenv(name, value)
	}
	if text != "" {
		if err := os.WriteFile(Path(), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func TestFirstLoadWritesTheDefaults(t *testing.T) {
	setup(t, "")
	if first := Load(); !reflect.DeepEqual(first, Defaults()) {
		t.Errorf("first load = %+v", first)
	}
	b, err := os.ReadFile(Path())
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"tokenPricePer1k", "claudeCodeDataDir", "Err"} {
		if strings.Contains(string(b), name) {
			t.Errorf("the new config file fixes %s:\n%s", name, b)
		}
	}
	if second := Load(); !reflect.DeepEqual(second, Defaults()) {
		t.Errorf("second load = %+v", second)
	}
}

func TestExcluded(t *testing.T) {
	setup(t, "")
	if got := Excluded(); !reflect.DeepEqual(got, Defaults().ExcludeCommands) {
		t.Errorf("without a config file: %q", got)
	}
	if _, err := os.Stat(Path()); err == nil {
		t.Error("it wrote a config file")
	}
	for text, want := range map[string][]string{
		"\xef\xbb\xbf" + `{"cache": {"ttlMinutes": "9"}, "excludeCommands": ["git", "npx"]}`: {"git", "npx"},
		`{"filters": {}}`:            Defaults().ExcludeCommands,
		`{"excludeCommands": ["a"],`: Defaults().ExcludeCommands,
	} {
		setup(t, text)
		if got := Excluded(); strings.Join(got, " ") != strings.Join(want, " ") {
			t.Errorf("Excluded() with %s = %q, want %q", text, got, want)
		}
	}
}

func TestLoadMergesTheFile(t *testing.T) {
	setup(t, "\xef\xbb\xbf"+`{"filters": {"grep": {"maxMatches": 7}}, "excludeCommands": ["make"], "tokenPricePer1k": 0.01, "claudeCodeDataDir": "/logs", "other": 1}`)
	got, want := Load(), Defaults()
	want.Filters.Grep.MaxMatches, want.ExcludeCommands = 7, []string{"make"}
	want.TokenPricePer1k, want.ClaudeCodeDataDir = 0.01, "/logs"
	if !reflect.DeepEqual(got, want) {
		t.Errorf("config = %+v\nwant     %+v", got, want)
	}
}

func TestLoadReportsWhatItCantRead(t *testing.T) {
	setup(t, "{\n  \"filters\": {\"ultraCompact\": true},\n  \"cache\": {\"ttlMinutes\": \"9\", \"maxEntries\": 3}\n}")
	cfg := Load()
	if cfg.Err == nil || !strings.Contains(cfg.Err.Error(), Path()+`: line 3: "cache.ttlMinutes" has the wrong type`) {
		t.Errorf("error = %v", cfg.Err)
	}
	if !cfg.Filters.UltraCompact || cfg.Cache.MaxEntries != 3 || cfg.Cache.TTLMinutes != Defaults().Cache.TTLMinutes {
		t.Errorf("config = %+v", cfg)
	}

	broken := "{\n  // mine\n  \"cache\": {\"enabled\": false}\n}"
	setup(t, broken)
	cfg = Load()
	if cfg.Err == nil || !strings.Contains(cfg.Err.Error(), "line 2 is not valid JSON") || !cfg.Cache.Enabled {
		t.Errorf("config = %+v", cfg)
	}
	if b, _ := os.ReadFile(Path()); string(b) != broken {
		t.Errorf("the config file changed:\n%s", b)
	}
}

func TestBadValuesKeepTheirDefault(t *testing.T) {
	for text, want := range map[string]string{
		`{"filters": {"maxOutputLines": 0}}`:                "filters.maxOutputLines is 0, but must be at least 1",
		`{"filters": {"git": {"diffMaxLines": -5}}}`:        "filters.git.diffMaxLines is -5",
		`{"filters": {"cat": {"maxLines": 0}}}`:             "filters.cat.maxLines is 0",
		`{"filters": {"grep": {"maxMatches": 0}}}`:          "filters.grep.maxMatches is 0",
		`{"filters": {"ls": {"maxDepth": 0}}}`:              "filters.ls.maxDepth is 0",
		`{"filters": {"ls": {"maxEntries": -1}}}`:           "filters.ls.maxEntries is -1",
		`{"filters": {"cat": {"defaultLevel": "maximal"}}}`: `filters.cat.defaultLevel is "maximal"`,
		`{"tee": {"mode": "sometimes"}}`:                    `tee.mode is "sometimes"`,
		`{"tokenPricePer1k": -1}`:                           "tokenPricePer1k is -1",
	} {
		setup(t, text)
		cfg := Load()
		if cfg.Err == nil || !strings.Contains(cfg.Err.Error(), want) {
			t.Errorf("%s gives the error %v", text, cfg.Err)
		}
		cfg.Err = nil
		if !reflect.DeepEqual(cfg, Defaults()) {
			t.Errorf("%s gives %+v", text, cfg)
		}
	}
}

// tok 0.4.9 and earlier wrote every default into the config file.
func TestLoadDropsTheOldDefaults(t *testing.T) {
	setup(t, "")
	home, _ := os.UserHomeDir()
	old := strings.ReplaceAll(filepath.Join(home, ".claude", "projects"), `\`, `\\`)
	if err := os.WriteFile(Path(), []byte(`{"tokenPricePer1k": 0.015, "claudeCodeDataDir": "`+old+`"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CLAUDE_CONFIG_DIR", t.TempDir())
	cfg := Load()
	if cfg.TokenPricePer1k != Defaults().TokenPricePer1k || cfg.ClaudeCodeDataDir != filepath.Join(util.ClaudeDir(), "projects") {
		t.Errorf("price %v, logs in %s", cfg.TokenPricePer1k, cfg.ClaudeCodeDataDir)
	}

	// Without the old folder, the price is one that the user chose.
	setup(t, `{"tokenPricePer1k": 0.015}`)
	if cfg := Load(); cfg.TokenPricePer1k != 0.015 {
		t.Errorf("price = %v", cfg.TokenPricePer1k)
	}
}

func TestEnvironment(t *testing.T) {
	setup(t, `{"tokenPricePer1k": 0.01}`)
	t.Setenv("TOK_ULTRA_COMPACT", "1")
	if !Load().Filters.UltraCompact {
		t.Error("TOK_ULTRA_COMPACT=1 had no effect")
	}
	for value, want := range map[string]float64{"0.5": 0.5, "0": 0, "": 0.01, "free": 0.01, "-1": 0.01} {
		t.Setenv("TOK_PRICE", value)
		if got := Load().TokenPricePer1k; got != want {
			t.Errorf("TOK_PRICE=%q gives %v, want %v", value, got, want)
		}
	}
}
