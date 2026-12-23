//go:build !windows && !darwin

package hook

// systemPolicies returns no settings: here an administrator's are only in files. It is a
// variable for tests.
var systemPolicies = func() ([]settings, error) { return nil, nil }
