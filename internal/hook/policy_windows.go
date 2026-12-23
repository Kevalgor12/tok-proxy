package hook

import (
	"errors"
	"fmt"
	"io/fs"
	"syscall"
	"unsafe"
)

// systemPolicies returns the Claude Code settings an administrator put in the registry. It is
// a variable for tests.
var systemPolicies = func() (found []settings, err error) {
	const key = `SOFTWARE\Policies\ClaudeCode`
	for _, p := range []struct {
		root syscall.Handle
		settings
	}{
		{syscall.HKEY_LOCAL_MACHINE, settings{from: fromPolicy, name: `registry key HKLM\` + key}},
		{syscall.HKEY_CURRENT_USER, settings{from: fromUserPolicy, name: `registry key HKCU\` + key}},
	} {
		s, err := registryString(p.root, key, "Settings")
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return nil, fmt.Errorf("%s: %w", p.name, err)
		}
		p.json = []byte(s)
		found = append(found, p.settings)
	}
	return found, nil
}

// registryString returns a text value from the registry.
func registryString(root syscall.Handle, key, value string) (string, error) {
	keyName, _ := syscall.UTF16PtrFromString(key)
	valueName, _ := syscall.UTF16PtrFromString(value)
	var h syscall.Handle
	if err := syscall.RegOpenKeyEx(root, keyName, 0, syscall.KEY_READ, &h); err != nil {
		return "", err
	}
	defer syscall.RegCloseKey(h)
	var kind, size uint32
	if err := syscall.RegQueryValueEx(h, valueName, nil, &kind, nil, &size); err != nil {
		return "", err
	}
	if kind != syscall.REG_SZ && kind != syscall.REG_EXPAND_SZ {
		return "", fs.ErrNotExist // Claude Code reads only text
	}
	buf := make([]uint16, size/2+1)
	if err := syscall.RegQueryValueEx(h, valueName, nil, &kind, (*byte)(unsafe.Pointer(&buf[0])), &size); err != nil {
		return "", err
	}
	return syscall.UTF16ToString(buf), nil
}
