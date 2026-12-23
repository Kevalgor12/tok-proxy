package handlers

import (
	"fmt"
	"strings"
	"testing"
)

func TestGrepPassthrough(t *testing.T) {
	cases := map[string]bool{
		"-rn foo .":                  false,
		"-rni --include=*.go foo .":  false,
		"-c foo a.go":                true,
		"-rl foo .":                  true,
		"--files-with-matches foo .": true,
		"-q foo a.go":                true,
		"-A3 foo a.go":               true,
		"-C 2 foo a.go":              true,
		"--context=2 foo a.go":       true,
		"-2 foo a.go":                true,
		"-h foo a.go b.go":           true,
		"-e -c a.go":                 false, // -c is the pattern here
		"-m 5 foo .":                 false,
		"--count foo":                true,
		"-- -c a.go":                 false,
	}
	for in, want := range cases {
		if got := grepPassthrough("grep", strings.Fields(in)); got != want {
			t.Errorf("grepPassthrough(%q) = %v, want %v", in, got, want)
		}
	}
	// rg's -r and -g take a value, so letters after them are not options.
	for in, want := range map[string]bool{"-g *.ts foo": false, "-r x -c foo": true, "-rc foo": false, "-l foo": true} {
		if got := grepPassthrough("rg", strings.Fields(in)); got != want {
			t.Errorf("rg grepPassthrough(%q) = %v, want %v", in, got, want)
		}
	}
}

func TestGrepLineFlags(t *testing.T) {
	cases := []struct{ tool, args, want string }{
		{"grep", "-r foo .", "-n -H"},
		{"grep", "-rn foo .", "-H"},
		{"grep", "-rnH foo .", ""},
		{"grep", "--line-number foo a.go", "-H"},
		{"grep", "-e n a.go", "-n -H"}, // n is the pattern, not a flag
		{"rg", "foo src", "-n -H --no-heading"},
		{"rg", "-n foo", "-H --no-heading"},
	}
	for _, c := range cases {
		if got := strings.Join(grepLineFlags(c.tool, strings.Fields(c.args)), " "); got != c.want {
			t.Errorf("grepLineFlags(%s %q) = %q, want %q", c.tool, c.args, got, c.want)
		}
	}
}

func TestGroupGrepMatchesCaps(t *testing.T) {
	var lines []string
	for f := 0; f < 30; f++ {
		for l := 1; l <= 12; l++ {
			lines = append(lines, fmt.Sprintf("pkg/f%02d.go:%d:   match %d", f, l, l))
		}
	}
	got := groupGrepMatches(strings.Join(lines, "\n"), false, 100)
	if !strings.Contains(got, "pkg/f00.go\n  1: match 1") {
		t.Errorf("first file missing:\n%s", got)
	}
	if !strings.Contains(got, "  [+2 more in this file]") {
		t.Error("per-file cap not marked")
	}
	if !strings.Contains(got, "[+240 more matches in 20 files]") {
		t.Errorf("overall cap not marked:\n%s", got[len(got)-200:])
	}
	// A single file shows up to the overall budget.
	one := groupGrepMatches(strings.Join(lines[:12], "\n"), false, 100)
	if strings.Contains(one, "more in this file") || !strings.Contains(one, "12: match 12") {
		t.Errorf("single file was capped:\n%s", one)
	}
	long := groupGrepMatches("a.go:1:"+strings.Repeat("x", 500), false, 100)
	if !strings.Contains(long, "+340 chars") {
		t.Errorf("long line not clipped: %q", long)
	}
}
