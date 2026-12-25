// Package config defines tok's typed configuration: sensible defaults, an optional on-disk
// override merged over them, and a couple of environment overrides on top.
package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"

	"github.com/Kevalgor12/tok-proxy/internal/util"
)

// FilterLevel controls how hard `cat` strips a source file. It lives here because config
// carries the default; the filter package reads these same values.
type FilterLevel string

const (
	FilterNone       FilterLevel = "none"
	FilterMinimal    FilterLevel = "minimal"
	FilterAggressive FilterLevel = "aggressive"
)

// TeeConfig controls when tok saves a command's full output under ~/.tok/tee and points the
// caller at it. Mode covers failing commands ("failures" saves a failing command's output when
// tok shortened it, "always" also saves every shortened success, "never" turns tee off);
// Truncated additionally saves successful outputs that tok had to cut.
type TeeConfig struct {
	Enabled   bool   `json:"enabled"`
	Mode      string `json:"mode"` // failures | always | never
	Truncated bool   `json:"truncated"`
}

type GitFilter struct {
	DiffMaxLines int `json:"diffMaxLines"`
}

type CatFilter struct {
	MaxLines     int         `json:"maxLines"`
	DefaultLevel FilterLevel `json:"defaultLevel"`
}

type GrepFilter struct {
	MaxMatches int `json:"maxMatches"`
}

type LsFilter struct {
	MaxDepth   int `json:"maxDepth"`   // tok tree depth
	MaxEntries int `json:"maxEntries"` // entries listed per directory before summarizing the rest
}

type FiltersConfig struct {
	MaxOutputLines int        `json:"maxOutputLines"`
	UltraCompact   bool       `json:"ultraCompact"`
	Git            GitFilter  `json:"git"`
	Cat            CatFilter  `json:"cat"`
	Grep           GrepFilter `json:"grep"`
	Ls             LsFilter   `json:"ls"`
}

type CacheConfig struct {
	Enabled        bool     `json:"enabled"`
	MaxEntries     int      `json:"maxEntries"`
	MaxOutputBytes int      `json:"maxOutputBytes"`
	Commands       []string `json:"commands"`
	// TTLMinutes limits how long after the full output an "unchanged" marker may point back
	// at it (0 means no limit). Older output is likely buried or gone from the model's view.
	TTLMinutes int `json:"ttlMinutes"`
}

type Config struct {
	// TokenPricePer1k is what the reports take 1,000 saved tokens to be worth, in dollars.
	TokenPricePer1k   float64       `json:"tokenPricePer1k,omitempty"`
	Tee               TeeConfig     `json:"tee"`
	Filters           FiltersConfig `json:"filters"`
	Cache             CacheConfig   `json:"cache"`
	ExcludeCommands   []string      `json:"excludeCommands"`
	NoiseDirectories  []string      `json:"noiseDirectories"`
	ClaudeCodeDataDir string        `json:"claudeCodeDataDir,omitempty"`

	// Err says which part of the config file could not be read.
	Err error `json:"-"`
}

// Defaults returns a fresh copy of the built-in configuration, so that a caller can't change
// it for others.
func Defaults() Config {
	return Config{
		// What Claude Sonnet 5.6 costs for new input. Most tokens cost more over a session,
		// since each later request reads them again.
		TokenPricePer1k: 0.002,
		Tee:             TeeConfig{Enabled: true, Mode: "failures", Truncated: true},
		Filters: FiltersConfig{
			MaxOutputLines: 150,
			Git:            GitFilter{DiffMaxLines: 100},
			Cat:            CatFilter{MaxLines: 200, DefaultLevel: FilterMinimal},
			Grep:           GrepFilter{MaxMatches: 100},
			Ls:             LsFilter{MaxDepth: 4, MaxEntries: 60},
		},
		Cache: CacheConfig{
			Enabled:        true,
			MaxEntries:     5000,
			MaxOutputBytes: 16000,
			TTLMinutes:     30,
			// Only idempotent, read-only command types are cached; mutating commands
			// (commit, push, install, build, test) are never served from cache.
			Commands: []string{
				"git status", "git diff", "git log", "git branch",
				"ls", "cat", "grep", "find", "json", "smart", "diff",
				"docker ps", "docker images", "kubectl get",
				"gh pr list", "gh issue list", "gh run list",
				"pip list", "npm list", "pnpm list", "yarn list",
				"env",
			},
		},
		ExcludeCommands: []string{"ssh", "vim", "nano", "less", "psql", "mysql"},
		NoiseDirectories: []string{
			"node_modules", ".git", "dist", "build", ".next", "target",
			"__pycache__", ".cache", "coverage", ".turbo", "vendor",
			".svn", ".hg", "out", "tmp", ".tmp",
		},
		ClaudeCodeDataDir: filepath.Join(util.ClaudeDir(), "projects"),
	}
}

func Path() string { return filepath.Join(util.ConfigDir(), "config.json") }

// Load returns the defaults with the settings of the config file and the environment on top.
// A setting that can't be read keeps its default.
func Load() Config {
	cfg := Defaults()
	var inFile map[string]any
	data, err := os.ReadFile(Path())
	switch {
	case errors.Is(err, fs.ErrNotExist):
		writeDefault()
	case err != nil:
		cfg.Err = err
	default:
		if err := util.DecodeJSON(data, &cfg); err != nil {
			cfg.Err = fmt.Errorf("%s: %w", Path(), err)
		}
		_ = util.DecodeJSON(data, &inFile)
	}
	if err := cfg.useDefaultsForBadValues(); err != nil && cfg.Err == nil {
		cfg.Err = fmt.Errorf("%s: %w", Path(), err)
	}
	// Earlier versions wrote these two defaults into every config file.
	home, _ := os.UserHomeDir()
	if cfg.ClaudeCodeDataDir == filepath.Join(home, ".claude", "projects") {
		cfg.ClaudeCodeDataDir = Defaults().ClaudeCodeDataDir
		if inFile["claudeCodeDataDir"] != nil && cfg.TokenPricePer1k == 0.015 {
			cfg.TokenPricePer1k = Defaults().TokenPricePer1k
		}
	}
	if price, err := strconv.ParseFloat(os.Getenv("TOK_PRICE"), 64); err == nil && price >= 0 {
		cfg.TokenPricePer1k = price
	}
	if os.Getenv("TOK_ULTRA_COMPACT") == "1" {
		cfg.Filters.UltraCompact = true
	}
	return cfg
}

// Excluded returns the tools that run without tok. Unlike Load, it never writes a config file.
func Excluded() []string {
	cfg := struct {
		ExcludeCommands []string `json:"excludeCommands"`
	}{Defaults().ExcludeCommands}
	if data, err := os.ReadFile(Path()); err == nil {
		_ = util.DecodeJSON(data, &cfg)
	}
	return cfg.ExcludeCommands
}

// useDefaultsForBadValues replaces the settings whose value tok can't work with, and returns
// an error that names one of them.
func (cfg *Config) useDefaultsForBadValues() (err error) {
	def := Defaults()
	atLeastOne := func(name string, value *int, def int) {
		if *value < 1 {
			err = fmt.Errorf("%s is %d, but must be at least 1", name, *value)
			*value = def
		}
	}
	f, d := &cfg.Filters, def.Filters
	atLeastOne("filters.maxOutputLines", &f.MaxOutputLines, d.MaxOutputLines)
	atLeastOne("filters.git.diffMaxLines", &f.Git.DiffMaxLines, d.Git.DiffMaxLines)
	atLeastOne("filters.cat.maxLines", &f.Cat.MaxLines, d.Cat.MaxLines)
	atLeastOne("filters.grep.maxMatches", &f.Grep.MaxMatches, d.Grep.MaxMatches)
	atLeastOne("filters.ls.maxDepth", &f.Ls.MaxDepth, d.Ls.MaxDepth)
	atLeastOne("filters.ls.maxEntries", &f.Ls.MaxEntries, d.Ls.MaxEntries)
	if l := f.Cat.DefaultLevel; l != FilterNone && l != FilterMinimal && l != FilterAggressive {
		err = fmt.Errorf("filters.cat.defaultLevel is %q, but must be none, minimal, or aggressive", l)
		f.Cat.DefaultLevel = d.Cat.DefaultLevel
	}
	if m := cfg.Tee.Mode; m != "failures" && m != "always" && m != "never" {
		err = fmt.Errorf("tee.mode is %q, but must be failures, always, or never", m)
		cfg.Tee.Mode = def.Tee.Mode
	}
	if cfg.TokenPricePer1k < 0 {
		err = fmt.Errorf("tokenPricePer1k is %v, but can't be below 0", cfg.TokenPricePer1k)
		cfg.TokenPricePer1k = def.TokenPricePer1k
	}
	return err
}

// writeDefault creates a config file for the user to change. It leaves out the price and the
// data folder, whose defaults can change with a version of tok and with the environment.
func writeDefault() {
	cfg := Defaults()
	cfg.TokenPricePer1k, cfg.ClaudeCodeDataDir = 0, ""
	if b, err := json.MarshalIndent(cfg, "", "  "); err == nil {
		util.EnsureDir(util.ConfigDir())
		_ = os.WriteFile(Path(), append(b, '\n'), 0o600)
	}
}

func ShouldSkipTracking() bool { return os.Getenv("TOK_NO_TRACK") == "1" }
func ShouldSkipCache() bool    { return os.Getenv("TOK_NO_CACHE") == "1" }
