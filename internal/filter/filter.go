// Package filter holds tok's compression primitives: language-aware source stripping,
// output line dedup, and JSON structure extraction. Pure functions, no I/O.
package filter

import (
	"fmt"
	"regexp"
	"strings"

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
	reTsxProps   = regexp.MustCompile(`interface\s+\w*Props|type\s+\w*Props\s*=|\bprops\.\w+`)
	reHooks      = regexp.MustCompile(`\buse[A-Z]\w+\s*\(`)
	reComponent  = regexp.MustCompile(`export\s+(default\s+)?(function|const)\s+[A-Z]`)
	reReturnJSX  = regexp.MustCompile(`\breturn\s*\(\s*<`)
	reClass      = regexp.MustCompile(`\bclass\s+\w+`)
	reInterface  = regexp.MustCompile(`\binterface\s+\w+`)
	reExport     = regexp.MustCompile(`\bexport\s+(default\s+|const\s+|function\s+|class\s+|interface\s+|type\s+|enum\s+|let\s+|var\s+)`)
	reFunction   = regexp.MustCompile(`\bfunction\s+\w+|\bconst\s+\w+\s*=\s*(async\s+)?\(`)
	reAsync      = regexp.MustCompile(`\basync\s+(function|\()`)
	reImportLine = regexp.MustCompile(`(?m)^import\s+`)
	rePyClass    = regexp.MustCompile(`(?m)^\s*class\s+\w+`)
	rePyDef      = regexp.MustCompile(`(?m)^\s*(async\s+)?def\s+\w+`)
	rePyImport   = regexp.MustCompile(`(?m)^(import\s+|from\s+\w)`)
	reGoFunc     = regexp.MustCompile(`(?m)^func\s+`)
	reGoType     = regexp.MustCompile(`(?m)^type\s+\w+`)
	reGoImport   = regexp.MustCompile(`(?m)^import\s+`)
)

func SmartSummary(source, lang string) string {
	clean := util.StripAnsi(source)
	lineCount := len(strings.Split(strings.TrimSuffix(clean, "\n"), "\n"))

	switch {
	case lang == "tsx" || lang == "jsx":
		props := count(clean, reTsxProps)
		hooks := count(clean, reHooks)
		isComponent := reComponent.MatchString(clean) || reReturnJSX.MatchString(clean)
		renders := "JSX content"
		if isComponent {
			renders = "a component"
		}
		return fmt.Sprintf("React component: %d props, %d hooks, renders %s\n%d lines total", props, hooks, renders, lineCount)

	case lang == "ts" || lang == "js":
		classes := count(clean, reClass)
		interfaces := count(clean, reInterface)
		exports := count(clean, reExport)
		functions := count(clean, reFunction)
		asyncFns := count(clean, reAsync)
		imports := count(clean, reImportLine)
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
		return fmt.Sprintf("%s file: %d lines, %d bytes", name, lineCount, len(clean))
	}
}

func count(s string, re *regexp.Regexp) int { return len(re.FindAllString(s, -1)) }

var (
	timeRe = regexp.MustCompile(`\d{4}[-/]\d{2}[-/]\d{2}[T ]\d{2}:\d{2}:\d{2}(?:[.,]\d+)?(?:Z|[+-]\d{2}:?\d{2})?|` +
		`\d{2}/[A-Z][a-z]{2}/\d{4}:\d{2}:\d{2}:\d{2}(?: [+-]\d{4})?|\b\d{2}:\d{2}:\d{2}(?:[.,]\d+)?\b`)
	hexRe = regexp.MustCompile(`(?i)\b[0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12}\b|\b[0-9a-f]{8,}\b`)
)

// withoutID replaces an ID by the same text for all of them. A word or a number alone is none.
func withoutID(s string) string {
	if strings.ContainsAny(s, "0123456789") && strings.ContainsAny(strings.ToLower(s), "abcdef") {
		return "<ID>"
	}
	return s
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
		key := hexRe.ReplaceAllStringFunc(timeRe.ReplaceAllString(line, "<TIME>"), withoutID)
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
