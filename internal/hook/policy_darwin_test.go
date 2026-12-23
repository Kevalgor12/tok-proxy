package hook

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestPlistJSON(t *testing.T) {
	file := filepath.Join(t.TempDir(), "p.plist")
	const plist = `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict><key>permissions</key><dict><key>deny</key><array><string>Bash(curl:*)</string></array></dict></dict></plist>`
	if err := os.WriteFile(file, []byte(plist), 0o644); err != nil {
		t.Fatal(err)
	}
	out, err := plistJSON(file)
	if err != nil {
		t.Fatal(err)
	}
	var s struct{ Permissions struct{ Deny []string } }
	if json.Unmarshal(out, &s) != nil || len(s.Permissions.Deny) != 1 || s.Permissions.Deny[0] != "Bash(curl:*)" {
		t.Errorf("got %s", out)
	}
	if _, err := plistJSON(filepath.Join(t.TempDir(), "missing.plist")); err == nil {
		t.Error("a missing file should be an error")
	}
}
