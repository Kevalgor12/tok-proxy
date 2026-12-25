package hook

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestBashRuleAllows(t *testing.T) {
	cases := []struct {
		rule, cmd string
		want      bool
	}{
		{"", "anything at all", true},
		{"npm test", "npm test", true},
		{"npm test", "npm test -- -u", false},
		{"npm run:*", "npm run build", true},
		{"npm run:*", "npm run", true},
		{"npm run:*", "npm runaway", false},
		{"go test *", "go test ./...", true},
		{"go test *", "go testify", false},
		{"git * main", "git push origin main", true},
		{"git * main", "git push origin main2", false},
		{"git *:*", "git push", false},
		{":*", "ls", false},
	}
	for _, c := range cases {
		if got := bashRule(c.rule).allows(c.cmd); got != c.want {
			t.Errorf("rule %q on %q = %v, want %v", c.rule, c.cmd, got, c.want)
		}
	}
}

// claudeSettings gives a test its own user settings, project, and trust state.
type claudeSettings struct {
	t             *testing.T
	user, project string
}

func newClaudeSettings(t *testing.T) claudeSettings {
	c := claudeSettings{t: t, user: t.TempDir(), project: t.TempDir()}
	t.Setenv("CLAUDE_CONFIG_DIR", c.user)
	t.Setenv("CLAUDE_PROJECT_DIR", c.project)
	return c
}

func (c claudeSettings) write(path string, v any) {
	c.t.Helper()
	b, ok := v.(string)
	if !ok {
		j, _ := json.Marshal(v)
		b = string(j)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		c.t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(b), 0o644); err != nil {
		c.t.Fatal(err)
	}
}

func permissions(kind string, rules ...string) map[string]any {
	return map[string]any{"permissions": map[string]any{kind: rules}}
}

// trust records folders in Claude Code's state file, with whether the user trusts them.
func (c claudeSettings) trust(folders map[string]bool) {
	c.t.Helper()
	projects := map[string]any{}
	for dir, trusted := range folders {
		projects[dir] = map[string]any{"hasTrustDialogAccepted": trusted}
	}
	c.write(filepath.Join(c.user, ".claude.json"), map[string]any{"projects": projects})
}

// run returns what the hook does with a command: "leave", "allow", "ask", or "rewrite" for a
// rewrite without a decision.
func (c claudeSettings) run(tool, mode, cmd string) string {
	c.t.Helper()
	return c.runInput(tool, mode, c.project, map[string]any{"command": cmd})
}

func (c claudeSettings) runInput(tool, mode, cwd string, input map[string]any) string {
	c.t.Helper()
	in, _ := json.Marshal(map[string]any{"tool_name": tool, "tool_input": input, "cwd": cwd, "permission_mode": mode})
	out, ok := BuildClaudeHookOutput(string(in))
	if !ok {
		return "leave"
	}
	var parsed struct {
		HookSpecificOutput struct {
			PermissionDecision string
			UpdatedInput       struct{ Command string }
		}
	}
	if err := json.Unmarshal([]byte(out), &parsed); err != nil {
		c.t.Fatal(err)
	}
	if !strings.Contains(parsed.HookSpecificOutput.UpdatedInput.Command, "tok ") {
		c.t.Errorf("%s: not rewritten: %s", input["command"], out)
	}
	if d := parsed.HookSpecificOutput.PermissionDecision; d != "" {
		return d
	}
	return "rewrite"
}

func (c claudeSettings) expect(mode string, want map[string]string) {
	c.t.Helper()
	for cmd, w := range want {
		if mode == "dontAsk" && w == "rewrite" {
			w = "leave" // a rule tok can't see may cover the command as written
		}
		if got := c.run("Bash", mode, cmd); got != w {
			c.t.Errorf("%s mode, %s: %s, want %s", mode, cmd, got, w)
		}
	}
}

func TestHookDecisionWithoutRules(t *testing.T) {
	c := newClaudeSettings(t)
	want := map[string]string{
		"git status":                 "allow",
		"ls -la src":                 "allow",
		"npm test":                   "rewrite",
		"git push --force":           "rewrite",
		"rm -rf build && git status": "rewrite",
		"git status\nrm -rf x":       "leave",
		"git status; rm x\nrm y":     "rewrite",
		"cd src && git status":       "rewrite",
		"grep key ../other/.env":     "rewrite",
	}
	for _, mode := range []string{"default", "auto", "plan", "bypassPermissions", "dontAsk", "acceptEdits", ""} {
		c.expect(mode, want)
	}
	// Claude Code asks before it runs anything outside its sandbox.
	if got := c.runInput("Bash", "default", c.project, map[string]any{"command": "git status", "dangerouslyDisableSandbox": true}); got != "rewrite" {
		t.Errorf("git status outside the sandbox = %s, want rewrite", got)
	}
	if got := c.runInput("Bash", "default", "", map[string]any{"command": "git status"}); got != "rewrite" {
		t.Errorf("git status in an unknown folder = %s, want rewrite", got)
	}
}

// Cursor needs a decision in every answer, and has its own rules for what to allow.
func TestHookDecisionCursor(t *testing.T) {
	c := newClaudeSettings(t)
	c.write(filepath.Join(c.user, "settings.json"), permissions("allow", "Bash(npm test:*)"))
	for cmd, want := range map[string]string{
		"git status": "allow", "npm test": "ask", "git push": "ask", `grep "a\" ; x ; \"b" .`: "ask",
	} {
		if got := c.run("Shell", "", cmd); got != want {
			t.Errorf("%s = %s, want %s", cmd, got, want)
		}
	}
	input := map[string]any{"command": "grep -r key .", "working_directory": t.TempDir()}
	if got := c.runInput("Shell", "", c.project, input); got != "ask" {
		t.Errorf("a command outside the project = %s, want ask", got)
	}
}

func TestHookDecisionDenyAndAskRules(t *testing.T) {
	c := newClaudeSettings(t)
	c.write(filepath.Join(c.user, "settings.json"), permissions("deny", "Bash(git push:*)", "Read(./.env)", "Read(./secrets/**)", "WebFetch"))
	c.write(filepath.Join(c.project, ".claude", "settings.json"), permissions("ask", "Bash(npm publish *)", "Bash(docker rm)"))
	for _, mode := range []string{"default", "auto", "bypassPermissions"} {
		c.expect(mode, map[string]string{
			"git push":                                "leave",
			"git  push origin main":                   "leave",
			"git status && git push":                  "leave",
			"CI=1 git push":                           "leave",
			"timeout 60 git push":                     "leave",
			"/usr/bin/git push":                       "leave",
			`git "push" origin`:                       "leave",
			"echo $(git push); git status":            "leave",
			"npm publish":                             "leave",
			"npm publish --tag next":                  "leave",
			"docker rm web":                           "leave",
			"grep KEY .env":                           "leave",
			"grep KEY ./.ENV":                         "leave",
			`grep KEY "config\.env"`:                  "leave",
			"grep KEY .en?":                           "leave",
			"grep KEY .e*":                            "leave",
			"git show HEAD:.env":                      "leave",
			"grep -r x secrets/prod":                  "leave",
			"cd secrets && grep x key":                "leave",
			"cat .env; npm test":                      "leave",
			"git status":                              "allow",
			"grep KEY .env.example":                   "allow",
			"npm pack":                                "rewrite",
			"git log --oneline && git stash":          "rewrite",
			"grep -rn environment src --include=*.go": "allow",
		})
	}
}

// A rule and a command may both hold wildcards, spaces, and characters special to a shell.
func TestHookDecisionReadRuleForms(t *testing.T) {
	cases := []struct {
		rule, cmd string
		leave     bool
	}{
		{"./My Keys/**", `grep KEY "my keys/prod.txt"`, true},
		{"./My Keys/**", `grep KEY m*s/prod.txt`, true},
		{"./app/(members)/**", "grep x 'app/(members)/a.txt'", true},
		{`./app/\(members\)/**`, "grep x 'app/(members)/a.txt'", true},
		{`./app/\(members\)/**`, "grep x b.txt", false},
		{`./se\crets/**`, "grep x secrets/a.txt", true},
		{"./R&D/**", "grep x 'R&D/a.txt'", true},
		{"./a,b/**", "grep x a,b/a.txt", true},
		{"./key?.pem", "grep KEY key1.pem", true},
		{"./id_[re]sa", "grep KEY id_rsa", true},
		{"./**/*.pem", "grep x server.*", true},
		{"./**/*.pem", "grep x config/s*", true},
		{"./**/*.pem", "grep x src/*.go", false},
		{"./secrets/*.*", "grep x secrets/a.txt", true},
		{"./secrets/**", "git show HEAD~1", false},
		{"./secretstuff/**", "grep KEY SECRET~1/a.txt", runtime.GOOS == "windows"},
		{"./.env", "grep KEY ENV~1", runtime.GOOS == "windows"},
	}
	for _, tc := range cases {
		c := newClaudeSettings(t)
		c.write(filepath.Join(c.user, "settings.json"), permissions("deny", "Read("+tc.rule+")"))
		if got := c.run("Bash", "default", tc.cmd); (got == "leave") != tc.leave {
			t.Errorf("Read(%s), %s: %s", tc.rule, tc.cmd, got)
		}
	}
}

// A Read rule holds for a guarded file under another name too.
func TestHookDecisionReadRules(t *testing.T) {
	c := newClaudeSettings(t)
	c.write(filepath.Join(c.user, "settings.json"), permissions("deny", "Read(./secrets/**)"))
	secrets := filepath.Join(c.project, "secrets")
	if err := os.MkdirAll(secrets, 0o755); err != nil {
		t.Fatal(err)
	}
	if got := c.runInput("Bash", "default", secrets, map[string]any{"command": "grep key prod.txt"}); got != "leave" {
		t.Errorf("a command run in a guarded folder = %s, want leave", got)
	}
	link(t, secrets, filepath.Join(c.project, "docs"))
	if got := c.runInput("Bash", "default", filepath.Join(c.project, "docs"), map[string]any{"command": "grep key prod.txt"}); got != "leave" {
		t.Errorf("a command run in a link to a guarded folder = %s, want leave", got)
	}
	c.expect("bypassPermissions", map[string]string{
		"grep key docs/prod.txt": "leave",
		"grep key readme.txt":    "allow",
		"npm test":               "rewrite",
	})
}

func TestHookDecisionBlanketRules(t *testing.T) {
	c := newClaudeSettings(t)
	c.write(filepath.Join(c.user, "settings.json"), permissions("ask", "Bash"))
	c.expect("default", map[string]string{"git status": "leave", "npm test": "leave"})

	c = newClaudeSettings(t)
	c.write(filepath.Join(c.user, "settings.json"), permissions("deny", "Read"))
	c.expect("default", map[string]string{"grep x a.txt": "leave"})

	c = newClaudeSettings(t)
	c.write(filepath.Join(c.user, "settings.json"), permissions("allow", "Bash"))
	c.expect("default", map[string]string{
		"npm test":                 "allow",
		"rm x && npm test":         "rewrite",
		"grep x /tmp/passwd":       "rewrite",
		"A=1 grep x /tmp/passwd":   "rewrite",
		"time grep x /etc/passwd":  "leave",
		"timeout 5 grep x ../file": "rewrite",
		// With options, the word after timeout isn't the program.
		"timeout -k 1 5 grep x ../file":        "rewrite",
		"timeout 1.5 grep x ../file":           "rewrite",
		"cd src && timeout -k 1 5 git status":  "rewrite",
		"cd src && timeout -k 1 5 npm install": "rewrite",
	})

	// These allow nothing in Claude Code, but in a deny rule they may mean everything.
	c = newClaudeSettings(t)
	c.write(filepath.Join(c.user, "settings.json"), permissions("allow", "Bash()", "Bash(:*)", "*", "B*(npm test)"))
	c.expect("default", map[string]string{"npm test": "rewrite", "git status": "allow"})
	for _, rule := range []string{"Bash()", "Bash(:*)", "*", "B*", "*(git status)"} {
		c.write(filepath.Join(c.user, "settings.json"), permissions("deny", rule))
		c.expect("default", map[string]string{"git status": "leave"})
	}
}

// Claude Code tells keys apart by case, and Go's JSON package alone does not.
func TestHookDecisionKeyCase(t *testing.T) {
	c := newClaudeSettings(t)
	c.write(filepath.Join(c.user, "settings.json"),
		`{"permissions":{"deny":["Bash(git push:*)"],"Deny":[],"Allow":["Bash(npm test)"]},"Permissions":{"deny":[]}}`)
	c.expect("default", map[string]string{"git push": "leave", "npm test": "rewrite", "git status": "allow"})
}

func TestHookDecisionAllowRules(t *testing.T) {
	c := newClaudeSettings(t)
	c.write(filepath.Join(c.user, "settings.json"), "\ufeff"+`{"permissions":{"allow":["Bash(npm run:*)","Bash(go test:*)","Bash(rm:*)","Bash(grep:*)","Bash(cd:*)","Bash(git diff:*)"]}}`)
	want := map[string]string{
		"npm run build":               "allow",
		"npm run build 2>&1 | tail":   "allow",
		"go test ./... && git status": "allow",
		"timeout 60 go test ./...":    "allow",
		"cd src && go test ./...":     "allow",
		"npm install":                 "rewrite",
		"npm run build && npm i":      "rewrite",
		"npm run build $X":            "leave",
		"go test ./... > out.txt":     "leave",
		"FOO=1 go test ./...":         "rewrite",
		// Claude Code checks more than the rules for these.
		"rm -rf x && go test ./...":         "rewrite",
		"grep x /tmp/passwd":                "rewrite",
		"cd /etc && go test ./...":          "rewrite",
		"cd src && git status":              "rewrite",
		"cd a && cd b && go test ./...":     "rewrite",
		"npm run build && cat /etc/passwd":  "rewrite",
		"git diff --no-index a /etc/passwd": "rewrite",
	}
	for _, mode := range []string{"default", "acceptEdits", "dontAsk"} {
		c.expect(mode, want)
	}
	// Auto mode ignores broad allow rules, and plan mode is for reading.
	for _, mode := range []string{"auto", "plan"} {
		c.expect(mode, map[string]string{"npm run build": "rewrite", "go test ./...": "rewrite", "git status": "allow"})
	}
}

// "Don't ask again" on a rewritten command saves a rule for its tok form.
func TestHookDecisionTokRules(t *testing.T) {
	c := newClaudeSettings(t)
	c.write(filepath.Join(c.user, "settings.json"), permissions("allow", "Bash(tok npm test:*)", "Bash(tok go *)"))
	for _, mode := range []string{"default", "dontAsk"} {
		c.expect(mode, map[string]string{
			"npm test":                  "allow",
			"npm test && git status":    "allow",
			"timeout 60 go test ./...":  "allow",
			"npm install":               "rewrite",
			"npm test && rm -rf ../old": "rewrite",
		})
	}
}

// A subagent's command that starts with tok gets --no-cache, after which a rule for it no longer
// matches.
func TestHookDecisionTokInSubagents(t *testing.T) {
	c := newClaudeSettings(t)
	c.write(filepath.Join(c.user, "settings.json"), permissions("allow", "Bash(tok git push:*)", "Bash(npm test:*)", "Bash(tok proxy:*)"))
	for cmd, want := range map[string]string{
		"tok git push origin main": "allow", "tok npm test": "rewrite", "tok git status": "rewrite", "tok -u git push": "rewrite",
		"tok proxy rm x": "rewrite", "tok init": "rewrite",
	} {
		in, _ := json.Marshal(map[string]any{"tool_name": "Bash", "agent_id": "a", "tool_input": map[string]any{"command": cmd}, "cwd": c.project, "permission_mode": "default"})
		out, _ := BuildClaudeHookOutput(string(in))
		got := "rewrite"
		if strings.Contains(out, `"permissionDecision":"allow"`) {
			got = "allow"
		}
		if got != want || !strings.Contains(out, "tok --no-cache ") {
			t.Errorf("%s: %s, want %s: %s", cmd, got, want, out)
		}
	}
}

func TestHookDecisionProjectAllowRules(t *testing.T) {
	c := newClaudeSettings(t)
	c.write(filepath.Join(c.project, ".claude", "settings.local.json"), permissions("allow", "Bash(npm test:*)"))
	c.expect("default", map[string]string{"npm test": "rewrite"})

	c.trust(map[string]bool{filepath.ToSlash(c.project): true})
	c.expect("default", map[string]string{"npm test": "allow", "npm test -- -u": "allow", "npm ci": "rewrite"})
	c.trust(map[string]bool{c.project: false, filepath.Join(c.project, "sub"): true})
	c.expect("default", map[string]string{"npm test": "rewrite"})

	// Trust in a folder covers the ones inside it, but not another repository in there.
	c.trust(map[string]bool{filepath.Dir(c.project): true})
	c.expect("default", map[string]string{"npm test": "allow"})
	if err := os.Mkdir(filepath.Join(c.project, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	c.expect("default", map[string]string{"npm test": "rewrite"})
}

// Claude Code may read the settings of the whole repository, or of the main checkout of a
// worktree. Their deny rules count, but their allow rules might not apply.
func TestHookDecisionRepositorySettings(t *testing.T) {
	c := newClaudeSettings(t)
	repo := c.project
	c.write(filepath.Join(repo, ".claude", "settings.local.json"),
		`{"permissions":{"deny":["Bash(npm publish:*)"],"allow":["Bash(npm test:*)"]}}`)
	c.write(filepath.Join(repo, ".git", "worktrees", "wt", "HEAD"), "ref: refs/heads/wt")
	want := map[string]string{"npm publish": "leave", "npm test": "rewrite", "ls": "allow"}

	worktree := t.TempDir()
	c.write(filepath.Join(worktree, ".git"), "gitdir: "+filepath.ToSlash(repo)+"/.git/worktrees/wt\n")
	for _, dir := range []string{filepath.Join(repo, "packages", "app"), worktree} {
		c.project = dir
		t.Setenv("CLAUDE_PROJECT_DIR", dir)
		c.trust(map[string]bool{repo: true, dir: true})
		c.expect("default", want)
	}
}

func TestHookDecisionAdministratorRules(t *testing.T) {
	c := newClaudeSettings(t)
	c.write(filepath.Join(c.user, "settings.json"), permissions("allow", "Bash(npm test:*)"))
	oldDir, oldPolicies := managedDir, systemPolicies
	defer func() { managedDir, systemPolicies = oldDir, oldPolicies }()
	managedDir = t.TempDir()
	policy := settings{fromUserPolicy, "", []byte(`{"permissions":{"ask":["Bash(wget:*)"]}}`)}
	systemPolicies = func() ([]settings, error) { return []settings{{fromPolicy, "", nil}, policy}, nil }
	c.write(filepath.Join(managedDir, "managed-settings.d", "10.json"), permissions("deny", "Bash(curl:*)"))
	c.expect("default", map[string]string{"npm test": "allow", "curl example.com": "leave", "wget example.com": "leave"})

	// An administrator can turn off everyone else's allow rules.
	c.write(filepath.Join(managedDir, "managed-settings.json"),
		`{"allowManagedPermissionRulesOnly":true,"permissions":{"allow":["Bash(npm ci)"]}}`)
	c.expect("default", map[string]string{"npm test": "rewrite", "npm ci": "allow", "curl example.com": "leave"})

	systemPolicies = func() ([]settings, error) { return nil, errors.New("no access") }
	c.expect("default", map[string]string{"git status": "leave"})
}

// Claude Code uses the allow rules of only one of the administrator's sources.
func TestHookDecisionSeveralAdministratorSources(t *testing.T) {
	c := newClaudeSettings(t)
	oldDir, oldPolicies := managedDir, systemPolicies
	defer func() { managedDir, systemPolicies = oldDir, oldPolicies }()
	managedDir = t.TempDir()
	var policies []settings
	systemPolicies = func() ([]settings, error) { return policies, nil }
	server, files := filepath.Join(c.user, "remote-settings.json"), filepath.Join(managedDir, "managed-settings.json")

	policies = []settings{{fromUserPolicy, "", []byte(`{"permissions":{"allow":["Bash(npm ci)"]}}`)}}
	c.expect("default", map[string]string{"npm ci": "allow", "npm test": "rewrite"})
	c.write(files, `{"permissions":{"allow":["Bash(npm test)"],"deny":["Bash(curl:*)"]}}`)
	c.expect("default", map[string]string{"npm ci": "rewrite", "npm test": "allow", "curl example.com": "leave"})
	c.write(server, "{}")
	c.expect("default", map[string]string{"npm test": "allow"})
	c.write(server, permissions("allow", "Bash(npm audit)"))
	c.expect("default", map[string]string{"npm audit": "allow", "npm test": "rewrite", "curl example.com": "leave"})

	// Any of them can turn off the user's rules.
	c.write(filepath.Join(c.user, "settings.json"), permissions("allow", "Bash(npm outdated)"))
	c.expect("default", map[string]string{"npm outdated": "allow"})
	c.write(files, `{"allowManagedPermissionRulesOnly":true}`)
	c.expect("default", map[string]string{"npm outdated": "rewrite", "npm audit": "allow"})

	// tok can't see the rules that an administrator's program works out.
	c.write(files, `{"policyHelper":{"path":"/opt/policy"}}`)
	c.expect("default", map[string]string{"git status": "leave", "npm audit": "leave"})
}

// Commands that run outside the sandbox are matched by name, so their names have to stay.
func TestHookDecisionSandboxExclusions(t *testing.T) {
	c := newClaudeSettings(t)
	c.write(filepath.Join(c.user, "settings.json"), `{"sandbox":{"excludedCommands":["docker *","gh:*","*"]}}`)
	c.expect("default", map[string]string{"docker ps": "allow", "npm test": "rewrite"})
	c.write(filepath.Join(c.project, ".claude", "settings.json"), `{"sandbox":{"enabled":true}}`)
	c.expect("default", map[string]string{"docker ps": "leave", "gh pr list": "leave", "npm test": "rewrite"})
}

func TestHookLeavesCommandsWhenRulesAreUnknown(t *testing.T) {
	c := newClaudeSettings(t)
	c.write(filepath.Join(c.project, ".claude", "settings.json"), `{"permissions": {`)
	c.expect("default", map[string]string{"git status": "leave", "npm test": "leave"})
	if err := RulesError(c.project); err == nil || !strings.Contains(err.Error(), "settings.json") {
		t.Errorf("the error should name the file: %v", err)
	}
	c.write(filepath.Join(c.project, ".claude", "settings.json"), "")
	c.expect("default", map[string]string{"git status": "allow"})
	c.write(filepath.Join(c.project, ".claude", "settings.json"), `{"permissions":{"deny":"Bash(git push)"}}`)
	c.expect("default", map[string]string{"git status": "leave"})
	if _, ok := SelfTestClaudeHookOutput(`{"tool_name":"Bash","tool_input":{"command":"git status"}}`); !ok {
		t.Error("the self-test should not depend on the user's settings")
	}
}
