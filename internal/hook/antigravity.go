package hook

import (
	"encoding/json"

	"github.com/Kevalgor12/tok-proxy/internal/registry"
)

// BuildAntigravityHookOutput is tok's PreToolUse hook for Antigravity. Unlike Cursor and Windsurf
// (whose hooks can only allow/deny), Antigravity's PreToolUse contract supports "overwrite" - a
// shallow, top-level merge into the tool call's args whose result is what actually executes and
// is recorded. That lets tok rewrite the command TRANSPARENTLY here, exactly like Claude Code,
// with no deny-and-retry bounce: a recognized command has its CommandLine overwritten to the
// tok form. tok approves it only when it does nothing but read inside the workspace, and reads
// the same in any shell, since Antigravity's may be PowerShell; otherwise,
// and for anything tok doesn't rewrite, there is no decision, which leaves Antigravity's normal
// auto-run decision (AUTO_RUN_DECISION_*) in charge.
//
// Verified against this build's bundled spec (~/.gemini/antigravity-ide/builtin/skills/
// agy-customizations/docs/hooks.md) and the language_server binary: keys are camelCase (protojson).
//
// Input (stdin):  {"toolCall":{"name":"run_command","args":{"CommandLine":"...","Cwd":"..."}},
// "workspacePaths":["..."], ...}
// Output (stdout): {"overwrite":{"CommandLine":"tok ..."}}, with "decision":"allow" for a
// read-only command, or {}
func BuildAntigravityHookOutput(payload string) string {
	const noop = "{}"

	var obj struct {
		ToolCall struct {
			Args struct {
				CommandLine string `json:"CommandLine"`
				Cwd         string `json:"Cwd"`
			} `json:"args"`
		} `json:"toolCall"`
		WorkspacePaths []string `json:"workspacePaths"`
	}
	if json.Unmarshal([]byte(payload), &obj) != nil {
		return noop
	}
	cmd := obj.ToolCall.Args.CommandLine
	outcome := registry.RewriteCommand(cmd)
	if (outcome.Kind != "allow" && outcome.Kind != "ask") || outcome.Rewritten == "" || outcome.Rewritten == cmd {
		return noop
	}
	answer := map[string]any{"overwrite": map[string]any{"CommandLine": outcome.Rewritten}}
	for _, root := range obj.WorkspacePaths {
		cwd := obj.ToolCall.Args.Cwd
		if cwd == "" {
			cwd = root
		}
		if outcome.Kind == "allow" && plainLine.MatchString(cmd) && runsUnasked(cmd, cwd, root, nil) {
			answer["decision"] = "allow"
			break
		}
	}
	out, ok := marshalNoEscape(answer)
	if !ok {
		return noop
	}
	return out
}
