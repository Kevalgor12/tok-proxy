// Package constants holds the cross-cutting values: the version and the hook
// exit-code protocol. Anything domain-specific lives beside the package that owns it.
package constants

// Version is the tok release line.
const Version = "0.4.7"

// Exit codes for `tok rewrite` - the contract for hook scripts. It never exits 0, which they
// take as approval to run the command without asking.
const (
	ExitNoRewrite = 1 // no rule matched: run the command unchanged
	ExitDeny      = 2 // a deny rule matched: hand off to the tool's native deny
	ExitAsk       = 3 // a rule matched: emit the rewrite but keep the user prompt
)
