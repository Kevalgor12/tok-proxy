package util

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"
)

var (
	// ansiCodes matches control sequences, such as colors and cursor moves, and links.
	ansiCodes = regexp.MustCompile(`\x1b(?:\[[0-?]*[ -/]*[@-~]|\][^\x07\x1b]*(?:\x07|\x1b\\))`)
	redrawnRe = regexp.MustCompile(`[^\n]*\r([^\r\n]+)`)
	spinnerRe = regexp.MustCompile(`(?m)^([ \t]*)[⠋⠙⠹⠸⠼⠴⠦⠧⠇⠏] `)
)

// StripAnsi removes the noise that inflates command output without adding meaning: color and
// cursor codes, the spinner in front of a line, and all but the last version of a line that a
// progress bar drew over and over with carriage returns.
func StripAnsi(raw string) string {
	raw = ansiCodes.ReplaceAllString(raw, "")
	if strings.Contains(raw, "\r") {
		raw = redrawnRe.ReplaceAllString(raw, "$1")
		raw = strings.ReplaceAll(raw, "\r", "")
	}
	if strings.Contains(raw, spinnerStart) {
		raw = spinnerRe.ReplaceAllString(raw, "$1")
	}
	return raw
}

const spinnerStart = "\xe2\xa0" // the bytes that all of spinnerRe's characters start with

// StripColors removes control sequences only, for text whose lines may hold carriage returns of
// their own.
func StripColors(raw string) string { return strings.ReplaceAll(StripCodes(raw), "\r\n", "\n") }

// StripCodes is StripColors for text in which the line endings matter as well.
func StripCodes(raw string) string { return ansiCodes.ReplaceAllString(raw, "") }

// Truncate keeps the first maxLines lines and notes how many were dropped.
func Truncate(text string, maxLines int) string {
	lines := strings.Split(strings.TrimSuffix(text, "\n"), "\n")
	if len(lines) <= maxLines {
		return text
	}
	return strings.Join(lines[:maxLines], "\n") + fmt.Sprintf("\n[+%d more lines]", len(lines)-maxLines)
}

// BytesToTokens estimates the tokens in a number of bytes, at 4 bytes each.
func BytesToTokens(bytes int) int {
	if bytes < 0 {
		bytes = 0
	}
	return bytes / 4
}

func FormatBytes(bytes int) string {
	const kb, mb, gb = 1024, 1024 * 1024, 1024 * 1024 * 1024
	switch {
	case bytes < kb:
		return fmt.Sprintf("%d B", bytes)
	case bytes < mb:
		return fmt.Sprintf("%.1f KB", float64(bytes)/kb)
	case bytes < gb:
		return fmt.Sprintf("%.1f MB", float64(bytes)/mb)
	default:
		return fmt.Sprintf("%.2f GB", float64(bytes)/gb)
	}
}

// FormatNumber renders an int with thousands separators: 1234567 -> "1,234,567".
func FormatNumber(n int) string {
	sign := ""
	if n < 0 {
		sign, n = "-", -n
	}
	digits := strconv.Itoa(n)
	var b strings.Builder
	for i, c := range digits {
		if i > 0 && (len(digits)-i)%3 == 0 {
			b.WriteByte(',')
		}
		b.WriteRune(c)
	}
	return sign + b.String()
}

func Dollar(n float64) string {
	sign := ""
	if n < 0 {
		sign, n = "-", -n
	}
	if n > 0 && n < 0.01 {
		return fmt.Sprintf("%s$%.4f", sign, n)
	}
	return fmt.Sprintf("%s$%.2f", sign, n)
}

func Percent(n float64, digits int) string {
	return fmt.Sprintf("%.*f%%", digits, n)
}

// Pad left- or right-justifies s to width columns, measured in runes so box-drawing and
// other multi-byte glyphs still line up.
func Pad(s string, width int, alignRight bool) string {
	n := utf8.RuneCountInString(s)
	if n >= width {
		return s
	}
	spaces := strings.Repeat(" ", width-n)
	if alignRight {
		return spaces + s
	}
	return s + spaces
}

// EscapeCsv quotes a field only when it contains a comma, quote, or newline.
func EscapeCsv(s string) string {
	if strings.ContainsAny(s, ",\"\n") {
		return `"` + strings.ReplaceAll(s, `"`, `""`) + `"`
	}
	return s
}
