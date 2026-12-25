// Package filter holds the ways in which tok shortens text: language-aware source stripping,
// output line dedup, and JSON structure extraction. Pure functions, no I/O.
package filter

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/Kevalgor12/tok-proxy/internal/config"
	"github.com/Kevalgor12/tok-proxy/internal/util"
)

var langByExt = map[string]string{
	"ts": "ts", "tsx": "tsx",
	"js": "js", "jsx": "jsx", "mjs": "js", "cjs": "js",
	"py":   "py",
	"go":   "go",
	"rs":   "rs",
	"java": "java",
	"cs":   "cs",
	"cpp":  "cpp", "cc": "cpp", "cxx": "cpp", "hpp": "cpp", "hxx": "cpp",
	"c": "c", "h": "c",
	"rb": "rb",
}

func LangFromPath(p string) string {
	dot := strings.LastIndex(p, ".")
	if dot < 0 {
		return ""
	}
	return langByExt[strings.ToLower(p[dot+1:])]
}

var (
	reHooks     = regexp.MustCompile(`\buse[A-Z]\w+\s*(?:<[^>\n]*>\s*)?\(`)
	reClass     = regexp.MustCompile(`\bclass\s+\w+`)
	reInterface = regexp.MustCompile(`\binterface\s+\w+`)
	reExport    = regexp.MustCompile(`(?m)^\s*(?:export\b|module\.exports\b|exports\.\w+\s*=)`)
	reImport    = regexp.MustCompile(`(?m)^\s*import\b|\brequire\(["']`)
	reAsync     = regexp.MustCompile(`\basync\s*(?:\(|[\w$#*])`)
	// reFunction matches a function, a method, or an arrow function that gets a name. The first
	// group is not empty for a type, and the second is the name of a method.
	reFunction = regexp.MustCompile(`(?m)\bfunction\b|(?:\b(type)\s+)?[\w$]+\s*(?::[^=;\n]+)?=\s*(?:async\s*)?(?:\([^()]*(?:\([^()]*\)[^()]*)*\)\s*(?::[^=;{}\n]+)?|[\w$]+)\s*=>` +
		`|^\s+(?:(?:public|private|protected|static|override|async|get|set)\s+)*([\w$#]+)\s*(?:<[^>\n]*>)?\([^()]*(?:\([^()]*\)[^()]*)*\)\s*(?::[^{};=\n]+)?\{`)
	rePyClass  = regexp.MustCompile(`(?m)^\s*class\s+\w+`)
	rePyDef    = regexp.MustCompile(`(?m)^\s*(async\s+)?def\s+\w+`)
	rePyImport = regexp.MustCompile(`(?m)^\s*(?:import\s+\w|from\s+[\w.]+\s+import\b)`)
	reGoFunc   = regexp.MustCompile(`(?m)^func\s+`)
	reGoType   = regexp.MustCompile(`(?m)^type\s+\w+`)
	reGoImport = regexp.MustCompile(`(?m)^import\s+`)
)

// notMethod lists the words that stand in front of a parenthesis and a brace like a method does.
var notMethod = map[string]bool{"if": true, "for": true, "while": true, "switch": true, "catch": true, "with": true, "function": true}

// countFunctions counts the functions of JavaScript or TypeScript code.
func countFunctions(s string) (n int) {
	for _, m := range reFunction.FindAllStringSubmatch(s, -1) {
		if m[1] == "" && !notMethod[m[2]] {
			n++
		}
	}
	return n
}

// SmartSummary says in two lines what is in a source file. The counts are estimates.
func SmartSummary(source, lang string) string {
	clean := FilterCode(source, lang, config.FilterMinimal)
	lineCount := len(strings.Split(strings.TrimSuffix(source, "\n"), "\n"))

	switch {
	case lang == "tsx" || lang == "jsx":
		return fmt.Sprintf("React file: %d exports, %d hooks, %d imports\n%d functions, %d lines",
			count(clean, reExport), count(clean, reHooks), count(clean, reImport), countFunctions(clean), lineCount)

	case lang == "ts" || lang == "js":
		classes := count(clean, reClass)
		interfaces := count(clean, reInterface)
		exports := count(clean, reExport)
		functions := countFunctions(clean)
		asyncFns := count(clean, reAsync)
		imports := count(clean, reImport)
		if classes > 0 {
			return fmt.Sprintf("Module with %d classes, %d interfaces, %d imports\n%d functions (%d async), %d lines", classes, interfaces, imports, functions, asyncFns, lineCount)
		}
		return fmt.Sprintf("Node module: %d exports, %d async functions, %d imports\n%d functions, %d lines", exports, asyncFns, imports, functions, lineCount)

	case lang == "py":
		return fmt.Sprintf("Python module: %d classes, %d functions, %d imports\n%d lines total", count(clean, rePyClass), count(clean, rePyDef), count(clean, rePyImport), lineCount)

	case lang == "go":
		return fmt.Sprintf("Go file: %d functions, %d types, %d import blocks\n%d lines total", count(clean, reGoFunc), count(clean, reGoType), count(clean, reGoImport), lineCount)

	default:
		name := lang
		if name == "" {
			name = "text"
		}
		return fmt.Sprintf("%s file: %d lines, %d bytes", name, lineCount, len(source))
	}
}

func count(s string, re *regexp.Regexp) int { return len(re.FindAllString(s, -1)) }

var (
	timeRe = regexp.MustCompile(`\d{4}[-/]\d{2}[-/]\d{2}[T ]\d{2}:\d{2}:\d{2}(?:[.,]\d+)?(?:Z|[+-]\d{2}:?\d{2})?|` +
		`\d{2}/[A-Z][a-z]{2}/\d{4}:\d{2}:\d{2}:\d{2}(?: [+-]\d{4})?|\b\d{2}:\d{2}:\d{2}(?:[.,]\d+)?\b`)
	uuidRestRe = regexp.MustCompile(`(?i)^(?:-[0-9a-f]{4}){3}-[0-9a-f]{12}\b`)
)

// withoutTimes replaces the times in a line by the same text for all of them. Each of them has
// a part like 10:11:12, and looking for that first is much faster than the expression.
func withoutTimes(line string) string {
	digits := func(i int) bool { return line[i] >= '0' && line[i] <= '9' && line[i+1] >= '0' && line[i+1] <= '9' }
	for i := 2; i+5 < len(line); i++ {
		if line[i] == ':' && line[i+3] == ':' && digits(i-2) && digits(i+1) && digits(i+4) {
			return timeRe.ReplaceAllString(line, "<TIME>")
		}
	}
	return line
}

// withoutIDs replaces the hashes and UUIDs in a line by the same text for all of them. A word or
// a number alone is none.
func withoutIDs(line string) string {
	var out strings.Builder
	done := 0
	for i := 0; i < len(line); i++ {
		start, digits, letters, others := i, 0, 0, 0
		for ; i < len(line); i++ {
			c := line[i]
			if c >= '0' && c <= '9' {
				digits++
			} else if c |= 0x20; c >= 'a' && c <= 'f' {
				letters++
			} else if c >= 'g' && c <= 'z' || line[i] == '_' {
				others++
			} else {
				break
			}
		}
		if others > 0 || i-start < 8 {
			continue
		}
		if i-start == 8 {
			rest := uuidRestRe.FindString(line[i:])
			digits += strings.IndexAny(rest, "0123456789") + 1
			letters += strings.IndexAny(rest, "abcdefABCDEF") + 1
			i += len(rest)
		}
		if digits > 0 && letters > 0 {
			out.WriteString(line[done:start] + "<ID>")
			done = i
		}
	}
	if done == 0 {
		return line
	}
	return out.String() + line[done:]
}

// DeduplicateLines shows each line of a log once. Of lines that differ only in their time or ID
// it keeps the last, in its place, with the number of them.
func DeduplicateLines(raw string) string {
	var lines, keys []string
	count := map[string]int{}
	for _, line := range strings.Split(util.StripAnsi(raw), "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		key := withoutIDs(withoutTimes(line))
		lines, keys = append(lines, line), append(keys, key)
		count[key]++
	}
	left := map[string]int{}
	for key, n := range count {
		left[key] = n
	}
	var out []string
	for i, line := range lines {
		if left[keys[i]]--; left[keys[i]] > 0 {
			continue
		}
		if n := count[keys[i]]; n > 1 {
			line = fmt.Sprintf("%s (×%d)", line, n)
		}
		out = append(out, line)
	}
	return strings.Join(out, "\n")
}

// ExtractStructure reduces a decoded JSON value to its shape: arrays keep one sample
// element, objects keep their keys, and scalars become their type name.
func ExtractStructure(value any) any { return extractStructure(value, 0) }

func extractStructure(value any, depth int) any {
	if depth > 6 {
		return "<...>"
	}
	switch v := value.(type) {
	case nil:
		return "null"
	case []any:
		if len(v) == 0 {
			return []any{}
		}
		return []any{extractStructure(v[0], depth+1)}
	case map[string]any:
		out := map[string]any{}
		for k, val := range v {
			out[k] = extractStructure(val, depth+1)
		}
		return out
	case string:
		return "string"
	case float64:
		return "number"
	case bool:
		return "boolean"
	default:
		return "object"
	}
}
