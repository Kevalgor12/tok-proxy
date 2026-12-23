package hook

import (
	"strings"
	"testing"
)

func TestParseParts(t *testing.T) {
	// Parts are shown joined by " | ", with ! before one that is not simple.
	cases := map[string]string{
		`git status`:                          `git status`,
		`a && b || c; d | e`:                  `a | b | c | d | e`,
		`a&&b|c`:                              `a | b | c`,
		`go test ./... 2>&1 | tail -5`:        `go test ./... | tail -5`,
		`ls 2>/dev/null`:                      `ls`,
		`ls 2> /dev/null; ls >/dev/null 2>&1`: `ls | ls`,
		`ls &>/dev/null`:                      `ls`,
		`grep x </dev/null`:                   `grep x`,
		`echo "a && b" 'c; d'`:                `echo "a && b" 'c; d'`,
		`grep "a\|b"  x`:                      `grep "a\|b" x`,
		`echo it\'s`:                          `echo it\'s`,
		`ls > out.txt`:                        `!ls > out.txt`,
		`ls >/dev/nullx`:                      `!ls >/dev/nullx`,
		`ls 2>&1x`:                            `!ls 2> | 1x`,
		`cat < in.txt`:                        `!cat < in.txt`,
		`echo $HOME`:                          `!echo $HOME`,
		`echo "$(rm x)"`:                      `!echo "$(rm x)"`,
		"echo `rm x`":                         "!echo `rm x`",
		`echo '$(rm x)'`:                      `echo '$(rm x)'`,
		`(cd a)`:                              `!(cd a)`,
		`server & ls`:                         `!server | ls`,
		"git status\nrm x":                    `!git status rm x`,
		`git status # note`:                   `!git status # note`,
		`cat =ls a=b`:                         `!cat =ls a=b`,
		`git log --grep=a#b`:                  `git log --grep=a#b`,
		`{ ls; }`:                             `!{ ls | !}`,
		`diff <(ls a) <(ls b)`:                `!diff <(ls a) <(ls b)`,
		`git log |& head`:                     `!git log | head`,
		`git status;`:                         `git status | `,
	}
	for cmd, want := range cases {
		parts, ok := parseParts(cmd)
		if !ok {
			t.Errorf("%q: not parsed", cmd)
			continue
		}
		var got []string
		for _, p := range parts {
			text := p.text()
			if !p.simple {
				text = "!" + text
			}
			got = append(got, text)
		}
		if g := strings.Join(got, " | "); g != want {
			t.Errorf("%q\n got %q\nwant %q", cmd, g, want)
		}
	}
	for _, cmd := range []string{`echo "a`, `echo 'a`, `echo "a\"`} {
		if _, ok := parseParts(cmd); ok {
			t.Errorf("%q has unbalanced quotes but was parsed", cmd)
		}
	}
}

func TestParsePartsWords(t *testing.T) {
	parts, _ := parseParts(`grep "a b"\"c 'd'e *.go ~/x "~" \* é \é`)
	want := []word{
		{text: "grep", raw: "grep"},
		{text: `a b"c`, raw: `"a b"\"c`},
		{text: "de", raw: "'d'e"},
		{text: "*.go", raw: "*.go", glob: true},
		{text: "~/x", raw: "~/x", tilde: true},
		{text: "~", raw: `"~"`},
		{text: "*", raw: `\*`},
		{text: "é", raw: "é"},
		{text: "é", raw: `\é`},
	}
	got := parts[0].words
	if len(got) != len(want) {
		t.Fatalf("got %d words %+v, want %d", len(got), got, len(want))
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("word %d = %+v, want %+v", i, got[i], want[i])
		}
	}
}
