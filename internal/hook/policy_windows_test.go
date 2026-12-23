package hook

import (
	"errors"
	"io/fs"
	"strings"
	"syscall"
	"testing"
)

func TestRegistryString(t *testing.T) {
	const version = `SOFTWARE\Microsoft\Windows NT\CurrentVersion`
	if s, err := registryString(syscall.HKEY_LOCAL_MACHINE, version, "ProductName"); err != nil || !strings.HasPrefix(s, "Windows") {
		t.Errorf("ProductName = %q, %v", s, err)
	}
	for _, name := range [][2]string{{version, "No such value"}, {`SOFTWARE\No such key`, "Settings"}, {version, "InstallDate"}} {
		if s, err := registryString(syscall.HKEY_LOCAL_MACHINE, name[0], name[1]); s != "" || !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("%v = %q, %v, want nothing", name, s, err)
		}
	}
}
