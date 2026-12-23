package hook

import (
	"fmt"
	"os/exec"
	"os/user"
	"path/filepath"

	"github.com/Kevalgor12/tok-proxy/internal/util"
)

// systemPolicies returns the Claude Code settings an administrator set with a configuration
// profile. It is a variable for tests.
var systemPolicies = func() (found []settings, err error) {
	const dir, file = "/Library/Managed Preferences", "com.anthropic.claudecode.plist"
	files := []string{filepath.Join(dir, file)}
	if u, err := user.Current(); err == nil {
		files = append(files, filepath.Join(dir, u.Username, file))
	}
	for _, f := range files {
		if !util.FileExists(f) {
			continue
		}
		s, err := plistJSON(f)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", f, err)
		}
		found = append(found, settings{fromPolicy, f, s})
	}
	return found, nil
}

// plistJSON returns a property list file as JSON.
func plistJSON(file string) ([]byte, error) {
	return exec.Command("/usr/bin/plutil", "-convert", "json", "-o", "-", "--", file).Output()
}
