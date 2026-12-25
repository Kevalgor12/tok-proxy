package handlers

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"regexp"
	"slices"
	"sort"
	"strings"

	"github.com/Kevalgor12/tok-proxy/internal/filter"
	"github.com/Kevalgor12/tok-proxy/internal/util"
)

// HTTP fetchers (curl, wget) and env.

const (
	smallBody = 2000 // a JSON body up to this size is shown as it is
	longLine  = 2000 // characters kept of one line, such as minified code
	lineEnd   = 100  // characters kept of its end, where curl -w prints the status
	pageText  = 3000 // characters kept of a web page's text
)

var (
	// curlMeter matches the progress meter that curl prints when its output is captured.
	curlMeter = regexp.MustCompile(`^(?:\s*% Total\s.*|\s+Dload\s+Upload\s.*|\s*\d+\s+[\d.]+[kMG]?\s.*(?:--:--:--|\d+:\d\d:\d\d).*)$`)
	wgetNoise = regexp.MustCompile(`^(?:--\d{4}-\d\d-\d\d .*|Resolving .*\.\.\. [0-9a-f.:, ]+|Connecting to .*\.\.\. connected\.|Reusing existing connection .*|Length: .*|Saving to: .*|\s*\d+K [ .]+.*|\S.*\s\d+%\[.*)$`)

	wgetDone     = regexp.MustCompile(`^(?:HTTP request sent, awaiting response\.\.\. (?:200 OK)?|\d{4}-\d\d-\d\d .* - written to stdout .*)$`)
	htmlDocRe    = regexp.MustCompile(`(?i)^\s*<(!doctype html|html)`)
	htmlUnseenRe = regexp.MustCompile(`(?is)<script\b.*?</script>|<style\b.*?</style>|<!--.*?-->`)
	htmlTagRe    = regexp.MustCompile(`<[^>]+>`)
	whitespaceRe = regexp.MustCompile(`\s+`)
	htmlTitleRe  = regexp.MustCompile(`(?i)<title[^>]*>([^<]+)</title>`)
)

func HandleCurl(args []string, ultra bool) Result {
	r := execute("curl", args)
	raw := combined(r)
	notes := tidy(r.Stderr, curlMeter)
	body := shortBody(r.Stdout, ultra)
	switch {
	case body == "" && notes == "" && r.ExitCode == 0 && !curlToFile(args):
		body = "(empty response)"
	case body == "":
		body = notes
	case notes != "":
		body = notes + "\n" + body // curl prints the headers of -v before the body
	}
	return finalize(body, r, raw, "curl")
}

// curlToFile reports whether curl saves the response instead of printing it.
func curlToFile(args []string) bool {
	return slices.ContainsFunc(args, func(a string) bool {
		if strings.HasPrefix(a, "--") {
			name, _, _ := strings.Cut(a, "=")
			return name == "--output" || name == "--remote-name" || name == "--remote-name-all" || name == "--upload-file"
		}
		return strings.HasPrefix(a, "-") && strings.ContainsAny(a, "oOT")
	})
}

func HandleWget(args []string, ultra bool) Result {
	r := execute("wget", args)
	if r.ExitCode == 0 && wgetToStdout(args) {
		// The download itself is the output, as with curl.
		body := firstNonEmpty(shortBody(r.Stdout, ultra), "(empty response)")
		if notes := tidy(r.Stderr, wgetNoise, wgetDone); notes != "" {
			body = notes + "\n" + body // such as the headers, with -S
		}
		return finalize(body, r, combined(r), "wget")
	}
	return messages("wget", r, ultra, wgetNoise)
}

// wgetToStdout reports whether wget writes the download to stdout: -O -, -O-, a cluster
// such as -qO-, or --output-document=-.
func wgetToStdout(args []string) bool {
	for i, a := range args {
		next := i+1 < len(args) && args[i+1] == "-"
		switch {
		case a == "--":
			return false
		case a == "--output-document=-":
			return true
		case a == "--output-document":
			return next
		case len(a) > 1 && a[0] == '-' && a[1] != '-':
			// Short options before O must be ones without a value, or O is part of a value.
			j := strings.IndexByte(a, 'O')
			if j < 0 || strings.Trim(a[1:j], "qvdcNSkKmprxbn46H") != "" {
				continue
			}
			if a[j+1:] == "" {
				return next
			}
			return a[j+1:] == "-"
		}
	}
	return false
}

// HandleEnv shows the names of the environment variables, without their values, which often hold
// tokens and secrets. It doesn't touch the output of a program that env runs, or the one value
// that printenv is asked for.
func HandleEnv(program string, args []string, ultra bool) Result {
	r := execute(program, args)
	raw := combined(r)
	set, lists := envLists(program, args)
	if !lists || r.ExitCode != 0 {
		return content("env", r, ultra)
	}

	// Only names that tok knows count, since a line of a long value can look like one.
	known := map[string]bool{}
	for _, v := range append(os.Environ(), set...) {
		name, _, _ := strings.Cut(v, "=")
		known[strings.ToUpper(name)] = true
	}
	var keys []string
	for _, l := range strings.FieldsFunc(r.Stdout, func(c rune) bool { return c == '\n' || c == 0 }) {
		if name, _, ok := strings.Cut(l, "="); ok && name != "" && known[strings.ToUpper(name)] {
			keys = append(keys, name)
		}
	}
	sort.Strings(keys)
	filtered := fmt.Sprintf("%d environment variables (values redacted):\n%s", len(keys), strings.Join(keys, ", "))
	return Result{Filtered: filtered, Exit: r.ExitCode, Raw: raw, CmdType: "env", ExecMs: r.ExecMs, Private: true}
}

// envLists reports whether env or printenv lists the whole environment, and returns the variables
// that args set.
func envLists(program string, args []string) (set []string, lists bool) {
	if program == "printenv" {
		return nil, len(positionals(args)) == 0
	}
	for i := 0; i < len(args); i++ {
		switch a := args[i]; {
		case a == "-u" || a == "-C" || a == "--unset" || a == "--chdir":
			i++
		case strings.HasPrefix(a, "-S") || strings.HasPrefix(a, "--split-string") || a == "--help" || a == "--version":
			return nil, false
		case strings.HasPrefix(a, "-"):
		case strings.Contains(a, "="):
			set = append(set, a)
		default:
			return nil, false // the program to run
		}
	}
	return set, true
}

// shortBody shortens a response: a large JSON document to its structure, a web page to its
// text, and anything else to its first and last lines. What is cut is marked.
func shortBody(body string, ultra bool) string {
	clean := strings.TrimSpace(util.StripColors(body))
	var parsed any
	doc := json.NewDecoder(strings.NewReader(clean))
	if len(clean) > smallBody && doc.Decode(&parsed) == nil {
		// Something short after the document is what -w prints, such as the status.
		size := int(doc.InputOffset())
		if rest := strings.TrimSpace(clean[size:]); size > smallBody && len(rest) <= lineEnd {
			structure := jsonStringify(filter.ExtractStructure(parsed))
			return strings.TrimSpace(fmt.Sprintf("JSON (%s), structure only:\n%s\n[+%d more characters]\n%s",
				util.FormatBytes(size), cutMiddle(structure, ultra), max(size-len(structure), 1), rest))
		}
	}
	if htmlDocRe.MatchString(clean) {
		text := htmlTagRe.ReplaceAllString(htmlUnseenRe.ReplaceAllString(clean, " "), " ")
		text = strings.TrimSpace(whitespaceRe.ReplaceAllString(text, " "))
		head := fmt.Sprintf("HTML (%s)", util.FormatBytes(len(clean)))
		if t := htmlTitleRe.FindStringSubmatch(clean); t != nil {
			head += fmt.Sprintf(" %q", strings.TrimSpace(t[1]))
		}
		shown := []rune(text)
		shown = limit(shown, lines(pageText, ultra))
		return fmt.Sprintf("%s, text only:\n%s\n[+%d more characters]", head, string(shown), max(len(clean)-len(string(shown)), 1))
	}
	return clipLines(cutMiddle(clean, ultra))
}

// clipLines cuts the middle out of very long lines.
func clipLines(text string) string {
	rows := strings.Split(text, "\n")
	for i, row := range rows {
		rows[i] = util.ClipMiddle(row, longLine, lineEnd)
	}
	return strings.Join(rows, "\n")
}

func jsonStringify(v any) string {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(v); err != nil {
		return ""
	}
	return strings.TrimRight(buf.String(), "\n")
}
