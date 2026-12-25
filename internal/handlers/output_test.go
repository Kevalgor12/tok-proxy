package handlers

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Kevalgor12/tok-proxy/internal/config"
	"github.com/Kevalgor12/tok-proxy/internal/run"
	"github.com/Kevalgor12/tok-proxy/internal/util"
)

// shown returns what tok shows for a command line whose program prints out and errOut.
func shown(t *testing.T, line, out, errOut string, exit int) Result {
	t.Helper()
	defer func() { execute = run.Run }()
	execute = func(string, []string) run.Result { return run.Result{Stdout: out, Stderr: errOut, ExitCode: exit} }
	argv := strings.Fields(line)
	tool, args, cfg := argv[0], argv[1:], config.Defaults()
	switch tool {
	case "git":
		return HandleGit(args, false, cfg)
	case "npm", "pnpm", "yarn":
		return HandleNode(tool, args, false)
	case "jest", "vitest", "mocha":
		return HandleJsTests(tool, args, false)
	case "pytest", "rspec", "rake", "playwright":
		return HandleTests(tool, args, false)
	case "eslint", "biome", "prettier":
		return HandleLint(tool, args, false)
	case "env":
		return HandleEnv(tool, args, false)
	case "pip", "pip3":
		return HandlePip(tool, args, false)
	}
	return map[string]func([]string, bool) Result{
		"docker": HandleDocker, "kubectl": HandleKubectl, "gh": HandleGh, "tsc": HandleTsc, "go": HandleGo, "cargo": HandleCargo,
		"ruff": HandleRuff, "golangci-lint": HandleGolangciLint, "rubocop": HandleRubocop, "next": HandleNext, "uv": HandleUv,
		"bundle": HandleBundle, "gem": HandleGem, "prisma": HandlePrisma, "terraform": HandleTerraform, "pulumi": HandlePulumi,
		"curl": HandleCurl, "wget": HandleWget,
	}[tool](args, false)
}

// Output that a handler has no rule for is shown as the command printed it.
func TestUnknownOutputIsShownAsPrinted(t *testing.T) {
	for line, out := range map[string]string{
		"docker ps -q":                        "4c01db0b339c\nd7886598dbe2",
		"docker ps --format {{.Names}}":       "web\ndb",
		"docker compose ps --services":        "web\ndb",
		"docker inspect x":                    "[\n    {\n        \"Id\": \"abc\"\n    }\n]",
		"kubectl get pods -o name":            "pod/a\npod/b",
		"kubectl get pods --no-headers":       "a   1/1   Running   0   2d\nb   0/1   Error     3   2d",
		"kubectl get pod a -o yaml":           "apiVersion: v1\nkind: Pod\nmetadata:\n  name: a",
		"jest --listTests":                    "/x/a.test.js\n/x/b.test.js",
		"vitest list":                         "a.test.ts > one\na.test.ts > two",
		"jest --version":                      "29.7.0",
		"pytest --collect-only -q":            "tests/test_a.py::test_one\ntests/test_a.py::test_two\n\n2 tests collected in 0.01s",
		"playwright test --list":              "Listing tests:\n  a.spec.ts:3:1 › one\nTotal: 1 test in 1 file",
		"rake db:migrate":                     "== 20260101 CreateUsers: migrating\n-- create_table(:users)\n   -> 0.0010s",
		"tsc --showConfig":                    "{\n    \"compilerOptions\": {\n        \"strict\": true\n    }\n}",
		"tsc --version":                       "Version 5.6.2",
		"eslint --version":                    "v9.1.0",
		"prettier a.js":                       "const a = 1;\n\nfoo(  );",
		"prettier -l .":                       "a.js\nb.js",
		"biome check .":                       "a.ts:1:1 lint/style/useConst ━━━\n  ! This let declares a variable that is only assigned once.\nFound 1 warning.",
		"ruff rule F401":                      "# unused-import (F401)\n\n  | a table |",
		"ruff format --check .":               "Would reformat: a.py\n1 file would be reformatted",
		"go env GOOS":                         "linux",
		"go doc fmt.Println":                  "func Println(a ...any) (n int, err error)\n    Println formats using the default formats.",
		"go test -list .":                     "TestA\nTestB",
		"go list ./...":                       "example.com/a\nexample.com/b",
		"cargo --version":                     "cargo 1.80.0",
		"cargo metadata":                      "{\"packages\":[]}",
		"npm ls":                              "app@1.0.0 C:\\app\n+-- react@18.2.0\n`-- vite@5.0.0",
		"npm ls react":                        "app@1.0.0\n└─┬ next@14.0.0\n  └── react@18.2.0",
		"npm view react version":              "18.2.0",
		"npm outdated":                        "Package  Current  Wanted  Latest\nreact     17.0.0  17.0.2  18.2.0",
		"npm run lint":                        "a.js: x is unused",
		"pnpm list":                           "dependencies:\nreact 18.2.0\n\ndevDependencies:\nvite 5.0.0",
		"yarn why react":                      "info Reasons this module exists\n   - \"app\" depends on it",
		"pip show x":                          "Name: x\nVersion: 1.0\nRequires: ",
		"pip freeze":                          "a==1\nb==2",
		"uv pip compile r.in":                 "# made by uv\nanyio==4.0.0\n    # via httpx",
		"gem list":                            "rake (13.0.6)\nrspec (3.12.0)",
		"terraform output":                    "url = \"https://x.dev\"",
		"git branch":                          "* main\n  feature/x\n  fix/y",
		"git branch -a":                       "* main\n  remotes/origin/main",
		"git tag":                             "v1\nv2",
		"git stash list":                      "stash@{0}: WIP on main: 1a2b3c4 x",
		"git blame a.go":                      "1a2b3c4 (Someone 2026-01-01 10:00:00 +0000 1) package a",
		"git show HEAD:notes.md":              "--- \ntitle: x\n--- \n+++ not a patch",
		"git diff --word-diff":                "diff --git a/a b/a\nindex 1..2 100644\n--- a/a\n+++ b/a\n@@ -1 +1 @@\none [-two-]{+three+}",
		"git log --format=%H":                 "1a2b3c4d5e6f\n2b3c4d5e6f7a",
		"git remote -v":                       "origin\thttps://x.dev/a.git (fetch)\norigin\thttps://x.dev/a.git (push)",
		"git config --get user.name":          "Someone",
		"gh repo view":                        "name:\tx\ndescription:\ty\n--\n# Title",
		"gh api repos/x/y":                    "{\"id\":1}",
		"gh pr view 1 --json title -q .title": "Fix the x of y",
		"gh auth status":                      "github.com\n  ✓ Logged in to github.com account someone",
		"curl -s https://x.dev":               "{\"a\": 1}",
		"curl -w %{http_code} -o out x":       "200",
		"pulumi stack ls":                     "NAME  LAST UPDATE\ndev*  1 day ago",
		"env printf hi":                       "hi",
	} {
		got := shown(t, line, out+"\n", "", 0)
		if want := strings.TrimRight(out, "\n"); got.Filtered != want {
			// Blank lines, and the first line of a script, may go.
			if compactLogText(want) != compactLogText(got.Filtered) {
				t.Errorf("%s =\n%s\nwant\n%s", line, got.Filtered, want)
			}
		}
	}
}

// A failed command shows its own message, whatever it is, and never sounds like success.
func TestFailuresShowTheirMessage(t *testing.T) {
	for _, line := range []string{
		"docker ps", "docker images", "docker logs x", "docker compose up -d", "kubectl get pods", "kubectl logs x", "gh pr list", "gh run list", "gh pr checks 1",
		"gh pr view 1", "npm ci", "npm test", "npm ls", "npm outdated", "yarn", "pnpm add x", "jest", "vitest run", "mocha", "pytest", "rspec", "rake test", "playwright test",
		"tsc", "eslint .", "biome check", "prettier --check .", "ruff check", "golangci-lint run", "rubocop", "next build", "go test ./...", "go build", "cargo test", "cargo build",
		"pip install x", "uv sync", "bundle install", "gem install x", "prisma generate", "terraform plan", "pulumi up", "curl https://x.dev", "wget https://x.dev",
		"git push", "git diff", "git log", "git status", "git show x", "git merge x", "env foo",
	} {
		const message = "Cannot connect to the thing: is it running?"
		got := shown(t, line, "", message+"\n", 3)
		if got.Filtered != message || got.Exit != 3 {
			t.Errorf("%s: exit %d, %q", line, got.Exit, got.Filtered)
		}
		if got := shown(t, line, "", "", 3); got.Filtered != "failed (exit 3)" {
			t.Errorf("%s without a message = %q", line, got.Filtered)
		}
	}
	if got := shown(t, "git diff --exit-code", "", "", 1); got.Filtered != "there are differences" {
		t.Errorf("git diff --quiet = %q", got.Filtered)
	}
	if got := shown(t, "git diff", "", "", 0); got.Filtered != "no changes" {
		t.Errorf("git diff = %q", got.Filtered)
	}
}

type outputCase struct {
	name, line, out, errOut string
	exit                    int
	want                    string // all of the output
}

func check(t *testing.T, cases []outputCase) {
	t.Helper()
	for _, c := range cases {
		got := shown(t, c.line, c.out, c.errOut, c.exit)
		if got.Filtered != c.want || got.Exit != c.exit {
			t.Errorf("%s: exit %d\n%s\nwant\n%s", c.name, got.Exit, got.Filtered, c.want)
		}
	}
}

func TestJsTestRunners(t *testing.T) {
	check(t, []outputCase{
		{"jest passes", "jest", "", `PASS src/a.test.js
  math
    ✓ adds (2 ms)
    nested
      √ subtracts
PASS src/b.test.js

Test Suites: 2 passed, 2 total
Tests:       1 skipped, 2 passed, 3 total
Snapshots:   0 total
Time:        1.2 s
Ran all test suites.
`, 0, "Test Suites: 2 passed, 2 total\nTests:       1 skipped, 2 passed, 3 total\nTime:        1.2 s"},
		{"jest fails", "jest", "", `PASS src/b.test.js
FAIL src/a.test.js
  math
    ✓ adds (2 ms)
    ✕ subtracts (3 ms)
  text
    ✓ joins

  ● math › subtracts

    expect(received).toBe(expected)

    Expected: 1
    Received: 2

      at Object.<anonymous> (src/a.test.js:5:13)

FAIL src/c.test.js
  ● Test suite failed to run

    Cannot find module './gone'

Test Suites: 2 failed, 1 passed, 3 total
Tests:       1 failed, 3 passed, 4 total
`, 1, `FAIL src/a.test.js
  math
    ✕ subtracts (3 ms)
  ● math › subtracts
    expect(received).toBe(expected)
    Expected: 1
    Received: 2
      at Object.<anonymous> (src/a.test.js:5:13)
FAIL src/c.test.js
  ● Test suite failed to run
    Cannot find module './gone'
Test Suites: 2 failed, 1 passed, 3 total
Tests:       1 failed, 3 passed, 4 total`},
		{"vitest", "vitest run", ` RUN  v1.6.0 /app

 ✓ src/a.test.ts (3 tests) 5ms
 ❯ src/b.test.ts (2 tests | 1 failed) 8ms
   × b > fails 4ms
     → expected 1 to be 2

⎯⎯⎯⎯⎯⎯⎯ Failed Tests 1 ⎯⎯⎯⎯⎯⎯⎯

 FAIL  src/b.test.ts > b > fails
AssertionError: expected 1 to be 2
 ❯ src/b.test.ts:5:13

 Test Files  1 failed | 1 passed (2)
      Tests  1 failed | 4 passed (5)
   Start at  10:00:00
   Duration  500ms
`, "", 1, ` ❯ src/b.test.ts (2 tests | 1 failed) 8ms
   × b > fails 4ms
     → expected 1 to be 2
⎯⎯⎯⎯⎯⎯⎯ Failed Tests 1 ⎯⎯⎯⎯⎯⎯⎯
 FAIL  src/b.test.ts > b > fails
AssertionError: expected 1 to be 2
 ❯ src/b.test.ts:5:13
 Test Files  1 failed | 1 passed (2)
      Tests  1 failed | 4 passed (5)
   Duration  500ms`},
		{"mocha", "mocha", "\n  Array\n    ✔ works\n    1) breaks\n    - waits\n\n  1 passing (5ms)\n  1 pending\n  1 failing\n\n  1) Array\n       breaks:\n     Error: no\n", "", 1,
			"  Array\n    1) breaks\n    - waits\n  1 passing (5ms)\n  1 pending\n  1 failing\n  1) Array\n       breaks:\n     Error: no"},
		{"npm test with jest", "npm test", "\n> app@1.0.0 test\n> jest\n\n", "PASS a.test.js\nTests:       2 passed, 2 total\n", 0, "> jest\nTests:       2 passed, 2 total"},
	})
	for line, want := range map[string]string{
		"--config x":        "run --config x",
		"a.test.ts":         "run a.test.ts",
		"run a.test.ts":     "run a.test.ts",
		"-t run":            "-t run",
		"related src/a.ts":  "related src/a.ts",
		"bench":             "bench",
		"--version":         "--version",
		"--run --reporter=": "--run --reporter=",
	} {
		if got := strings.Join(vitestRun("vitest", strings.Fields(line)), " "); got != want {
			t.Errorf("vitest %s runs as %q, want %q", line, got, want)
		}
	}
}

func TestOtherTestRunners(t *testing.T) {
	check(t, []outputCase{
		{"pytest passes", "pytest", `============================= test session starts ==============================
platform linux -- Python 3.12.1, pytest-8.0.0, pluggy-1.4.0
rootdir: /app
plugins: cov-4.1.0
collected 12 items

tests/test_a.py ......                                                   [ 50%]
tests/test_b.py ...s..                                                   [100%]

=============================== warnings summary ===============================
tests/test_a.py::test_one
  /app/a.py:3: DeprecationWarning: old
-- Docs: https://docs.pytest.org/en/stable/how-to/capture-warnings.html
================== 11 passed, 1 skipped, 1 warning in 0.12s ===================
`, "", 0, "tests/test_b.py ...s..                                                   [100%]\n[... 4 lines omitted: warnings ...]\n" +
			"================== 11 passed, 1 skipped, 1 warning in 0.12s ==================="},
		{"pytest -v", "pytest -v", "tests/test_a.py::test_x[1 failed-2] PASSED [ 50%]\ntests/test_a.py::test_y FAILED [100%]\n" +
			"=== FAILURES ===\n___ test_y ___\nE   assert 4 == 3\n=== short test summary info ===\nFAILED tests/test_a.py::test_y - assert 4 == 3\n=== 1 failed, 1 passed in 0.10s ===\n", "", 1,
			"tests/test_a.py::test_y FAILED [100%]\n=== FAILURES ===\n___ test_y ___\nE   assert 4 == 3\n=== short test summary info ===\nFAILED tests/test_a.py::test_y - assert 4 == 3\n=== 1 failed, 1 passed in 0.10s ==="},
		{"pytest -s", "pytest -s", "collected 2 items\n\ntests/test_a.py Connecting ...\nRetrying ...\n..\n\n=== 2 passed in 0.10s ===\n", "", 0, "tests/test_a.py Connecting ...\nRetrying ...\n=== 2 passed in 0.10s ==="},
		{"pytest -sv", "pytest -sv", "collected 3 items\n\ntests/test_a.py::test_x PASSED\ntests/test_a.py::test_y hello\nPASSED\ntests/test_a.py::test_z FAILED\n\n=== FAILURES ===\nE   assert 4 == 3\n=== 1 failed, 2 passed in 0.10s ===\n", "", 1,
			"tests/test_a.py::test_y hello\ntests/test_a.py::test_z FAILED\n=== FAILURES ===\nE   assert 4 == 3\n=== 1 failed, 2 passed in 0.10s ==="},
		{"pytest -n 2 -v", "pytest -n 2 -v", "created: 2/2 workers\n2 workers [2 items]\n\nscheduling tests via LoadScheduling\n\ntests/test_a.py::test_x \ntests/test_a.py::test_y \n[gw0] [ 50%] PASSED tests/test_a.py::test_x \n[gw1] [100%] FAILED tests/test_a.py::test_y \n\n=== FAILURES ===\nE   assert 4 == 3\n=== 1 failed, 1 passed in 0.10s ===\n", "", 1,
			"[gw1] [100%] FAILED tests/test_a.py::test_y \n=== FAILURES ===\nE   assert 4 == 3\n=== 1 failed, 1 passed in 0.10s ==="},
		{"pytest without tests", "pytest", "collected 0 items\n\n=== no tests ran in 0.01s ===\n", "", 5, "collected 0 items\n\n=== no tests ran in 0.01s ==="},
		{"rspec", "rspec", "..F*\n\nPending:\n  1) X waits\n\nFailures:\n\n  1) X works\n     Failure/Error: expect(1).to eq 2\n\nFinished in 0.01 seconds\n4 examples, 1 failure, 1 pending\n\nFailed examples:\n\nrspec ./a_spec.rb:5 # X works\n", "", 1,
			"Pending:\n  1) X waits\nFailures:\n  1) X works\n     Failure/Error: expect(1).to eq 2\nFinished in 0.01 seconds\n4 examples, 1 failure, 1 pending\nFailed examples:\nrspec ./a_spec.rb:5 # X works"},
		{"minitest", "rake test", "Run options: --seed 1\n\n# Running:\n\n..F\n\nFinished in 0.01s, 300 runs/s.\n\n  1) Failure:\nXTest#test_a [a_test.rb:5]:\nExpected 1\n\n3 runs, 3 assertions, 1 failures, 0 errors, 0 skips\n", "", 1,
			"  1) Failure:\nXTest#test_a [a_test.rb:5]:\nExpected 1\n3 runs, 3 assertions, 1 failures, 0 errors, 0 skips"},
		{"playwright", "playwright test", "\nRunning 2 tests using 1 worker\n\n  ok 1 [chromium] › a.spec.ts:3:1 › one (1.2s)\n  x  2 [chromium] › a.spec.ts:9:1 › two (1.0s)\n\n  1) a.spec.ts:9:1 › two\n    Error: no\n\n  1 failed\n    a.spec.ts:9:1 › two\n  1 passed (3.0s)\n", "", 1,
			"Running 2 tests using 1 worker\n  x  2 [chromium] › a.spec.ts:9:1 › two (1.0s)\n  1) a.spec.ts:9:1 › two\n    Error: no\n  1 failed\n    a.spec.ts:9:1 › two\n  1 passed (3.0s)"},
		{"go test passes", "go test ./...", "ok  \texample.com/a\t0.004s\nok  \texample.com/b\t(cached)\n?   \texample.com/c\t[no test files]\nok  \texample.com/d\t0.1s [no tests to run]\n", "", 0,
			"2 packages passed\n1 package with no tests to run"},
		{"go test fails", "go test ./...", `# example.com/c [example.com/c.test]
c/c_test.go:5:2: undefined: foo
--- FAIL: TestAdd (0.00s)
    math_test.go:12: Add(1, 2) = 4, want 3
FAIL
FAIL	example.com/math	0.004s
panic: runtime error: index out of range

goroutine 1 [running]:
FAIL	example.com/c [build failed]
ok  	example.com/strs	0.002s
FAIL
`, "", 1, `# example.com/c [example.com/c.test]
c/c_test.go:5:2: undefined: foo
--- FAIL: TestAdd (0.00s)
    math_test.go:12: Add(1, 2) = 4, want 3
FAIL
FAIL	example.com/math	0.004s
panic: runtime error: index out of range
goroutine 1 [running]:
FAIL	example.com/c [build failed]
FAIL
1 package passed`},
		{"go test -v -cover", "go test -v -cover ./...", "=== RUN   TestA\n    a_test.go:5: seen\n--- PASS: TestA (0.00s)\n=== RUN   TestB\n--- SKIP: TestB (0.00s)\nPASS\ncoverage: 50.0% of statements\nok  \texample.com/a\t0.004s\tcoverage: 50.0% of statements\n", "", 0,
			"    a_test.go:5: seen\n--- SKIP: TestB (0.00s)\ncoverage: 50.0% of statements\nok  \texample.com/a\t0.004s\tcoverage: 50.0% of statements"},
		{"go bench", "go test -bench .", "goos: linux\nBenchmarkA-8   100   5 ns/op\nPASS\nok  \texample.com/a\t1.0s\n", "", 0, "goos: linux\nBenchmarkA-8   100   5 ns/op\n1 package passed"},
		{"cargo test", "cargo test", "\nrunning 2 tests\ntest a::one ... ok\ntest a::two ... FAILED\n\nfailures:\n\n---- a::two stdout ----\nassertion failed\n\nfailures:\n    a::two\n\ntest result: FAILED. 1 passed; 1 failed; 0 ignored; 0 measured; 0 filtered out\n",
			"   Compiling x v0.1.0 (/x)\n    Finished test [unoptimized] target(s) in 1s\n     Running unittests src/lib.rs\nerror: test failed, to rerun pass `--lib`\n", 101,
			"test a::two ... FAILED\nfailures:\n---- a::two stdout ----\nassertion failed\nfailures:\n    a::two\ntest result: FAILED. 1 passed; 1 failed; 0 ignored; 0 measured; 0 filtered out\nerror: test failed, to rerun pass `--lib`"},
	})
}

func TestCompilersAndLinters(t *testing.T) {
	check(t, []outputCase{
		{"tsc", "tsc --noEmit", "src/a.ts(1,2): error TS2304: Cannot find name 'x'.\nsrc/a.ts(5,1): error TS2304: Cannot find name 'x'.\nsrc/b.ts(3,4): error TS2322: Type 'A' is not assignable to type 'B'.\n  Property 'c' is missing in type 'A'.\nerror TS5023: Unknown compiler option 'y'.\n", "", 2,
			"3 errors in 2 files\nerror TS5023: Unknown compiler option 'y'.\nsrc/a.ts\n  1:2, 5:1 TS2304 Cannot find name 'x'.\nsrc/b.ts\n  3:4 TS2322 Type 'A' is not assignable to type 'B'.\n    Property 'c' is missing in type 'A'."},
		{"tsc without errors", "tsc", "", "", 0, "no errors"},
		{"eslint", "eslint .", "\n/elsewhere/app/[slug]/page.tsx\n  1:5   error    Unexpected console statement  no-console\n  20:1  warning  Missing semicolon             semi\n  3:1   error    Parsing error: Unexpected token\n\n✖ 3 problems (2 errors, 1 warning)\n", "", 1,
			"/elsewhere/app/[slug]/page.tsx\n  1:5 error Unexpected console statement  no-console\n  20:1 warning Missing semicolon  semi\n  3:1 error Parsing error: Unexpected token\n✖ 3 problems (2 errors, 1 warning)"},
		{"eslint with warnings only", "eslint .", "\nC:\\other\\a.js\n  2:1  warning  Missing semicolon  semi\n\n✖ 1 problem (0 errors, 1 warning)\n", "", 0,
			"C:\\other\\a.js\n  2:1 warning Missing semicolon  semi\n✖ 1 problem (0 errors, 1 warning)"},
		{"prettier", "prettier --check .", "Checking formatting...\n", "[warn] a.js\n[warn] Code style issues found in the above file.\n", 1, "[warn] a.js\n[warn] Code style issues found in the above file."},
		{"go build", "go build ./...", "", "go: downloading example.com/x v1.0.0\n# example.com/a\n./a.go:5:2: undefined: warnUser\n./a.go:9:1: missing return\n", 1, "# example.com/a\n./a.go:5:2: undefined: warnUser\n./a.go:9:1: missing return"},
		{"cargo build", "cargo build", "", "   Compiling x v0.1.0\nerror[E0308]: mismatched types\n --> src/main.rs:2:18\n  |\n2 |     let x: i32 = \"a\";\n  |                  ^^^ expected `i32`\n\nerror: could not compile `x`\n", 101,
			"error[E0308]: mismatched types\n --> src/main.rs:2:18\n  |\n2 |     let x: i32 = \"a\";\n  |                  ^^^ expected `i32`\nerror: could not compile `x`"},
		{"ruff", "ruff check --exit-zero", "F401 [*] `os` imported but unused\n --> a.py:1:8\n  |\n1 | import os\n  |        ^^\n  |\nhelp: Remove unused import: `os`\n\nFound 1 error.\n", "", 0,
			"F401 [*] `os` imported but unused\n --> a.py:1:8\nhelp: Remove unused import: `os`\nFound 1 error."},
		{"ruff check --diff", "ruff check --diff", "--- a.py\n+++ a.py\n@@ -1,4 +1,3 @@\n-import os\n x = (a\n      | b\n      | c)\n\n", "Would fix 1 error.\n", 1, "--- a.py\n+++ a.py\n@@ -1,4 +1,3 @@\n-import os\n x = (a\n      | b\n      | c)\n\nWould fix 1 error."},
		{"golangci-lint", "golangci-lint run", "a.go:10:5: Error return value is not checked (errcheck)\n\tfoo()\n\t   ^\n1 issues:\n* errcheck: 1\n", "", 1, "a.go:10:5: Error return value is not checked (errcheck)\n1 issues:\n* errcheck: 1"},
		{"rubocop", "rubocop", "Inspecting 2 files\nC.\n\nOffenses:\n\na.rb:1:1: C: Style/X: Do it.\nfoo  bar\n^^^\n\n2 files inspected, 1 offense detected\n", "", 1, "a.rb:1:1: C: Style/X: Do it.\n2 files inspected, 1 offense detected"},
		{"next build", "next build", "   ▲ Next.js 14.2.3\n\n   Creating an optimized production build ...\n ✓ Compiled with warnings\n\n./app/(auth)/page.tsx\n4:9  Warning: 'x' is assigned a value but never used.\n   Collecting page data ...\n", "", 0,
			"   ▲ Next.js 14.2.3\n ✓ Compiled with warnings\n./app/(auth)/page.tsx\n4:9  Warning: 'x' is assigned a value but never used."},
	})

	// A long list keeps its start and the total, and says how often each rule was broken.
	var b strings.Builder
	for i := 1; i <= 400; i++ {
		fmt.Fprintf(&b, "  %d:1  error  Do not  no-x\n", i)
	}
	got := shown(t, "eslint .", "a.js\n"+b.String()+"✖ 400 problems\n", "", 1).Filtered
	if !strings.HasPrefix(got, "a.js\n  1:1 error Do not  no-x\n") || !util.WasTruncated(got) || !strings.HasSuffix(got, "✖ 400 problems\nBy rule: no-x 400") {
		t.Errorf("long eslint list:\n%s", got)
	}
}

// Only a list with rules ends with them.
func TestLongLintOutputWithoutRules(t *testing.T) {
	got := shown(t, "eslint -f unix .", strings.Repeat("a.js:1:1: Bad thing.\n", 400), "", 1).Filtered
	if strings.Contains(got, "By rule") || !strings.HasSuffix(got, "a.js:1:1: Bad thing.") {
		t.Errorf("ends with\n%s", got[max(0, len(got)-120):])
	}
}

func TestEslintPathsAreRelative(t *testing.T) {
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	got := shown(t, "eslint .", filepath.Join(cwd, "src", "a.js")+"\n  1:1  error  No  x\n", "", 1).Filtered
	if got != "src/a.js\n  1:1 error No  x" {
		t.Errorf("eslint = %q", got)
	}
}

func TestContainers(t *testing.T) {
	check(t, []outputCase{
		{"docker ps", "docker ps -a", "CONTAINER ID   IMAGE     COMMAND       CREATED       STATUS                     PORTS                  NAMES\n" +
			"4c01db0b339c   web:1     \"node a.js\"   2 hours ago   Up 2 hours                 0.0.0.0:80->3000/tcp   web\n" +
			"d7886598dbe2   db        \"postgres\"    2 hours ago   Restarting (1) 5 seconds                          db\n", "", 0,
			"CONTAINER ID  IMAGE  COMMAND  CREATED  STATUS  PORTS  NAMES\n4c01db0b339c  web:1  \"node a.js\"  2 hours ago  Up 2 hours  0.0.0.0:80->3000/tcp  web\n" +
				"d7886598dbe2  db  \"postgres\"  2 hours ago  Restarting (1) 5 seconds  -  db"},
		{"no containers", "docker ps", "CONTAINER ID   IMAGE     COMMAND   CREATED   STATUS    PORTS     NAMES\n", "", 0, "CONTAINER ID   IMAGE     COMMAND   CREATED   STATUS    PORTS     NAMES"},
		{"kubectl get", "kubectl -n x get pods", "NAME    READY   STATUS             RESTARTS      AGE\nweb-1   1/1     Running            0             2d\ndb-0    0/1     CrashLoopBackOff   12 (3m ago)   2d\n", "", 0,
			"NAME  READY  STATUS  RESTARTS  AGE\nweb-1  1/1  Running  0  2d\ndb-0  0/1  CrashLoopBackOff  12 (3m ago)  2d"},
		{"kubectl get nothing", "kubectl get pods", "", "No resources found in default namespace.\n", 0, "No resources found in default namespace."},
		{"docker build", "docker build .", "", "#1 [internal] load build definition\n#1 transferring dockerfile: 32B done\n#1 DONE 0.0s\n#5 [2/3] RUN npm ci\n#5 1.2 npm error missing\n#5 ERROR: process did not complete: exit code: 1\n", 1,
			"#1 [internal] load build definition\n#5 [2/3] RUN npm ci\n#5 1.2 npm error missing\n#5 ERROR: process did not complete: exit code: 1"},
		{"compose up", "docker compose up -d", "", " Container app-db-1  Running\n Container app-web-1  Recreate\n Container app-web-1  Recreated\n Container app-web-1  Starting\n Container app-web-1  Started\n", 0,
			" Container app-db-1  Running\n Container app-web-1  Recreated\n Container app-web-1  Started"},
		{"docker pull", "docker pull x", "1.0: Pulling from x\n4c01db0b339c: Pulling fs layer\n4c01db0b339c: Pull complete\nDigest: sha256:abc\nStatus: Downloaded newer image for x:1.0\n", "", 0,
			"1.0: Pulling from x\nDigest: sha256:abc\nStatus: Downloaded newer image for x:1.0"},
	})

	// A log keeps its order and its end, where the crash is.
	var b strings.Builder
	for i := 0; i < 300; i++ {
		fmt.Fprintf(&b, "2026-12-25T10:00:%02dZ GET /health 200\n2026-12-25T10:00:%02dZ job %d done\n", i%60, i%60, i)
	}
	b.WriteString("2026-12-25T10:09:00Z panic: out of memory\n2026-12-25T10:09:00Z exiting\n")
	for _, line := range []string{"docker logs web", "docker compose -f x.yml logs web", "kubectl -n x logs web"} {
		got := shown(t, line, b.String(), "", 0).Filtered
		if !strings.HasSuffix(got, "2026-12-25T10:00:59Z job 299 done\n2026-12-25T10:09:00Z panic: out of memory\n2026-12-25T10:09:00Z exiting") ||
			!strings.Contains(got, "GET /health 200 (×300)") || !util.WasTruncated(got) {
			t.Errorf("%s:\n%s", line, got)
		}
	}
}

func TestPackageManagers(t *testing.T) {
	check(t, []outputCase{
		{"npm install", "npm install", "\nadded 120 packages, and audited 121 packages in 5s\n\n12 packages are looking for funding\n  run `npm fund` for details\n\n2 high severity vulnerabilities\n",
			"npm warn deprecated a@1.0.0: old\nnpm warn deprecated b@1.0.0: old\nnpm notice New minor version of npm available!\n", 0,
			"added 120 packages, and audited 121 packages in 5s\n2 high severity vulnerabilities\n[+2 more: deprecated packages]"},
		{"npm install fails", "npm ci", "", "npm error code ERESOLVE\nnpm error While resolving: app@1.0.0\nnpm error Found: react@18\nnpm error Could not resolve dependency\nnpm error peer react@17 from x\nnpm error Fix the conflict\n", 1,
			"npm error code ERESOLVE\nnpm error While resolving: app@1.0.0\nnpm error Found: react@18\nnpm error Could not resolve dependency\nnpm error peer react@17 from x\nnpm error Fix the conflict"},
		{"pnpm install", "pnpm --filter web install", "Lockfile is up to date, resolution step is skipped\nPackages: +12\n++++++++++++\nProgress: resolved 12, reused 12, downloaded 0, added 12, done\n\ndependencies:\n+ react 18.2.0\n\nIgnored build scripts: esbuild.\nDone in 1.2s\n", "", 0,
			"Packages: +12\ndependencies:\n+ react 18.2.0\nIgnored build scripts: esbuild.\nDone in 1.2s"},
		{"npm run build", "npm run build", "\n> app@1.0.0 build\n> vite build\n\ndist/a.js  10 kB\nwarning: big chunk\nbuilt in 1s\n", "", 0, "> vite build\ndist/a.js  10 kB\nwarning: big chunk\nbuilt in 1s"},
		{"nothing outdated", "npm outdated", "", "", 0, "nothing is outdated"},
		{"pip install", "pip install -r r.txt", "Collecting a\n  Downloading a-1.whl (5 kB)\nRequirement already satisfied: b in /x\nInstalling collected packages: a\nSuccessfully installed a-1\n", "ERROR: pip's dependency resolver does not take into account all packages: c 1 requires a<1\n[notice] A new release of pip is available\n", 0,
			"Successfully installed a-1\nERROR: pip's dependency resolver does not take into account all packages: c 1 requires a<1"},
		{"pnpm deprecated", "pnpm install", " WARN  deprecated a@1.0.0: old\n WARN  6 deprecated subdependencies found: b@1.0.0, c@1.0.0\nDone in 1.2s\n", "", 0, "Done in 1.2s\n[+7 more: deprecated packages]"},
		{"yarn berry", "yarn install", "➤ YN0000: · Yarn 4.5.0\n➤ YN0000: ┌ Resolution step\n➤ YN0085: │ + left-pad@npm:1.3.0\n➤ YN0000: └ Completed in 0s 345ms\n➤ YN0000: · Done in 0s 500ms\n", "", 0, "➤ YN0085: │ + left-pad@npm:1.3.0"},
		{"yarn berry warns", "yarn install", "➤ YN0000: · Yarn 4.5.0\n➤ YN0002: │ app@workspace:. doesn't provide react (p1a2b3), requested by x.\n➤ YN0000: · Done with warnings in 0s 500ms\n", "", 0,
			"➤ YN0002: │ app@workspace:. doesn't provide react (p1a2b3), requested by x.\n➤ YN0000: · Done with warnings in 0s 500ms"},
		{"yarn berry fails", "yarn install", "➤ YN0000: · Yarn 4.5.0\n➤ YN0000: ┌ Fetch step\n➤ YN0035: │ x@npm:1.0.0: Package not found\n➤ YN0000: └ Completed in 0s 100ms\n➤ YN0000: · Failed with errors in 0s 200ms\n", "", 1,
			"➤ YN0035: │ x@npm:1.0.0: Package not found\n➤ YN0000: · Failed with errors in 0s 200ms"},
		{"pip install, new layout", "pip install a", "Collecting a\nDownloading a-1-py3-none-any.whl (62 kB)\nUsing cached b-1-py3-none-any.whl (5 kB)\n     |████████████████████████████████| 61 kB 1.2 MB/s\nInstalling collected packages: b, a\nSuccessfully installed a-1 b-1\n", "", 0, "Successfully installed a-1 b-1"},
		{"pip build fails", "pip install a", "  error: subprocess-exited-with-error\n      error[E0308]: mismatched types\n        |\n      2 |     let x: i32 = \"a\";\n        |            ---   ^^^ expected `i32`\n        |            |\n        |            |   expected due to this\n", "", 1,
			"  error: subprocess-exited-with-error\n      error[E0308]: mismatched types\n        |\n      2 |     let x: i32 = \"a\";\n        |            ---   ^^^ expected `i32`\n        |            |\n        |            |   expected due to this"},
		{"pip satisfied", "pip install b", "Requirement already satisfied: b in /x\n", "", 0, "all requirements are already satisfied"},
		{"pip list", "pip list", "Package    Version\n---------- -------\nrequests   2.31.0\n", "", 0, "Package  Version\n---------- -------\nrequests  2.31.0"},
		{"uv sync", "uv sync", "", "Resolved 12 packages in 5ms\nDownloading x (5 MiB)\nPrepared 1 package in 1s\nInstalled 1 package in 2ms\n + x==1.0\n", 0, "Resolved 12 packages in 5ms\nInstalled 1 package in 2ms\n + x==1.0"},
		{"bundle", "bundle install", "Using rake 13.0\nFetching rack 3.0\nInstalling rack 3.0\nBundle complete! 5 Gemfile dependencies, 20 gems now installed.\nUse `bundle info [gemname]` to see where a bundled gem is installed.\n", "", 0,
			"Installing rack 3.0\nBundle complete! 5 Gemfile dependencies, 20 gems now installed."},
		{"prisma", "prisma migrate dev", "Environment variables loaded from .env\nPrisma schema loaded from prisma/schema.prisma\n\n⚠️  Warnings for the current datasource:\n  • You are about to drop the column `x` on the `User` table, which still contains 5 non-null values.\n", "", 0,
			"⚠️  Warnings for the current datasource:\n  • You are about to drop the column `x` on the `User` table, which still contains 5 non-null values."},
	})
	// pip and pip3 may belong to different Pythons.
	defer func() { execute = run.Run }()
	started := ""
	execute = func(cmd string, _ []string) run.Result { started = cmd; return run.Result{} }
	if HandlePip("pip3", []string{"list"}, false); started != "pip3" {
		t.Errorf("pip3 list ran %s", started)
	}
}

func TestTerraform(t *testing.T) {
	plan := `aws_vpc.main: Refreshing state... [id=vpc-1]

Terraform used the selected providers to generate the following execution
plan. Resource actions are indicated with the following symbols:
  + create
  ~ update in-place
-/+ destroy and then create replacement

Terraform will perform the following actions:

  # aws_instance.web will be updated in-place
  ~ resource "aws_instance" "web" {
        id            = "i-1"
      ~ instance_type = "t2.micro" -> "t3.micro"
        tags          = {
          + "a" = "b"
        }
    }

  # aws_old.x will be destroyed
  - resource "aws_old" "x" {
      - name = "x" -> null
    }

  # aws_db.main must be replaced
-/+ resource "aws_db" "main" {
      ~ engine = "a" -> "b" # forces replacement
      + arn    = (known after apply)
    }

  # aws_s3.logs will be created
  + resource "aws_s3" "logs" {
      + bucket = "logs"
    }

Plan: 2 to add, 1 to change, 1 to destroy.

Warning: Deprecated attribute
`
	want := `  # aws_instance.web will be updated in-place
      ~ instance_type = "t2.micro" -> "t3.micro"
          + "a" = "b"
  # aws_old.x will be destroyed
  # aws_db.main must be replaced
      ~ engine = "a" -> "b" # forces replacement
  # aws_s3.logs will be created
Plan: 2 to add, 1 to change, 1 to destroy.
Warning: Deprecated attribute
[+6 more attribute lines]`
	check(t, []outputCase{
		{"plan", "terraform plan", plan, "", 0, want},
		{"plan -detailed-exitcode", "terraform -chdir=x plan -detailed-exitcode", plan, "", 2, want},
		{"no changes", "terraform plan", "aws_vpc.main: Refreshing state... [id=vpc-1]\n\nNo changes. Your infrastructure matches the configuration.\n", "", 0, "No changes. Your infrastructure matches the configuration."},
		{"apply", "terraform apply -auto-approve", "aws_s3.logs: Creating...\naws_s3.logs: Still creating... [10s elapsed]\naws_s3.logs: Creation complete after 12s [id=logs]\n\nApply complete! Resources: 1 added, 0 changed, 0 destroyed.\n\nOutputs:\n\nurl = \"x\"\n", "", 0,
			"aws_s3.logs: Creation complete after 12s [id=logs]\nApply complete! Resources: 1 added, 0 changed, 0 destroyed.\nOutputs:\nurl = \"x\""},
	})
}

// However long a plan is, it shows what will be destroyed.
func TestLongPlans(t *testing.T) {
	var b strings.Builder
	for i := 1; i <= 300; i++ {
		fmt.Fprintf(&b, "  # aws_s3.b%d will be created\n  + resource \"aws_s3\" \"b%d\" {\n      + bucket = \"b%d\"\n    }\n\n", i, i, i)
		if i == 100 {
			b.WriteString("  # aws_db.main will be destroyed\n  # (because aws_db.main is not in configuration)\n  - resource \"aws_db\" \"main\" {\n      - name = \"main\" -> null\n    }\n\n")
			b.WriteString("  # aws_vm.web must be replaced\n-/+ resource \"aws_vm\" \"web\" {\n      ~ ami = \"a\" -> \"b\" # forces replacement\n    }\n\n")
		}
	}
	b.WriteString("Plan: 301 to add, 0 to change, 2 to destroy.\n")
	got := shown(t, "terraform plan", b.String(), "", 0).Filtered
	for _, want := range []string{"# aws_db.main will be destroyed", "# aws_vm.web must be replaced", "# forces replacement", "Plan: 301 to add"} {
		if !strings.Contains(got, want) || !util.WasTruncated(got) {
			t.Errorf("no %q in\n%s", want, got)
		}
	}

	b.Reset()
	b.WriteString("Previewing update (dev):\n     Type              Name   Plan\n")
	for i := 1; i <= 300; i++ {
		fmt.Fprintf(&b, " +   ├─ aws:s3:Bucket  b%d     create\n", i)
		if i == 100 {
			b.WriteString(" -   ├─ aws:rds:Db     main   delete\n +-  ├─ aws:ec2:Vm     web    replace\n")
		}
	}
	b.WriteString("Resources:\n    + 301 to create\n    - 1 to delete\n")
	got = shown(t, "pulumi preview", b.String(), "", 0).Filtered
	for _, want := range []string{"main   delete", "web    replace", "- 1 to delete"} {
		if !strings.Contains(got, want) {
			t.Errorf("no %q in\n%s", want, got)
		}
	}
}

func TestHTTP(t *testing.T) {
	const meter = "  % Total    % Received % Xferd  Average Speed   Time    Time     Time  Current\n                                 Dload  Upload   Total   Spent    Left  Speed\n" +
		"  0     0    0     0    0     0      0      0 --:--:-- --:--:-- --:--:--     0\r100   200  100   200    0     0   1000      0 --:--:-- --:--:-- --:--:--  1000\n"
	check(t, []outputCase{
		{"empty", "curl https://x.dev", "", meter, 0, "(empty response)"},
		{"to a file", "curl -o a https://x.dev", "", meter, 0, "ok"},
		{"failed", "curl https://x.dev", "", meter + "curl: (6) Could not resolve host: x.dev\n", 6, "curl: (6) Could not resolve host: x.dev"},
		{"verbose", "curl -v https://x.dev", "hello\n", meter + "> GET / HTTP/1.1\n< HTTP/1.1 200 OK\n", 0, "> GET / HTTP/1.1\n< HTTP/1.1 200 OK\nhello"},
		{"carriage returns", "curl https://x.dev/a.csv", "a,b\r1,2\r3,4\n", "", 0, "a,b\r1,2\r3,4"},
		{"wget headers", "wget -qSO- https://x.dev/a", "hello\n", "  HTTP/1.1 200 OK\n  Content-Length: 5\n", 0, "  HTTP/1.1 200 OK\n  Content-Length: 5\nhello"},
		{"wget to stdout", "wget -O- https://x.dev/a", "hello\n", "--2026-12-25 10:00:00--  https://x.dev/a\nHTTP request sent, awaiting response... 200 OK\nLength: 5 [text/plain]\n\n2026-12-25 10:00:00 (1 MB/s) - written to stdout [5/5]\n", 0, "hello"},
		{"wget", "wget https://x.dev/a", "", "--2026-12-25 10:00:00--  https://x.dev/a\nResolving x.dev... 1.2.3.4\nHTTP request sent, awaiting response... 200 OK\nLength: 100 [text/plain]\nSaving to: 'a'\n\n     0K                       100% 1M=0s\n\n2026-12-25 10:00:00 (1 MB/s) - 'a' saved [100/100]\n", 0,
			"HTTP request sent, awaiting response... 200 OK\n2026-12-25 10:00:00 (1 MB/s) - 'a' saved [100/100]"},
	})
	for name, body := range map[string]string{
		"JSON":     `{"data":"` + strings.Repeat("x", 9000) + `"}`,
		"web page": "<!DOCTYPE html><html><title>Hi</title><script>var a = 1 < 2;</script><style>p{}</style><p>Text here</p>" + strings.Repeat("<p>more</p>", 900) + "</html>",
		"one line": strings.Repeat("é", 9000),
	} {
		got := shown(t, "curl https://x.dev", body, "", 0).Filtered
		if len(got) > 5000 || !util.WasTruncated(got) || strings.Contains(got, "var a") || strings.Contains(got, "\ufffd") {
			t.Errorf("%s of %d bytes, shown with %d:\n%.300s", name, len(body), len(got), got)
		}
	}
	// What -w adds to the end stays.
	long := `{"data":"` + strings.Repeat("x", 9000) + `"}`
	for name, body := range map[string]string{"JSON": long + "\n200", "JSON on the same line": long + "200", "one line": strings.Repeat("é", 9000) + "200"} {
		if got := shown(t, "curl -w %{http_code} x", body, "", 0).Filtered; !strings.HasSuffix(got, "200") || len(got) > 5000 || !util.WasTruncated(got) {
			t.Errorf("%s with the status shown as\n%.300s", name, got)
		}
	}
	if got := shown(t, "curl x", "[1,\n2]", "", 0).Filtered; got != "[1,\n2]" {
		t.Errorf("small JSON = %q", got)
	}
}

func TestGitOutput(t *testing.T) {
	// A long file is cut once, with the right count.
	var rows []string
	for i := 1; i <= 400; i++ {
		rows = append(rows, fmt.Sprintf("row %d", i))
	}
	if got := shown(t, "git show HEAD:a.txt", strings.Join(rows, "\n")+"\n", "", 0).Filtered; !strings.Contains(got, "row 100\n[... 250 lines omitted ...]\nrow 351\n") {
		t.Errorf("long file:\n%s", got)
	}
	if got := shown(t, "git show HEAD:a.txt", "", "", 0).Filtered; got != "(no output)" {
		t.Errorf("empty file = %q", got)
	}

	commit := func(n int, body string) string {
		return fmt.Sprintf("commit %040d\nAuthor: Someone <a@b.c>\nDate:   Mon Jan 1 10:00:00 2001 +0000\n\n    Subject %d\n%s\n", n, n, body)
	}
	age := shortRelative("Mon Jan 1 10:00:00 2001 +0000")
	const body = "    \n    Why it was done.\n    Refs: 5\n"
	check(t, []outputCase{
		{"push", "git push", "", "Enumerating objects: 5, done.\nWriting objects: 100% (3/3), 300 bytes, done.\nremote: Resolving deltas: 100% (1/1)\nremote: \nremote: Create a pull request by visiting:\nremote:      https://x.dev/pull/new/a\nTo https://x.dev/a.git\n * [new branch]      a -> a\n", 0,
			"remote: Create a pull request by visiting:\nremote:      https://x.dev/pull/new/a\nTo https://x.dev/a.git\n * [new branch]      a -> a"},
		{"add with line endings", "git add .", "", "warning: in the working copy of 'a.txt', LF will be replaced by CRLF the next time Git touches it\n", 0, "ok"},
		{"commit", "git commit -m x", "[main 1a2b3c4] x\n 1 file changed, 1 insertion(+)\n", "", 0, "[main 1a2b3c4] x\n 1 file changed, 1 insertion(+)"},
		{"merge conflict", "git merge x", "Auto-merging a.txt\nCONFLICT (content): Merge conflict in a.txt\nAutomatic merge failed; fix conflicts and then commit the result.\n", "", 1, "Auto-merging a.txt\nCONFLICT (content): Merge conflict in a.txt\nAutomatic merge failed; fix conflicts and then commit the result."},
		{"log of one", "git log -1", commit(1, body), "", 0, "0000000 Subject 1 (" + age + ")\n  Why it was done.\n  Refs: 5"},
		{"log of four", "git log -4", commit(1, body) + commit(2, "") + commit(3, "") + commit(4, ""), "", 0, "0000000 Subject 1 (" + age + ") (+2 lines)\n0000000 Subject 2 (" + age + ")\n0000000 Subject 3 (" + age + ")\n0000000 Subject 4 (" + age + ")"},
		{"diff with a warning", "git diff", "diff --git a/a b/a\nindex 1..2 100644\n--- a/a\n+++ b/a\n@@ -1 +1 @@\n-x\n+y\n", "warning: something odd\n", 0, "a (+1 -1)\n@@ -1 +1 @@\n-x\n+y\nwarning: something odd"},
	})
	// Lines of a change that look like the headers of a diff are still only changes.
	const tricky = "diff --git a/a b/a\n--- a/a\n+++ b/a\n@@ -1,3 +1,3 @@\n--- old\n+++ new\n+diff --cc x\n \n-diff --git a/z b/z\n\\ No newline at end of file\n"
	if got := shown(t, "git diff", tricky, "", 0).Filtered; got != "a (+2 -2)\n@@ -1,3 +1,3 @@\n--- old\n+++ new\n+diff --cc x\n \n-diff --git a/z b/z\n\\ No newline at end of file" {
		t.Errorf("diff of a diff:\n%s", got)
	}
	const merge = "diff --cc a\nindex 1,2..3\n--- a/a\n+++ b/a\n@@@ -1,1 -1,1 +1,1 @@@\n- x\n -y\n++z\n"
	if got := shown(t, "git show", merge, "", 0).Filtered; got+"\n" != merge {
		t.Errorf("merge diff:\n%s", got)
	}
	if got := gitStatusCounts("## main\nUU a\nAA b\n M c\nA  d\nR  e -> f\n?? g\n"); got != "2C 1M 1N 1R 1U" {
		t.Errorf("counts = %q", got)
	}
	if got := formatGitStatus("On branch x\nYou have unmerged paths.\n\nUnmerged paths:\n\tboth modified:   a.go\n", true, 150); got != "1C" {
		t.Errorf("ultra status in a conflict = %q", got)
	}
}

// Lines that say what happened are not noise.
func TestResultsStay(t *testing.T) {
	check(t, []outputCase{
		{"pip error", "pip install psycopg2", "Collecting psycopg2\n  Downloading psycopg2-2.9.tar.gz (379 kB)\n     ━━━━━━━━━━━━━━━ 379.9/379.9 kB 2.1 MB/s eta 0:00:00\n", "  error: subprocess-exited-with-error\n  \n      Error: pg_config executable not found.\n", 1,
			"  error: subprocess-exited-with-error\n      Error: pg_config executable not found."},
		{"pip warning", "pip install a", "Collecting a\nInstalling collected packages: a\nSuccessfully installed a-1\n", "  WARNING: The script a.exe is installed in 'C:\\x' which is not on PATH.\n", 0,
			"Successfully installed a-1\n  WARNING: The script a.exe is installed in 'C:\\x' which is not on PATH."},
		{"golangci-lint, blank line", "golangci-lint run", "main.go:4:1: File is not properly formatted (gofmt)\n\n^\nmain.go:9:2: unused (unused)\n\tx := 1\n\t^\n2 issues:\n", "", 1,
			"main.go:4:1: File is not properly formatted (gofmt)\nmain.go:9:2: unused (unused)\n2 issues:"},
		{"wget can't connect", "wget http://x.dev", "", "--2026-12-25 10:00:00--  http://x.dev/\nResolving x.dev (x.dev)... 1.2.3.4, 2606:2800::1\nConnecting to x.dev (x.dev)|1.2.3.4|:80... failed: Connection timed out.\nGiving up.\n", 4,
			"Connecting to x.dev (x.dev)|1.2.3.4|:80... failed: Connection timed out.\nGiving up."},
		{"wget finds no host", "wget http://x.dev", "", "Resolving x.dev (x.dev)... failed: Name or service not known.\nwget: unable to resolve host address 'x.dev'\n", 4,
			"Resolving x.dev (x.dev)... failed: Name or service not known.\nwget: unable to resolve host address 'x.dev'"},
		{"uv lock", "uv lock --upgrade", "", "   Updating https://x.dev/a.git\nResolved 5 packages in 1s\nUpdated idna v3.6 -> v3.7\n", 0, "Resolved 5 packages in 1s\nUpdated idna v3.6 -> v3.7"},
		{"pip uninstall", "pip uninstall -y a", "Found existing installation: a 1\nUninstalling a-1:\n  Successfully uninstalled a-1\n", "", 0, "Found existing installation: a 1\nUninstalling a-1:\n  Successfully uninstalled a-1"},
		{"bundle update", "bundle update", "Using rake 13.0\nUsing b 1.0 from https://x.dev/b.git (at main@123)\nUsing rack 3.1.0 (was 3.0.0)\nBundle updated!\n", "", 0, "Using rack 3.1.0 (was 3.0.0)\nBundle updated!"},
		{"terraform state", "terraform state show a.b", "# a.b:\nresource \"a\" \"b\" {\n    id   = \"1\"\n    name = \"x\"\n}\n", "", 0, "# a.b:\nresource \"a\" \"b\" {\n    id   = \"1\"\n    name = \"x\"\n}"},
		{"two tables", "kubectl get deploy,sts", "NAME    READY   AGE\nweb-1   1/1     2d\n\nNAME   READY   AGE\ndb     1/1     2d\n", "", 0, "NAME  READY  AGE\nweb-1  1/1  2d\n\nNAME  READY  AGE\ndb  1/1  2d"},
		{"no containers", "docker ps -q", "", "", 0, "(no output)"},
		{"no tags", "git tag", "", "", 0, "(no output)"},
		{"git grep", "git grep nothing", "", "", 1, "0 matches"},
		{"mocha with a log", "mocha", "\n\n  Cart\n  value: 3\n    ✓ adds\n    ✓ removes\n\n  Shop\n    ✓ opens\n\n\n  3 passing (5ms)\n\n", "", 0, "  Cart\n  value: 3\n  3 passing (5ms)"},
		{"status with a diff", "git status -v", "On branch main\nChanges to be committed:\n\tmodified:   a\n\ndiff --git a/a b/a\n@@ -1 +1 @@\n-x\n+y\n", "", 0, "On branch main\nChanges to be committed:\n\tmodified:   a\n\ndiff --git a/a b/a\n@@ -1 +1 @@\n-x\n+y"},
		{"log with something else", "git log -g -1", "commit 1a2b3c4d5e\nReflog: HEAD@{0} (A <a@b.c>)\nReflog message: commit: x\nAuthor: A <a@b.c>\n\n    Subject\n", "", 0,
			"commit 1a2b3c4\nReflog: HEAD@{0} (A <a@b.c>)\nReflog message: commit: x\nAuthor: A <a@b.c>\nSubject"},
		{"log with a summary", "git log -1", "commit 1a2b3c4d5e\nAuthor: A <a@b.c>\n\n    Subject\n\n a.go (new) | 5 +++++\n", "", 0, "commit 1a2b3c4\nAuthor: A <a@b.c>\nSubject\n a.go (new) | 5 +++++"},
	})
}

func TestEnv(t *testing.T) {
	t.Setenv("TOK_TEST_KEY", "-----BEGIN-----\nabcd1234secret=\nefgh\n-----END-----")
	list := "TOK_TEST_KEY=" + os.Getenv("TOK_TEST_KEY") + "\nEXTRA=1\n"
	for _, line := range []string{"env EXTRA=1", "env -u HOME EXTRA=1"} {
		if got := shown(t, line, list, "", 0); got.Filtered != "2 environment variables (values redacted):\nEXTRA, TOK_TEST_KEY" || !got.Private {
			t.Errorf("%s = %+v", line, got)
		}
	}
	// The output of a program that env runs is shown.
	const out = "building\nA=1\nresult: 5 failed"
	if got := shown(t, "env A=1 -u B make", out, "oops\n", 3); got.Filtered != out+"\noops" || got.Exit != 3 {
		t.Errorf("a program = %+v", got)
	}
}

func TestPatchFiles(t *testing.T) {
	const hunk = "@@ -1 +1 @@\n-x\n+y\n"
	const deleted = "deleted file mode 100644\nindex 1..0\n--- %sa.txt\n+++ /dev/null\n@@ -1 +0,0 @@\n-x\n"
	for _, c := range []struct{ name, line, out, want string }{
		{"binary without git", "git diff", "diff -ru a/x b/x\n--- a/x\t2026\n+++ b/x\t2026\n" + hunk + "Binary files a/i.png and b/i.png differ\nOnly in b: z\n", "x (+1 -1)\n" + hunk + "i.png (binary files differ)\nOnly in b: z"},
		{"line endings", "git diff", "diff --git a/a b/a\n--- a/a\n+++ b/a\n@@ -1,2 +1,2 @@\n-x\r\n-y\r\n+x\n+y\n", "a (+2 -2, only the line endings changed)"},
		{"line endings and more", "git diff", "diff --git a/a b/a\n--- a/a\n+++ b/a\n@@ -1,3 +1,3 @@\n-x\r\n+x\n y\n-1\n+2\n", "a (+2 -2)\n@@ -1,3 +1,3 @@\n-x^M\n+x\n y\n-1\n+2"},
		{"Windows file", "git diff", "diff --git a/a b/a\n--- a/a\n+++ b/a\n@@ -1,2 +1,2 @@\n x\r\n-1\r\n+2\r\n", "a (+1 -1)\n@@ -1,2 +1,2 @@\n x\n-1\n+2"},
		{"binary", "git diff", "diff --git a/i.png b/i.png\nindex 1..2 100644\nBinary files a/i.png and b/i.png differ\n", "i.png (binary)"},
		{"no prefix", "git diff", "diff --git src/a.txt src/a.txt\n" + fmt.Sprintf(deleted, "src/"), "src/a.txt (-1, deleted)\n@@ -1 +0,0 @@\n-x"},
		{"other prefixes", "git diff", "diff --git i/a.txt w/a.txt\n" + fmt.Sprintf(deleted, "i/"), "a.txt (-1, deleted)\n@@ -1 +0,0 @@\n-x"},
		{"copy", "git diff -C", "diff --git a/a.txt b/b.txt\nsimilarity index 100%\ncopy from a.txt\ncopy to b.txt\n", "b.txt (copied from a.txt)"},
		{"space in the folder", "git diff", "diff --git a/Chapter 1/i.md b/Chapter 1/i.md\n--- a/Chapter 1/i.md\t\n+++ b/Chapter 1/i.md\t\n" + hunk, "Chapter 1/i.md (+1 -1)\n" + hunk},
		{"rename with spaces", "git diff", "diff --git a/x b/y.md b/x b/z.md\nsimilarity index 90%\nrename from x b/y.md\nrename to x b/z.md\n--- a/x b/y.md\t\n+++ b/x b/z.md\t\n" + hunk, "x b/z.md (+1 -1, renamed from x b/y.md)\n" + hunk},
		{"mode change", "git diff", "diff --git a/a b/a\nold mode 100644\nnew mode 100755\n", "a (mode change)"},
		{"carriage return", "git diff", "diff --git a/a b/a\n--- a/a\n+++ b/a\n@@ -1 +1 @@\n-x\ry\n+x\rz\ndiff --git a/b b/b\n--- a/b\n+++ b/b\n" + hunk, "2 files changed, +2 -2\na (+1 -1)\n@@ -1 +1 @@\n-x\ry\n+x\rz\nb (+1 -1)\n" + hunk},
		{"context diff", "git diff", "*** a/x\t2026\n--- b/x\t2026\n***************\n*** 1,2 ****\n! x\n--- 1,2 ----\n! y\n", "*** a/x\t2026\n--- b/x\t2026\n***************\n*** 1,2 ****\n! x\n--- 1,2 ----\n! y"},
	} {
		if got := shown(t, c.line, c.out, "", 0).Filtered; got != strings.TrimSuffix(c.want, "\n") {
			t.Errorf("%s:\n%q\nwant\n%q", c.name, got, c.want)
		}
	}

	// A change far into a long line shows.
	x := strings.Repeat("x", 500)
	got := shown(t, "git diff", "diff --git a/a b/a\n--- a/a\n+++ b/a\n@@ -1 +1 @@\n-"+x+"old"+x+"\n+"+x+"new"+x+"\n", "", 0).Filtered
	if !strings.Contains(got, "old") || !strings.Contains(got, "new") || len(got) > 700 || !util.WasTruncated(got) {
		t.Errorf("long line:\n%s", got)
	}
	got = shown(t, "git diff", "diff --git a/a b/a\n--- a/a\n+++ b/a\n@@ -1 +1 @@\n-"+x+"\n\\ No newline at end of file\n+"+x+"new\n", "", 0).Filtered
	if !strings.HasSuffix(got, "xnew") {
		t.Errorf("long line at the end of a file:\n%s", got)
	}

	wide := "diff --git a/a b/a\n--- a/a\n+++ b/a\n@@ -1,5 +1,5 @@\n 1\n 2\n-3\n+4\n 5\n 6\n"
	if got := shown(t, "git diff -U2", wide, "", 0).Filtered; got != "a (+1 -1)\n@@ -1,5 +1,5 @@\n 1\n 2\n-3\n+4\n 5\n 6" {
		t.Errorf("-U2:\n%s", got)
	}
	for line, want := range map[string]int{"-p": 1, "-U7 x": 7, "--unified=0": 0, "-U 4": 4, "-U": 1} {
		if got := contextLines(strings.Fields(line)); got != want {
			t.Errorf("contextLines(%s) = %d, want %d", line, got, want)
		}
	}
}

// Errors are shown however many other lines there are, and a cut is marked.
func TestGrepShowsErrors(t *testing.T) {
	out := "a.go:1:x\n" + strings.Repeat("Binary file b matches\n", 7)
	defer func() { execute = run.Run }()
	execute = func(string, []string) run.Result {
		return run.Result{Stdout: out, Stderr: "grep: c: No such file or directory\n", ExitCode: 2}
	}
	for _, ultra := range []bool{false, true} {
		got := HandleGrep("grep", []string{"-r", "x", "a.go", "b", "c"}, ultra, config.Defaults())
		if !strings.HasSuffix(got.Filtered, "\n[+2 more lines]\ngrep: c: No such file or directory") || got.Exit != 2 {
			t.Errorf("ultra %v: %+v", ultra, got)
		}
	}
}
