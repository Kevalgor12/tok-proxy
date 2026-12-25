package handlers

import (
	"regexp"
	"slices"
	"strings"

	"github.com/Kevalgor12/tok-proxy/internal/filter"
	"github.com/Kevalgor12/tok-proxy/internal/run"
	"github.com/Kevalgor12/tok-proxy/internal/util"
)

// dockerNoise matches the progress of a build, a pull, or a push.
var dockerNoise = regexp.MustCompile(`^(?:\s*[0-9a-f]{12}(?: |:).*\b(?:Pulling fs layer|Waiting|Downloading|Verifying Checksum|Download complete|` +
	`Extracting|Pull complete|Preparing|Pushing|Already exists|Layer already exists|Mounted from .*)\s*.*` +
	`|#\d+ (?:sha256:|DONE |CACHED|transferring |extracting |\.\.\.|resolve |exporting |writing |naming |unpacking ).*` +
	`|\s*(?:Container|Network|Volume) \S+ +(?:Creating|Starting|Stopping|Removing|Recreate|Waiting) *.*` +
	`|\[\+\] (?:Running|Building|Pulling) .*)$`)

func HandleDocker(args []string, ultra bool) Result {
	r := execute("docker", args)
	words, cmdType := subcommand("docker", args)
	verb := words[0]
	if verb == "compose" || verb == "container" || verb == "image" || verb == "volume" || verb == "network" {
		verb = word(words, 1)
	}
	switch verb {
	case "logs":
		return logs(cmdType, r, ultra)
	case "ps", "images", "ls":
		return table(cmdType, r, ultra)
	case "build", "buildx", "pull", "push", "up", "down", "create", "start", "stop", "restart", "rm", "rmi", "prune", "load":
		return messages(cmdType, r, ultra, dockerNoise)
	}
	return content(cmdType, r, ultra)
}

func HandleKubectl(args []string, ultra bool) Result {
	r := execute("kubectl", args)
	words, cmdType := subcommand("kubectl", args)
	switch words[0] {
	case "logs":
		return logs(cmdType, r, ultra)
	case "get", "top":
		return table(cmdType, r, ultra)
	}
	return content(cmdType, r, ultra)
}

// logs shows a program's log. Lines that differ only in their time or ID appear once, with a
// count, and of a long log the start, the end, and the errors stay.
func logs(cmdType string, r run.Result, ultra bool) Result {
	raw := combined(r)
	text := filter.DeduplicateLines(raw)
	if text == "" && r.ExitCode == 0 {
		text = "(no logs)"
	}
	return finalize(util.FocusLines(text, lines(failureLines, ultra)), r, raw, cmdType)
}

// table shows a list with columns, or several of them with blank lines in between.
func table(cmdType string, r run.Result, ultra bool) Result {
	raw := combined(r)
	var tables []string
	for _, text := range strings.Split(strings.TrimRight(util.StripAnsi(raw), "\n"), "\n\n") {
		tables = append(tables, strings.Join(squeezeTable(strings.Split(text, "\n")), "\n"))
	}
	return listing(strings.Join(tables, "\n\n"), cmdType, r, ultra)
}

var tableHeaderRe = regexp.MustCompile(`^[A-Z][A-Z0-9()%/_-]*(?: {1,}[A-Z0-9][A-Z0-9()%/_-]*)*\s*$`)

// squeezeTable takes the padding out of a table that has a header in capital letters. An empty
// cell becomes "-", so that every row keeps its columns. Rows that don't fit the header are not
// a table tok knows, and nothing changes then.
func squeezeTable(rows []string) []string {
	if len(rows) < 2 || !tableHeaderRe.MatchString(rows[0]) {
		return rows
	}
	header := []rune(rows[0])
	var starts []int
	for i, c := range header {
		if c != ' ' && (i == 0 || (i > 1 && header[i-1] == ' ' && header[i-2] == ' ')) {
			starts = append(starts, i)
		}
	}
	out := make([]string, 0, len(rows))
	for _, row := range rows {
		cells := make([]string, len(starts))
		text := []rune(row)
		for k, start := range starts {
			end := len(text)
			if k+1 < len(starts) {
				end = min(end, starts[k+1])
			}
			if start < end {
				cells[k] = strings.TrimSpace(string(text[start:end]))
			}
			if start > 0 && start <= len(text) && text[start-1] != ' ' {
				return rows
			}
			if cells[k] == "" {
				cells[k] = "-"
			}
		}
		for len(cells) > 1 && cells[len(cells)-1] == "-" {
			cells = slices.Delete(cells, len(cells)-1, len(cells))
		}
		out = append(out, strings.Join(cells, "  "))
	}
	return out
}
