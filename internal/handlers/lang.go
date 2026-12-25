package handlers

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/Kevalgor12/tok-proxy/internal/util"
)

// The Go and Rust toolchains.

var (
	goNoise   = regexp.MustCompile(`^go: (?:downloading|finding|extracting) .*$`)
	goPassed  = regexp.MustCompile(`^ok  \t\S+\t(?:\(cached\)|[\d.]+s)$`)
	goNoTests = regexp.MustCompile(`^ok  \t\S+\t(?:\(cached\)|[\d.]+s) \[no tests to run\]$`)
	goQuiet   = regexp.MustCompile(`^(?:=== (?:RUN|PAUSE|CONT|NAME) .*|\s*--- PASS: .*|PASS|\?   \t\S+\t\[no test files\]|\t\S+\t\tcoverage: 0\.0% of statements)$`)

	cargoFetch = regexp.MustCompile(`^\s+(?:Compiling|Checking|Downloading|Downloaded|Blocking|Fresh|Dirty|Building|Documenting|Updating (?:crates\.io|git repository)) .*$`)
	cargoNoise = regexp.MustCompile(`^(?:\s+(?:Compiling|Checking|Downloading|Downloaded|Blocking|Fresh|Dirty|Building|Locking|Updating|Adding|Finished|Running|Doc-tests) .*` +
		`|running \d+ tests?|test .* \.\.\. ok|test result: ok\. 0 passed; 0 failed; 0 ignored; 0 measured; 0 filtered out.*)$`)
)

func HandleGo(args []string, ultra bool) Result {
	r := execute("go", args)
	words, cmdType := subcommand("go", args)
	switch words[0] {
	case "test":
		return focused(goTest(combined(r)), cmdType, r, ultra)
	case "build", "vet", "install", "get", "mod", "generate", "fmt", "work", "fix", "clean":
		return messages(cmdType, r, ultra, goNoise)
	}
	return content(cmdType, r, ultra)
}

// goTest leaves out the tests and packages that passed, and says how many packages did.
func goTest(raw string) string {
	var out []string
	passed, none := 0, 0
	for _, line := range nonEmptyLines(util.StripAnsi(raw)) {
		switch {
		case goPassed.MatchString(line):
			passed++
		case goNoTests.MatchString(line):
			none++
		case !goQuiet.MatchString(line) && !goNoise.MatchString(line):
			out = append(out, line)
		}
	}
	if passed > 0 {
		out = append(out, fmt.Sprintf("%d %s passed", passed, plural(passed, "package", "packages")))
	}
	if none > 0 {
		out = append(out, fmt.Sprintf("%d %s with no tests to run", none, plural(none, "package", "packages")))
	}
	return strings.Join(out, "\n")
}

func HandleCargo(args []string, ultra bool) Result {
	r := execute("cargo", args)
	words, cmdType := subcommand("cargo", args)
	switch words[0] {
	case "test", "t", "build", "b", "check", "c", "clippy", "bench", "nextest", "doc", "fix":
		return messages(cmdType, r, ultra, cargoNoise)
	}
	return messages(cmdType, r, ultra, cargoFetch)
}
