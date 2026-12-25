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

// Each run keeps the ID that `gh run view` takes, and its workflow, branch and title. The counts
// come from the result column, whatever the titles say.
func TestGhLists(t *testing.T) {
	check(t, []outputCase{
		{"runs", "gh run list", "completed\tfailure\tFix the success page\tCI\tmain\tpush\t51357200019\t15m2s\t2026-12-23T14:30:00Z\n" +
			"completed\tsuccess\tAdd X\tCI\tfeat/x\tpull_request\t51248036159\t5m30s\t2026-12-23T04:36:00Z\n" +
			"in_progress\t\tBump version\tRelease\tmain\tpush\t51248455248\t1m\t2026-12-23T04:40:00Z\n", "", 0,
			"3 runs: 1 failure, 1 success, 1 in_progress\n  failure 51357200019 CI main: Fix the success page\n" +
				"  success 51248036159 CI feat/x: Add X\n  in_progress 51248455248 Release main: Bump version"},
		// Lists fetched with --state all say which rows are not open.
		{"PRs", "gh pr list --state all", "12\tFix the parser\tfix/parser\tOPEN\t2026-12-20\n9\tAdd a flag\tfeat/flag\tMERGED\t2026-12-01\n", "", 0,
			"2 PRs\n  #12 Fix the parser [fix/parser]\n  #9 Add a flag [feat/flag] (merged)"},
		{"issues", "gh issue list -s closed", "31\tCLOSED\tCrash on start\tbug\t2026-12-02\n", "", 0, "1 issue\n  #31 Crash on start [bug] (closed)"},
		// gh stops at 30 rows unless it is told otherwise.
		{"a full list", "gh issue list", strings.Repeat("31\tOPEN\tCrash\t\t2026-12-02\n", 30), "", 0, "first 30 issues" + strings.Repeat("\n  #31 Crash", 30)},
		{"a full list of 2", "gh pr list --limit 2", strings.Repeat("9\tAdd a flag\tfeat/flag\tOPEN\t2026-12-01\n", 2), "", 0, "first 2 PRs" + strings.Repeat("\n  #9 Add a flag [feat/flag]", 2)},
		{"no PRs", "gh pr list", "", "no open pull requests in x/y\n", 0, "no open pull requests in x/y"},
		{"another layout", "gh run list", "weird\tlayout\t42\n", "", 0, "weird\tlayout\t42"},
		{"checks", "gh pr checks 1", "build (x)\tpass\t1m\thttps://x.dev/1\t\nlint x\tfail\t2m\thttps://x.dev/2\t\ndeploy\tpending\t0\thttps://x.dev/3\t\ndocs\tskipping\t0\thttps://x.dev/4\t\n", "", 1,
			"checks: 1 pass, 1 fail, 1 pending, 1 skipping\n  fail: lint x  https://x.dev/2\n  pending: deploy"},
		// The body starts after the "--" line; a "---" rule in the body does not cut it.
		{"view", "gh pr view 12", "title:\tFix the parser\nstate:\tOPEN\nreviewers:\t\nnumber:\t12\n--\nSummary line\n\n---\nDetails after the rule\n", "", 0,
			"title: Fix the parser\nstate: OPEN\nnumber: 12\n--\nSummary line\n---\nDetails after the rule"},
	})
}
