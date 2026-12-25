// Package transcript finds and reads the logs that Claude Code keeps of its sessions.
package transcript

import (
	"bufio"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Files returns the transcripts below root that have changed since a time.
func Files(root string, since time.Time) (files []string) {
	_ = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(d.Name(), ".jsonl") {
			return nil // skips what can't be read and goes on
		}
		if info, err := d.Info(); err == nil && !info.ModTime().Before(since) {
			files = append(files, path)
		}
		return nil
	})
	return files
}

// EachLine calls f with every line of a transcript. A line can be megabytes long.
func EachLine(file string, f func(line []byte)) error {
	in, err := os.Open(file)
	if err != nil {
		return err
	}
	defer in.Close()
	r := bufio.NewReaderSize(in, 1<<20)
	for {
		line, err := r.ReadBytes('\n')
		if len(line) > 0 {
			f(line)
		}
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
	}
}
