// Package util holds the generic, domain-free helpers the rest of tok builds on:
// paths, file I/O, formatting, and time math. Nothing here knows about commands or hooks.
package util

import (
	"bytes"
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"time"
)

// TokHome is the single directory tok keeps everything in (~/.tok), for data and config.
//
// On Windows this deliberately avoids %LOCALAPPDATA%/%APPDATA%. Store/MSIX-packaged apps
// (Claude Desktop, Store VS Code) run sandboxed, and Windows redirects those folders into the
// package's private LocalCache - so a hook spawned by Claude would write savings somewhere the
// terminal never reads. The home directory isn't redirected, so ~/.tok is the same in both.
// Override with TOK_HOME.
func TokHome() string {
	if h := os.Getenv("TOK_HOME"); h != "" {
		return h
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".tok")
}

func DataDir() string   { return TokHome() }
func ConfigDir() string { return TokHome() }

// ClaudeDir is the folder of the user's Claude Code settings and transcripts.
func ClaudeDir() string {
	if dir := os.Getenv("CLAUDE_CONFIG_DIR"); dir != "" {
		return dir
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".claude")
}

// EnsureDir makes a directory (and parents) for the user alone, ignoring the error - a later
// write will fail loudly if it mattered, and a missing dir is never worth crashing over.
func EnsureDir(dir string) { _ = os.MkdirAll(dir, 0o700) }

func FileExists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

// ReadFileIfExists returns the contents and true, or "" and false if the file can't be read.
func ReadFileIfExists(p string) (string, bool) {
	b, err := os.ReadFile(p)
	if err != nil {
		return "", false
	}
	return string(b), true
}

// ReplaceFile gives a file new content in one step, so that a crash or a full disk can't
// leave half of it. It follows a link to the file behind it, and refuses a read-only file. A
// new file is for the user alone.
func ReplaceFile(p string, content []byte) error {
	EnsureDir(filepath.Dir(p))
	if target, err := filepath.EvalSymlinks(p); err == nil {
		p = target
	}
	mode := os.FileMode(0o600)
	if info, err := os.Stat(p); err == nil {
		f, err := os.OpenFile(p, os.O_WRONLY, 0)
		if err != nil {
			return err
		}
		f.Close()
		mode = info.Mode().Perm()
	}
	tmp, err := os.CreateTemp(filepath.Dir(p), ".tok-*.tmp")
	if err != nil {
		return err
	}
	_, err = tmp.Write(content)
	err = errors.Join(err, tmp.Sync(), tmp.Close())
	if err == nil {
		err = os.Chmod(tmp.Name(), mode)
	}
	if err == nil {
		err = Rename(tmp.Name(), p)
	}
	if err != nil {
		_ = os.Remove(tmp.Name())
	}
	return err
}

// Rename moves a file over another one. Windows refuses that while any program has the other
// file open, even to read it, so it tries for a moment.
func Rename(from, to string) error {
	err := os.Rename(from, to)
	for i := 0; err != nil && runtime.GOOS == "windows" && i < 10; i++ {
		time.Sleep(10 * time.Millisecond)
		err = os.Rename(from, to)
	}
	return err
}

// DecodeJSON reads the JSON of a settings file into v. It accepts the byte order mark some
// Windows editors put in front, leaves v as it is for an empty file, and names the line of a
// mistake.
func DecodeJSON(data []byte, v any) error {
	data = bytes.TrimPrefix(data, []byte("\xef\xbb\xbf"))
	if len(bytes.TrimSpace(data)) == 0 {
		return nil
	}
	err := json.Unmarshal(data, v)
	line := func(offset int64) int {
		return 1 + bytes.Count(data[:min(offset, int64(len(data)))], []byte("\n"))
	}
	var syntax *json.SyntaxError
	var kind *json.UnmarshalTypeError
	switch {
	case errors.As(err, &syntax):
		return fmt.Errorf("line %d is not valid JSON: %w", line(syntax.Offset), err)
	case errors.As(err, &kind) && kind.Field != "":
		return fmt.Errorf("line %d: %q has the wrong type (%s)", line(kind.Offset), kind.Field, kind.Value)
	}
	return err
}

// AppendErrorLog records a background failure to ~/.tok/errors.log. It must never crash.
func AppendErrorLog(scope string, err error) {
	defer func() { _ = recover() }()
	EnsureDir(DataDir())
	path := filepath.Join(DataDir(), "errors.log")
	RotateIfLarge(path, 1<<20)
	f, e := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if e != nil {
		return
	}
	defer f.Close()
	fmt.Fprintf(f, "[%s] [%s] %v\n", NowIso(), scope, err)
}

// ShortHash is a stable 16-char content fingerprint used by the output cache.
func ShortHash(input string) string {
	sum := sha1.Sum([]byte(input))
	return hex.EncodeToString(sum[:])[:16]
}

// Unique returns the input with duplicates removed, preserving first-seen order.
func Unique[T comparable](in []T) []T {
	seen := make(map[T]struct{}, len(in))
	out := make([]T, 0, len(in))
	for _, v := range in {
		if _, ok := seen[v]; ok {
			continue
		}
		seen[v] = struct{}{}
		out = append(out, v)
	}
	return out
}
