// Package hook implements the `tok hook claude` PreToolUse hook: Claude Code pipes the
// tool-call JSON to stdin and reads the rewrite decision from stdout. Handling the whole
// protocol inside tok (no shell script, no jq) lets tok ship as a single binary.
package hook

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"

	"github.com/Kevalgor12/tok-proxy/internal/registry"
	"github.com/Kevalgor12/tok-proxy/internal/run"
	"github.com/Kevalgor12/tok-proxy/internal/util"
)

// DebugLog appends a privacy-safe trace line to ~/.tok/hook.log every time the PreToolUse
// hook is invoked - but only when a ~/.tok/hook-debug flag file exists. It records the tool
// name, payload size, and whether a rewrite was produced, never the command text, so we can
// tell whether the AI tool is actually calling the hook.
func DebugLog(payload string, rewrote bool) {
	dir := util.DataDir()
	if !util.FileExists(filepath.Join(dir, "hook-debug")) {
		return
	}
	var obj struct {
		ToolName  string `json:"tool_name"`
		ToolInput struct {
			Command string `json:"command"`
		} `json:"tool_input"`
	}
	_ = json.Unmarshal([]byte(payload), &obj)
	tool := obj.ToolName
	if tool == "" {
		tool = "?"
	}
	// Log only the name of the leading program (git, npm, cd, ...), never the full command or args -
	// consistent with tok's promise to store command types, not command contents.
	prog := registry.LeadingProgram(obj.ToolInput.Command)
	appendDebugLine(dir, fmt.Sprintf("%s tool=%s rewrote=%v prog=%s", util.NowIso(), tool, rewrote, prog))
}

// hookLogMaxBytes caps hook.log: past it, the log moves to hook.log.1 and starts over.
const hookLogMaxBytes = 1 << 20

func appendDebugLine(dir, line string) {
	path := filepath.Join(dir, "hook.log")
	util.RotateIfLarge(path, hookLogMaxBytes)
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	defer f.Close()
	fmt.Fprintln(f, line)
}

// DebugLogAgent is the guard/overwrite-hook counterpart to DebugLog for the non-Claude IDEs
// (cursor, antigravity, windsurf), whose payloads carry the command under different keys. It
// records the agent name, the leading program token, and whether tok acted - never the full
// command. Gated on the same ~/.tok/hook-debug flag, so it is a no-op in normal use.
func DebugLogAgent(agent, payload string, acted bool) {
	dir := util.DataDir()
	if !util.FileExists(filepath.Join(dir, "hook-debug")) {
		return
	}
	var obj struct {
		Command  string `json:"command"` // Cursor
		ToolInfo struct {
			CommandLine string `json:"command_line"`
		} `json:"tool_info"` // Windsurf
		ToolCall struct {
			Args struct {
				CommandLine string `json:"CommandLine"`
			} `json:"args"`
		} `json:"toolCall"` // Antigravity
	}
	_ = json.Unmarshal([]byte(payload), &obj)
	cmd := obj.Command
	if cmd == "" {
		cmd = obj.ToolInfo.CommandLine
	}
	if cmd == "" {
		cmd = obj.ToolCall.Args.CommandLine
	}
	prog := registry.LeadingProgram(cmd)
	appendDebugLine(dir, fmt.Sprintf("%s tool=%s acted=%v prog=%s", util.NowIso(), agent, acted, prog))
}

// BuildClaudeHookOutput returns the JSON to print for a PreToolUse payload, and whether
// there is anything to print (false = pass the command through untouched).
func BuildClaudeHookOutput(payload string) (string, bool) {
	return claudeHookOutput(payload, loadRules)
}

// SelfTestClaudeHookOutput is BuildClaudeHookOutput without the user's permission rules, so
// a self-test checks tok's own rewriting whatever rules the user has.
func SelfTestClaudeHookOutput(payload string) (string, bool) {
	return claudeHookOutput(payload, func(string) (permissionRules, error) { return permissionRules{}, nil })
}

func claudeHookOutput(payload string, load func(root string) (permissionRules, error)) (string, bool) {
	var obj struct {
		ToolName  string         `json:"tool_name"`
		ToolInput map[string]any `json:"tool_input"`
		AgentID   string         `json:"agent_id"` // set only inside a subagent
		Cwd       string         `json:"cwd"`
		Mode      string         `json:"permission_mode"`
	}
	if json.Unmarshal([]byte(payload), &obj) != nil {
		return "", false
	}
	// Claude Code names its shell tool "Bash". Cursor reuses this same PreToolUse contract
	// (it reads ~/.claude/settings.json and honors hookSpecificOutput.updatedInput) but names
	// its shell tool "Shell", so accept both to get transparent rewriting in Cursor too.
	if obj.ToolName != "Bash" && obj.ToolName != "Shell" {
		return "", false
	}
	command, _ := obj.ToolInput["command"].(string)
	if command == "" {
		return "", false
	}
	// A background command is usually a server or watcher, and Claude reads its output while
	// it runs. tok prints only when a command exits, so background commands stay as they are.
	if bg, _ := obj.ToolInput["run_in_background"].(bool); bg {
		return "", false
	}

	// A subagent starts with a fresh context and has not seen what earlier commands printed,
	// so its commands skip the output cache.
	rewritten, ok := rewrite(command, registry.Options{Markers: true, NoCache: obj.AgentID != ""})
	if !ok {
		return "", false
	}
	root, cwd := projectFolders(obj.Cwd)
	rules, err := load(root)
	if err != nil {
		return "", false // a rule tok can't read may cover this command
	}
	cursor := obj.ToolName == "Shell"
	if cursor {
		// Claude Code's allow rules don't speak for Cursor, which has its own.
		rules.allow, rules.projectAllow = nil, nil
		if dir, _ := obj.ToolInput["working_directory"].(string); dir != "" {
			cwd = nativePath(dir)
		}
	}
	approve, leave := decide(command, obj.Mode, cwd, root, rules)
	if leave {
		return "", false
	}
	if cursor && !plainLine.MatchString(command) {
		approve = false // Cursor's shell may be PowerShell, which reads it differently
	}
	if off, _ := obj.ToolInput["dangerouslyDisableSandbox"].(bool); off {
		approve = false // Claude Code asks before it runs anything outside its sandbox
	}

	// Carry the original tool_input over, overriding just the command.
	toolInput := map[string]any{}
	for k, v := range obj.ToolInput {
		toolInput[k] = v
	}
	toolInput["command"] = rewritten

	hookSpecificOutput := map[string]any{
		"hookEventName": "PreToolUse",
		"updatedInput":  toolInput,
	}
	switch {
	case approve:
		hookSpecificOutput["permissionDecision"] = "allow"
		hookSpecificOutput["permissionDecisionReason"] = "tok rewrite of a command that needs no approval"
	case cursor:
		// Cursor can block an answer without a decision, and "ask" doesn't approve anything.
		hookSpecificOutput["permissionDecision"] = "ask"
	}

	out, ok := marshalNoEscape(map[string]any{"hookSpecificOutput": hookSpecificOutput})
	if !ok {
		return "", false
	}
	return out, true
}

// rewrite is registry.Rewrite for a command that an agent is about to run.
func rewrite(command string, opts registry.Options) (string, bool) {
	opts.Unfit = func(program string, args []string) bool { return run.Unfit(nativePath(program), args) }
	return registry.Rewrite(command, opts)
}

// marshalNoEscape produces JSON with no HTML escaping and no trailing newline.
func marshalNoEscape(v any) (string, bool) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return "", false
	}
	return strings.TrimRight(buf.String(), "\n"), true
}

// ResolveTokInvocation is how the hook should call tok - always an absolute path, never
// bare `tok`. Claude Code runs the hook in a fresh shell (Git Bash on Windows) whose PATH
// may not include tok's directory, especially under Store/MSIX-packaged hosts. os.Executable
// is the running binary's absolute path, so the hook works regardless of PATH.
func ResolveTokInvocation() string {
	if exe, err := os.Executable(); err == nil && exe != "" {
		if abs, err := filepath.Abs(exe); err == nil {
			exe = abs
		}
		return shellPath(exe)
	}
	if p := whichTokPath(); p != "" {
		return shellPath(p)
	}
	return "tok"
}

// ClaudeHookCommand is the command string registered in settings.json.
func ClaudeHookCommand() string { return ResolveTokInvocation() + " hook claude" }

// ClaudeSessionStartCommand is the SessionStart hook: it tags each session's commands and
// notes compactions, so cache markers never point at output the model no longer has.
func ClaudeSessionStartCommand() string { return ResolveTokInvocation() + " hook session-start" }

// tokHookRe matches a command that runs a hook of tok, under tok's own name or that of a
// release file.
var tokHookRe = regexp.MustCompile(`(?i)(?:^|[\s"'/\\])tok(?:-(?:windows|macos|linux)-\w+)?(?:\.\w+)?["']?\s+hook\s+([a-z-]+)`)

// IsTokHook reports whether a hook command is tok's hook of that name, such as "claude". The
// name alone doesn't tell, since other tools have hooks called the same.
func IsTokHook(command, name string) bool {
	m := tokHookRe.FindStringSubmatch(command)
	return (m != nil && m[1] == name) || command == ResolveTokInvocation()+" hook "+name
}

// IsTokCommand reports whether a command runs any hook of tok.
func IsTokCommand(command string) bool {
	return tokHookRe.MatchString(command) || oldRewriteRe.MatchString(command) ||
		strings.HasPrefix(command, ResolveTokInvocation()+" hook ")
}

// Program returns the program that a hook command starts.
func Program(command string) string {
	end := " "
	if rest, quoted := strings.CutPrefix(command, `"`); quoted {
		command, end = rest, `"`
	}
	program, _, _ := strings.Cut(command, end)
	return program
}

// oldRewriteRe matches the hook commands of the first versions of tok.
var oldRewriteRe = regexp.MustCompile(`(?i)tok-rewrite\.sh|(?:^|[\s"'/\\(])tok(?:\.\w+)?["']?\s+rewrite\b`)

// IsClaudeHook reports whether a hook command is tok's PreToolUse hook, in any form that a
// version of tok has registered.
func IsClaudeHook(command string) bool {
	return IsTokHook(command, "claude") || oldRewriteRe.MatchString(command)
}

// Registered holds the commands of tok's hooks in Claude Code's settings. One that isn't
// there is empty.
type Registered struct {
	PreToolUse, SessionStart string
}

// ReadRegistered looks for tok's hooks in the settings of the Claude Code folder dir. The
// error says why they can't be read.
func ReadRegistered(dir string) (found Registered, err error) {
	file := filepath.Join(dir, "settings.json")
	data, err := os.ReadFile(file)
	if errors.Is(err, fs.ErrNotExist) {
		return found, nil
	}
	type entries []struct {
		Hooks []struct{ Command string }
	}
	var cfg struct {
		Hooks struct{ PreToolUse, SessionStart entries }
	}
	if err == nil {
		err = util.DecodeJSON(data, &cfg)
	}
	if err != nil {
		return found, fmt.Errorf("%s: %w", file, err)
	}
	first := func(all entries, ours func(string) bool) string {
		for _, e := range all {
			for _, h := range e.Hooks {
				if ours(h.Command) {
					return h.Command
				}
			}
		}
		return ""
	}
	found.PreToolUse = first(cfg.Hooks.PreToolUse, IsClaudeHook)
	found.SessionStart = first(cfg.Hooks.SessionStart, func(c string) bool { return IsTokHook(c, "session-start") })
	return found, nil
}

func shellPath(p string) string {
	s := strings.ReplaceAll(p, `\`, "/")
	if strings.ContainsAny(s, " \t") {
		return `"` + s + `"`
	}
	return s
}

func whichTokPath() string {
	prog := "which"
	if runtime.GOOS == "windows" {
		prog = "where"
	}
	out, err := exec.Command(prog, "tok").Output()
	if err != nil {
		return ""
	}
	for _, line := range strings.Split(string(out), "\n") {
		if line = strings.TrimSpace(line); line != "" {
			return line
		}
	}
	return ""
}

// ProbeClaudeHook runs the hook's decision logic on a fake `git status` payload and
// confirms it rewrites to a tok command. In-process, so the self-check is reliable
// (a packaged binary re-spawning itself with piped stdin is not).
func ProbeClaudeHook() (pass bool, rewrite, reason string) {
	out, ok := SelfTestClaudeHookOutput(`{"tool_name":"Bash","tool_input":{"command":"git status"}}`)
	if !ok {
		return false, "", "hook did not rewrite a Bash git command"
	}
	var parsed struct {
		HookSpecificOutput struct {
			UpdatedInput struct {
				Command string `json:"command"`
			} `json:"updatedInput"`
		} `json:"hookSpecificOutput"`
	}
	if json.Unmarshal([]byte(out), &parsed) != nil {
		return false, "", "unexpected hook output"
	}
	if rw := parsed.HookSpecificOutput.UpdatedInput.Command; strings.HasPrefix(rw, "tok ") {
		return true, rw, ""
	}
	return false, "", "unexpected hook output"
}
