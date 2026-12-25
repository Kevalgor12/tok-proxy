package doctor

import (
	"encoding/json"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/Kevalgor12/tok-proxy/internal/hook"
	"github.com/Kevalgor12/tok-proxy/internal/util"
)

type hookCase struct {
	label                 string
	payload               string
	expectRewriteContains string
	expectPassThrough     bool
}

var hookCases = []hookCase{
	{"rewrites bare git status", `{"tool_name":"Bash","tool_input":{"command":"git status"}}`, "tok git status", false},
	{"rewrites npm install", `{"tool_name":"Bash","tool_input":{"command":"npm install react"}}`, "tok npm install", false},
	{"rewrites npx tsc", `{"tool_name":"Bash","tool_input":{"command":"npx tsc --noEmit"}}`, "tok npx tsc", false},
	{"keeps a tail pipe after the command", `{"tool_name":"Bash","tool_input":{"command":"go test ./... 2>&1 | tail -5"}}`, "tok go test ./... 2>&1 | tail -5", false},
	{"stops grep where head would", `{"tool_name":"Bash","tool_input":{"command":"grep -rn TODO . | head -20"}}`, "tok --head 20 grep -rn TODO . | head -20", false},
	{"leaves a listing with a tail pipe alone", `{"tool_name":"Bash","tool_input":{"command":"ls -la | tail -3"}}`, "", true},
	{"leaves heredoc text alone", `{"tool_name":"Bash","tool_input":{"command":"cat > x.sh <<'EOF'\ncd a && go vet ./...\nEOF"}}`, "", true},
	{"leaves cd alone", `{"tool_name":"Bash","tool_input":{"command":"cd /tmp"}}`, "", true},
	{"leaves other pipes alone (safety)", `{"tool_name":"Bash","tool_input":{"command":"git status | grep modified"}}`, "", true},
	{"leaves background commands alone", `{"tool_name":"Bash","tool_input":{"command":"npm test","run_in_background":true}}`, "", true},
	{"no-op when already prefixed with tok", `{"tool_name":"Bash","tool_input":{"command":"tok git status"}}`, "", true},
	{"passes non-Bash tools through", `{"tool_name":"Read","tool_input":{"command":""}}`, "", true},
}

// RunHookTest sends a fixed set of commands through the logic of the Claude Code hook and
// reports the answers. The exit code is 1 when one of them is wrong.
func RunHookTest() (string, int) {
	registered, err := hook.ReadRegistered(util.ClaudeDir())
	command := registered.PreToolUse
	if command == "" {
		command = hook.ClaudeHookCommand()
	}
	lines := []string{"Testing hook: " + command, ""}
	passed, failed := 0, 0

	for _, c := range hookCases {
		stdout, _ := hook.SelfTestClaudeHookOutput(c.payload)
		ok, reason := checkOutcome(c, stdout)
		if ok {
			passed++
			lines = append(lines, "  PASS  "+c.label)
		} else {
			failed++
			lines = append(lines, "  FAIL  "+c.label, "        "+reason, "        stdout: "+truncate(stdout, 200))
		}
	}

	lines = append(lines, "", strconv.Itoa(passed)+" passed, "+strconv.Itoa(failed)+" failed")
	if failed > 0 {
		lines = append(lines, "", "tok's hook logic doesn't work as it should. Install the latest version of tok.")
	}
	settings := tildify(filepath.Join(util.ClaudeDir(), "settings.json"))
	switch {
	case err != nil:
		lines = append(lines, "", "Can't tell whether Claude Code runs the hook: "+err.Error())
	case registered.PreToolUse == "":
		lines = append(lines, "", "Claude Code doesn't run the hook, since "+settings+" doesn't list it. Run: tok init --claude")
	default:
		lines = append(lines, "", "Claude Code runs the hook, as listed in "+settings+".")
	}

	exitCode := 0
	if failed > 0 {
		exitCode = 1
	}
	return strings.Join(lines, "\n"), exitCode
}

func checkOutcome(c hookCase, stdout string) (bool, string) {
	if c.expectPassThrough {
		s := strings.TrimSpace(stdout)
		if s == "" || s == "{}" {
			return true, ""
		}
		return false, "expected empty stdout (pass-through), got payload"
	}
	if c.expectRewriteContains != "" {
		var parsed struct {
			HookSpecificOutput struct {
				UpdatedInput struct {
					Command *string `json:"command"`
				} `json:"updatedInput"`
			} `json:"hookSpecificOutput"`
			UpdatedInput struct {
				Command *string `json:"command"`
			} `json:"updated_input"`
		}
		if json.Unmarshal([]byte(stdout), &parsed) != nil {
			return false, "stdout is not valid JSON"
		}
		updated := parsed.HookSpecificOutput.UpdatedInput.Command
		if updated == nil {
			updated = parsed.UpdatedInput.Command
		}
		if updated == nil {
			return false, "no updatedInput.command in hook output (wrong protocol shape)"
		}
		want := util.SelfName() + strings.TrimPrefix(c.expectRewriteContains, "tok")
		if !strings.Contains(*updated, want) {
			return false, `expected to contain "` + want + `", got "` + *updated + `"`
		}
		return true, ""
	}
	return false, "malformed test case"
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}
