package handlers

import (
	"strings"
	"testing"
)

func TestGhRawOutput(t *testing.T) {
	cases := map[string]bool{
		"pr view 12 --json title,body":              true,
		"pr view 12 --json=title --jq .title":       true,
		"run list -q .[].status --json status":      true,
		"pr list --template {{.number}}":            true,
		"pr view 12 --comments":                     true,
		"pr view 12 -c":                             true,
		"pr view 12 --web":                          true,
		"pr list --state all":                       false,
		"run list --limit 5":                        false,
		"pr view 12":                                false,
		"pr list --search -- --json":                false,
		"issue list --label bug --assignee @me":     false,
		"pr checks 12 --required --json name,state": true,
	}
	for in, want := range cases {
		if got := ghRawOutput(strings.Fields(in)); got != want {
			t.Errorf("ghRawOutput(%q) = %v, want %v", in, got, want)
		}
	}
}

// Each run keeps the ID that `gh run view` takes, and its workflow, branch and title.
func TestFormatRunList(t *testing.T) {
	raw := "completed\tfailure\tFix the parser\tCI\tmain\tpush\t51357200019\t15m2s\t2026-12-23T14:30:00Z\n" +
		"completed\tsuccess\tAdd a flag\tCI\tfeat/x\tpull_request\t51248036159\t5m30s\t2026-12-23T04:36:00Z\n" +
		"in_progress\t\tBump version\tRelease\tmain\tpush\t51248455248\t1m\t2026-12-23T04:40:00Z\n"
	want := "3 runs: 1 passed, 1 failed, 1 in-progress\n" +
		"  failure 51357200019 CI main: Fix the parser\n" +
		"  success 51248036159 CI feat/x: Add a flag\n" +
		"  in_progress 51248455248 Release main: Bump version"
	if got := formatRunList(raw, false); got != want {
		t.Errorf("formatRunList =\n%s\nwant\n%s", got, want)
	}
	// A row in a layout tok doesn't know keeps every column.
	if got := runRow("weird\tlayout\t42"); got != "weird layout 42" {
		t.Errorf("runRow = %q", got)
	}
}

// Lists fetched with --state all say which rows are not open, and never call them open.
func TestFormatPrAndIssueLists(t *testing.T) {
	prs := "12\tFix the parser\tfix/parser\tOPEN\t2026-12-20\n" +
		"9\tAdd a flag\tfeat/flag\tMERGED\t2026-12-01\n"
	want := "2 PRs:\n  #12 Fix the parser [fix/parser]\n  #9 Add a flag [feat/flag] (merged)"
	if got := formatPrList(prs, false); got != want {
		t.Errorf("formatPrList =\n%s\nwant\n%s", got, want)
	}
	issues := "31\tCLOSED\tCrash on start\tbug\t2026-12-02\n"
	if got := formatIssueList(issues, false); got != "1 issue:\n  #31 Crash on start (closed)" {
		t.Errorf("formatIssueList = %q", got)
	}
	if got := formatPrList("", false); got != "no pull requests" {
		t.Errorf("empty PR list = %q", got)
	}
}

// The body starts after the "--" line that ends the metadata; a "---" rule inside the body
// does not cut it.
func TestFormatPrView(t *testing.T) {
	raw := "title:\tFix the parser\nstate:\tOPEN\nauthor:\tsomeone\nreviewers:\t\nnumber:\t12\n--\n" +
		"Summary line\n---\nDetails after the rule\n"
	got := formatPrView(raw, false)
	for _, want := range []string{"Fix the parser", "state: OPEN", "Summary line", "---", "Details after the rule"} {
		if !strings.Contains(got, want) {
			t.Errorf("formatPrView missing %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "author") || strings.Contains(got, "number:") {
		t.Errorf("formatPrView kept metadata lines:\n%s", got)
	}
}
