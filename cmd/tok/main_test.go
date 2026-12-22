package main

import (
	"strings"
	"testing"
)

func TestParseGlobalFlags(t *testing.T) {
	f, rest := parseGlobalFlags([]string{"-u", "--no-cache", "git", "status"})
	if !f.ultra || !f.noCache {
		t.Errorf("flags = %+v", f)
	}
	if strings.Join(rest, " ") != "git status" {
		t.Errorf("rest = %v", rest)
	}
	if f2, _ := parseGlobalFlags([]string{"-vv"}); f2.verbose != 2 {
		t.Errorf("verbose = %d", f2.verbose)
	}

	// Flags after the command name belong to the real command, never to tok.
	cases := map[string]string{
		"grep -v import main.go":     "grep -v import main.go",
		"ls -l -h":                   "ls -l -h",
		"git --version":              "git --version",
		"docker build --no-cache .":  "docker build --no-cache .",
		"npm test -- -u":             "npm test -- -u",
		"-- -weird-cmd --no-track":   "-weird-cmd --no-track",
		"-v --no-track git log -v":   "git log -v",
		"--help-not-a-flag whatever": "--help-not-a-flag whatever",
	}
	for in, want := range cases {
		f, rest := parseGlobalFlags(strings.Fields(in))
		if got := strings.Join(rest, " "); got != want {
			t.Errorf("parseGlobalFlags(%q) rest = %q, want %q", in, got, want)
		}
		if in == "grep -v import main.go" && (f.verbose != 0 || f.showHelp) {
			t.Errorf("grep's -v was taken as a tok flag: %+v", f)
		}
		if in == "ls -l -h" && f.showHelp {
			t.Error("ls's -h was taken as tok --help")
		}
		if in == "docker build --no-cache ." && f.noCache {
			t.Error("docker's --no-cache was taken as a tok flag")
		}
	}
}

func TestKwargHelpers(t *testing.T) {
	args := []string{"--model", "opus", "--export=csv", "stats"}
	if v, ok := getKwarg(args, "model"); !ok || v != "opus" {
		t.Errorf("model = %q %v", v, ok)
	}
	if v, ok := getKwarg(args, "export"); !ok || v != "csv" {
		t.Errorf("export = %q %v", v, ok)
	}
	if _, ok := getKwarg(args, "missing"); ok {
		t.Error("missing should be absent")
	}
	if !hasFlag([]string{"--graph"}, "graph") {
		t.Error("hasFlag graph")
	}
	if exportKind([]string{"--export", "json"}) != "json" {
		t.Error("exportKind json")
	}
	if exportKind([]string{"--export", "xml"}) != "" {
		t.Error("exportKind invalid should be empty")
	}
	if kwargInt([]string{"--input", "42"}, "input") != 42 {
		t.Error("kwargInt")
	}
}

func TestHelpText(t *testing.T) {
	h := helpText()
	for _, want := range []string{"PROXY COMMANDS", "ANALYTICS COMMANDS", "usage ingest", "hook claude"} {
		if !strings.Contains(h, want) {
			t.Errorf("help missing %q", want)
		}
	}
}

func TestNeverBigger(t *testing.T) {
	if got := neverBigger("a long expanded summary", "short"); got != "short" {
		t.Errorf("bigger summary should fall back to raw, got %q", got)
	}
	if got := neverBigger("3 files", "a much longer raw output here"); got != "3 files" {
		t.Errorf("smaller summary should stay, got %q", got)
	}
	if got := neverBigger("ok", ""); got != "ok" {
		t.Errorf("empty raw keeps the status word, got %q", got)
	}
}
