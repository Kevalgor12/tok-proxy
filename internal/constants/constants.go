// Package constants holds the cross-cutting values: the version and the hook
// exit-code protocol. Anything domain-specific lives beside the package that owns it.
package constants

// Version is the tok release line.
const Version = "0.4.10"

// Exit codes for `tok rewrite` - the contract for hook scripts. It never exits 0, which they
// take as approval to run the command without asking.
const (
	ExitNoRewrite = 1 // tok leaves the command alone: run it unchanged
	ExitAsk       = 3 // tok printed the rewritten command: run that, but keep the user prompt
)
