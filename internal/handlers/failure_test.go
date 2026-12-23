package handlers

import (
	"fmt"
	"strings"
	"testing"

	"github.com/Kevalgor12/tok-proxy/internal/run"
)

func TestSummarizeGoTestShowsFailureMessages(t *testing.T) {
	raw := `--- FAIL: TestAdd (0.00s)
    math_test.go:12: Add(1, 2) = 4, want 3
--- FAIL: TestSub (0.00s)
    math_test.go:20: Sub(5, 3) = 1, want 2
    math_test.go:21: second check failed
FAIL
FAIL	example.com/math	0.004s
ok  	example.com/strs	0.002s
`
	got := summarizeGoTest(raw, false, 10)
	for _, want := range []string{"2 failed tests in 1 package:", "✗ TestAdd", "math_test.go:12: Add(1, 2) = 4, want 3", "✗ TestSub", "math_test.go:21: second check failed", "1 package passed"} {
		if !strings.Contains(got, want) {
			t.Errorf("go test summary missing %q:\n%s", want, got)
		}
	}
}

func TestSummarizeGoTestBuildFailure(t *testing.T) {
	raw := "# example.com/math\n./math.go:5:2: undefined: foo\nFAIL\texample.com/math [build failed]\nFAIL\n"
	got := summarizeGoTest(raw, false, 10)
	if !strings.Contains(got, "undefined: foo") {
		t.Errorf("build error hidden:\n%s", got)
	}
}

func TestSummarizePytestKeepsReasons(t *testing.T) {
	raw := `=========================== short test summary info ============================
FAILED tests/test_math.py::test_add - AssertionError: assert 4 == 3
ERROR tests/test_db.py - ModuleNotFoundError: No module named 'psycopg'
==================== 1 failed, 5 passed, 1 error in 0.12s ====================
`
	got := summarizePytest(raw, false, 120)
	for _, want := range []string{"test_add - AssertionError: assert 4 == 3", "test_db.py - ModuleNotFoundError", "5 passed"} {
		if !strings.Contains(got, want) {
			t.Errorf("pytest summary missing %q:\n%s", want, got)
		}
	}
}

func TestFilterRunFailureKeepsTheEnd(t *testing.T) {
	var lines []string
	for i := 0; i < 300; i++ {
		lines = append(lines, fmt.Sprintf("compiling module %d", i))
	}
	lines = append(lines, "src/app.ts(3,1): error TS2304: Cannot find name 'x'.", "Build failed with 1 error")
	got := filterRun(strings.Join(lines, "\n"), 1, false)
	if !strings.Contains(got, "Cannot find name 'x'") || !strings.Contains(got, "Build failed with 1 error") {
		t.Errorf("failure tail dropped:\n%s", got[len(got)-200:])
	}
	if strings.Count(got, "\n") > 160 {
		t.Errorf("failure output not capped: %d lines", strings.Count(got, "\n"))
	}
}

func TestFinalizeFailureWithNoOutput(t *testing.T) {
	r := finalize("", run.Result{ExitCode: 2}, "", "x")
	if r.Filtered != "failed (exit 2)" {
		t.Errorf("empty failure = %q", r.Filtered)
	}
	if r := finalize("", run.Result{ExitCode: 0}, "", "x"); r.Filtered != "ok" {
		t.Errorf("empty success = %q", r.Filtered)
	}
}
