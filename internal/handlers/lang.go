package handlers

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/Kevalgor12/tok-proxy/internal/run"
	"github.com/Kevalgor12/tok-proxy/internal/util"
)

// Go and Rust toolchains multiplex several actions behind one binary
// (go test|build|vet, cargo test|build|check|clippy). We dispatch on the
// sub-command: tests get a pass/fail summary, builds/lints get diagnostics.

func HandleGo(args []string, ultra bool) Result {
	sub := ""
	if len(args) > 0 {
		sub = args[0]
	}
	r := run.Run("go", args)
	raw := combined(r)
	var filtered string
	switch sub {
	case "test":
		filtered = summarizeGoTest(raw, ultra, r.ExecMs)
	case "build", "vet", "install":
		filtered = summarizeDiagnostics(raw, "go "+sub, ultra, r.ExitCode)
	default:
		filtered = strings.TrimSpace(util.StripAnsi(raw))
	}
	return finalizeRaw(filtered, r, raw, "go "+firstNonEmpty(sub, "cmd"))
}

func HandleCargo(args []string, ultra bool) Result {
	sub := ""
	if len(args) > 0 {
		sub = args[0]
	}
	r := run.Run("cargo", args)
	raw := combined(r)
	var filtered string
	switch sub {
	case "test":
		filtered = summarizeCargoTest(raw, ultra, r.ExecMs)
	case "build", "check", "clippy":
		filtered = summarizeDiagnostics(raw, "cargo "+sub, ultra, r.ExitCode)
	default:
		filtered = strings.TrimSpace(util.StripAnsi(raw))
	}
	return finalizeRaw(filtered, r, raw, "cargo "+firstNonEmpty(sub, "cmd"))
}

var (
	goFailNameRe  = regexp.MustCompile(`(?m)^\s*--- FAIL:\s+(\S+)`)
	goOkPkgRe     = regexp.MustCompile(`(?m)^ok\s+\S+`)
	goFailPkgRe   = regexp.MustCompile(`(?m)^FAIL\s+\S+`)
	cargoResultRe = regexp.MustCompile(`test result:\s+\w+\.\s+(\d+)\s+passed;\s+(\d+)\s+failed`)
	cargoFailsRe  = regexp.MustCompile(`\nfailures:\n([\s\S]*?)(?:\ntest result:|\n\n|$)`)
)

func summarizeGoTest(raw string, ultra bool, execMs int) string {
	clean := util.StripAnsi(raw)
	failNames := goFailNameRe.FindAllStringSubmatch(clean, -1)
	okPkgs := len(goOkPkgRe.FindAllString(clean, -1))
	failPkgs := len(goFailPkgRe.FindAllString(clean, -1))

	if len(failNames) == 0 && failPkgs == 0 {
		if ultra {
			return fmt.Sprintf("✓%dpkg", okPkgs)
		}
		return fmt.Sprintf("✓ tests passed (%d %s, %dms)", okPkgs, plural(okPkgs, "package", "packages"), execMs)
	}
	if ultra {
		return fmt.Sprintf("✗%d", len(failNames))
	}
	if len(failNames) == 0 {
		// A package failed without a failing test: a build error or a panic. Show it.
		return util.FocusLines(strings.TrimSpace(clean), failureLines)
	}
	out := []string{
		fmt.Sprintf("%d failed %s in %d %s:",
			len(failNames), plural(len(failNames), "test", "tests"), failPkgs, plural(failPkgs, "package", "packages")),
	}
	for _, f := range limit(goTestFailures(clean), 20) {
		out = append(out, "", "  ✗ "+f.name)
		for _, m := range f.messages {
			out = append(out, "    "+util.ClipLine(m, 200))
		}
	}
	if okPkgs > 0 {
		out = append(out, "", fmt.Sprintf("%d %s passed", okPkgs, plural(okPkgs, "package", "packages")))
	}
	return strings.Join(out, "\n")
}

type goFailure struct {
	name     string
	messages []string
}

// goTestFailures pairs each "--- FAIL: TestX" with the indented lines under it, which hold
// the test's own messages ("x_test.go:12: got 1, want 2"), up to six per test.
func goTestFailures(clean string) []goFailure {
	var out []goFailure
	var cur *goFailure
	for _, line := range strings.Split(clean, "\n") {
		line = strings.TrimRight(line, "\r")
		if m := goFailNameRe.FindStringSubmatch(line); m != nil {
			out = append(out, goFailure{name: m[1]})
			cur = &out[len(out)-1]
			continue
		}
		if cur == nil {
			continue
		}
		if strings.HasPrefix(line, "    ") && strings.TrimSpace(line) != "" && !strings.HasPrefix(strings.TrimSpace(line), "--- ") {
			if len(cur.messages) < 6 {
				cur.messages = append(cur.messages, strings.TrimSpace(line))
			}
			continue
		}
		cur = nil
	}
	return out
}

func summarizeCargoTest(raw string, ultra bool, execMs int) string {
	clean := util.StripAnsi(raw)
	passed, failed := 0, 0
	for _, m := range cargoResultRe.FindAllStringSubmatch(clean, -1) {
		passed += atoi(m[1])
		failed += atoi(m[2])
	}
	if failed == 0 {
		if ultra {
			return fmt.Sprintf("✓%d", passed)
		}
		return fmt.Sprintf("✓ All %d tests passed (%dms)", passed, execMs)
	}
	var names []string
	if b := cargoFailsRe.FindStringSubmatch(clean); b != nil {
		for _, l := range strings.Split(b[1], "\n") {
			t := strings.TrimSpace(l)
			if t != "" && !strings.HasPrefix(t, "----") {
				names = append(names, t)
			}
		}
	}
	if ultra {
		return fmt.Sprintf("✗%d/%d", failed, passed+failed)
	}
	out := []string{fmt.Sprintf("%d failed %s:", failed, plural(failed, "test", "tests")), ""}
	for _, n := range limit(names, 20) {
		out = append(out, "  ✗ "+n)
	}
	out = append(out, "", fmt.Sprintf("Summary: %d passed, %d failed", passed, failed))
	return strings.TrimSpace(strings.Join(out, "\n"))
}
