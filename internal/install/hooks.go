package install

import (
	"errors"
	"strings"

	"github.com/Kevalgor12/tok-proxy/internal/hook"
	"github.com/Kevalgor12/tok-proxy/internal/util"
)

// setClaudeHooks puts tok's hooks into Claude Code's settings: one that rewrites commands, and
// one that tells tok of a new session or a compacted conversation.
func setClaudeHooks(settings *object) error {
	hooks, err := settings.child("hooks")
	if err != nil {
		return err
	}
	settings.set("hooks", hooks)
	return errors.Join(
		setClaudeHook(hooks, "PreToolUse", "Bash", hook.ClaudeHookCommand(), hook.IsClaudeHook),
		setClaudeHook(hooks, "SessionStart", "", hook.ClaudeSessionStartCommand(), isSessionHook),
		dropClaudeHook(hooks, "PostToolUse", isUsageHook),
	)
}

func dropClaudeHooks(settings *object) error {
	return changeHooks(settings, func(hooks *object) error {
		return errors.Join(
			dropClaudeHook(hooks, "PreToolUse", hook.IsClaudeHook),
			dropClaudeHook(hooks, "SessionStart", isSessionHook),
			dropClaudeHook(hooks, "PostToolUse", isUsageHook),
		)
	})
}

// dropRewriteHook takes out only the hook that rewrites commands.
func dropRewriteHook(settings *object) error {
	return changeHooks(settings, func(hooks *object) error {
		return dropClaudeHook(hooks, "PreToolUse", hook.IsClaudeHook)
	})
}

// changeHooks takes hooks out of Claude Code's settings, and the "hooks" key with the last one.
func changeHooks(settings *object, change func(hooks *object) error) error {
	hooks, err := settings.child("hooks")
	if err != nil || len(hooks.keys) == 0 {
		return err
	}
	err = change(hooks)
	if len(hooks.keys) == 0 {
		settings.remove("hooks")
	}
	return err
}

func isSessionHook(command string) bool { return hook.IsTokHook(command, "session-start") }

// isUsageHook reports whether a command is a hook of the first versions of tok.
func isUsageHook(command string) bool { return strings.Contains(command, "tok-usage.sh") }

// setClaudeHook makes sure that an event of Claude Code runs tok's command once.
func setClaudeHook(hooks *object, event, matcher, command string, ours func(string) bool) error {
	current := newObject("type", "command", "command", command)
	found := false
	err := filterClaudeHooks(hooks, event, keepOne(current, ours, &found))
	if err != nil || found {
		return err
	}
	entry := newObject()
	if matcher != "" {
		entry.set("matcher", matcher)
	}
	entry.set("hooks", []any{current})
	return appendTo(hooks, event, entry)
}

func dropClaudeHook(hooks *object, event string, ours func(command string) bool) error {
	return filterClaudeHooks(hooks, event, func(h *object) bool { return ours(h.text("command")) })
}

// filterClaudeHooks takes the hooks that pick accepts out of an event, and an entry with its
// last hook.
func filterClaudeHooks(hooks *object, event string, pick func(h *object) bool) error {
	var inner error
	err := hooks.drop(event, func(entry *object) bool {
		before := len(entry.keys)
		if err := entry.drop("hooks", pick); err != nil {
			inner = err
		}
		return len(entry.keys) < before
	})
	return errors.Join(err, inner)
}

// setHook makes sure that an event in a flat list of hooks has one entry of tok.
func setHook(hooks *object, event string, entry *object, ours func(command string) bool) error {
	found := false
	err := hooks.drop(event, keepOne(entry, ours, &found))
	if err != nil || found {
		return err
	}
	return appendTo(hooks, event, entry)
}

// keepOne returns a filter that brings the first hook of tok up to date and picks the others.
func keepOne(current *object, ours func(command string) bool, found *bool) func(h *object) bool {
	return func(h *object) bool {
		if !ours(h.text("command")) {
			return false
		}
		if *found {
			return true
		}
		*found = true
		for _, k := range current.keys {
			h.set(k, current.values[k])
		}
		return false
	}
}

// findCommand returns the first command in a settings file that runs a hook of tok.
func findCommand(text string) string {
	var find func(v any) string
	find = func(v any) string {
		switch v := v.(type) {
		case string:
			if hook.IsTokCommand(v) {
				return v
			}
		case []any:
			for _, item := range v {
				if found := find(item); found != "" {
					return found
				}
			}
		case *object:
			for _, k := range v.keys {
				if found := find(v.values[k]); found != "" {
					return found
				}
			}
		}
		return ""
	}
	cfg := newObject()
	if util.DecodeJSON([]byte(text), cfg) != nil {
		return ""
	}
	return find(cfg)
}

func appendTo(o *object, key string, item *object) error {
	all, err := o.list(key)
	if err == nil {
		o.set(key, append(all[:len(all):len(all)], item))
	}
	return err
}

// setCursorGuard adds the hook that blocks a command in Cursor.
func setCursorGuard(cfg *object) error {
	if err := dropOldCursorHook(cfg); err != nil {
		return err
	}
	hooks, err := cfg.child("hooks")
	if err != nil {
		return err
	}
	if cfg.values["version"] == nil {
		cfg.set("version", 1)
	}
	cfg.set("hooks", hooks)
	entry := newObject("command", hook.ResolveTokInvocation()+" hook cursor")
	return setHook(hooks, "beforeShellExecution", entry, isCursorGuard)
}

func dropCursorHooks(cfg *object) error {
	hooks, err := cfg.child("hooks")
	if err != nil {
		return err
	}
	return errors.Join(dropOldCursorHook(cfg),
		hooks.drop("beforeShellExecution", func(h *object) bool { return isCursorGuard(h.text("command")) }))
}

func isCursorGuard(command string) bool { return hook.IsTokHook(command, "cursor") }

// dropOldCursorHook takes out the entry that the first versions of tok wrote.
func dropOldCursorHook(cfg *object) error {
	hooks, err := cfg.child("hooks")
	if err != nil {
		return err
	}
	return errors.Join(cfg.drop("preToolUse", isOldEntry), hooks.drop("preToolUse", isOldEntry))
}

func isOldEntry(h *object) bool { return h.text("id") == "tok-rewrite" }

// setWindsurfGuard adds the hook that blocks a command in Windsurf.
func setWindsurfGuard(cfg *object) error {
	hooks, err := cfg.child("hooks")
	if err != nil {
		return err
	}
	cfg.set("hooks", hooks)
	command := hook.ResolveTokInvocation() + " hook windsurf"
	// PowerShell takes a path in quotes for a text, unless it follows an ampersand.
	return setHook(hooks, "pre_run_command", newObject("command", command, "powershell", "& "+command), isWindsurfGuard)
}

func dropWindsurfGuard(cfg *object) error {
	hooks, err := cfg.child("hooks")
	if err != nil {
		return err
	}
	return hooks.drop("pre_run_command", func(h *object) bool { return isWindsurfGuard(h.text("command")) })
}

func isWindsurfGuard(command string) bool { return hook.IsTokHook(command, "windsurf") }

// setAntigravityHook adds the hook that rewrites commands in Antigravity, whose hooks are
// under a name of their own.
func setAntigravityHook(cfg *object) error {
	command := hook.ResolveTokInvocation() + " hook antigravity"
	run := newObject("type", "command", "command", command, "timeout", 30)
	entry := newObject("matcher", "run_command", "hooks", []any{run})
	cfg.set("tok", newObject("PreToolUse", []any{entry}))
	return nil
}

func dropAntigravityHook(cfg *object) error {
	cfg.remove("tok")
	return nil
}

// dropGeminiHook takes out the hook that the first versions of tok wrote for Gemini CLI.
func dropGeminiHook(settings *object) error {
	return changeHooks(settings, func(hooks *object) error { return hooks.drop("BeforeTool", isOldEntry) })
}
