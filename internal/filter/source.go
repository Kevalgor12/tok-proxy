package filter

import (
	"regexp"
	"strings"

	"github.com/Kevalgor12/tok-proxy/internal/config"
)

var (
	cLike = map[string]bool{"ts": true, "tsx": true, "js": true, "jsx": true, "go": true, "rs": true, "java": true, "cs": true, "cpp": true, "c": true}

	cppRaw = regexp.MustCompile(`R"[^(\s]*\(`)

	// notPlain finds text that scan can't read, where a comment sign may be part of a value.
	notPlain = map[string]*regexp.Regexp{
		"rb":  regexp.MustCompile("<<[-~]?[\"'`A-Za-z_]" + `|%[qQwWiIrxs]?[{(\[<|!/]|(?m)^=begin|^__END__|#\{[^}\n]*["']|[\s(,=\[]\?["'#/]`),
		"go":  regexp.MustCompile(`(?m)^import "C"`), // the comment above it is C code
		"cpp": cppRaw,
		"c":   cppRaw, // a header may be C++
		"cs":  regexp.MustCompile(`"""|@\$?"|\$@"`),
	}
)

// FilterCode strips comments (and, at the aggressive level, function bodies) from source code
// in a language it knows. Anything else comes back as it is, and so does a file that it can't
// read for certain, since a wrong guess would change the code.
func FilterCode(source, lang string, level config.FilterLevel) string {
	if level == config.FilterNone || (!cLike[lang] && lang != "py" && lang != "rb") {
		return source
	}
	if re := notPlain[lang]; re != nil && re.MatchString(source) {
		return source
	}
	if lang != "tsx" && lang != "jsx" && strings.HasPrefix(strings.TrimLeft(source, "\ufeff \t\r\n"), "<") {
		return source // XML, such as the translations that Qt keeps in .ts files
	}
	plain := strings.ReplaceAll(source, "\r\n", "\n")
	if strings.Contains(plain, "\r") {
		return source // old line endings, which scan would miss
	}
	kinds, ok := scan(plain, lang)
	if !ok {
		return source
	}
	source, kinds = withoutComments(plain, kinds)
	if level == config.FilterAggressive {
		return foldBodies(source, kinds, lang)
	}
	return source
}

// kind says what a byte of source code is part of.
type kind byte

const (
	code kind = iota
	text      // a string, a character, or a regular expression
	comment
)

// keptComments are comments that tell a tool what to do.
var keptComments = regexp.MustCompile(`^(?://go:|//export |// \+build|///? ?<reference|//\s*@ts-|//\s*eslint-|/\*\s*eslint-|//nolint|#!|#\s*(?:type:|noqa|pragma:|-\*-|frozen_string_literal))`)

// scan finds the strings and comments of source. It isn't ok when a string has no end, which
// means that scan has misread something.
func scan(source, lang string) (kinds []kind, ok bool) {
	kinds = make([]kind, len(source))
	mark := func(from, to int, k kind) {
		for i := from; i < to; i++ {
			kinds[i] = k
		}
	}
	hash := lang == "py" || lang == "rb"
	js := lang == "ts" || lang == "tsx" || lang == "js" || lang == "jsx"
	jsx := js && lang != "ts"
	// What is open around i in a file that may have JSX: '{' for code, '<' for a tag, and '>'
	// for the content of an element, which is text.
	var open []byte
	inside := func(c byte) bool { return len(open) > 0 && open[len(open)-1] == c }
	// ending returns the index after the string that the quote at i opens.
	ending := func(i int, quote string, long bool) int {
		if (lang == "py" && formatPrefix.MatchString(source[max(0, i-3):i])) || (lang == "cs" && before(source, i) == '$') {
			return formatted(source, i+len(quote), quote, long)
		}
		return closing(source, i+len(quote), quote, long)
	}
	last := byte('\n') // the last character of the code before i, apart from spaces
	word := ""         // the word that ends with it
	for i := 0; i < len(source); {
		if jsx && (inside('>') || inside('<')) {
			switch next, ok := jsxStep(source, i, &open, mark); {
			case !ok:
				return nil, false
			case next > i:
				i, last, word = next, before(source, next), ""
				if last == '>' {
					last = ')' // an element is a value
				}
				continue
			}
		}
		rest := source[i:]
		end := i + 1
		switch c := source[i]; {
		case jsx && c == '{':
			open = append(open, '{')
		case jsx && c == '}':
			if !inside('{') {
				return nil, false
			}
			open = open[:len(open)-1]
		case jsx && c == '<' && startsRegexp(last, word) && jsxTag.MatchString(rest) && !typeParameter.MatchString(rest):
			open = append(open, '<')
		case lang == "rb" && c == '#' && !isSpace(before(source, i)):
			return nil, false // most likely a comment, but Ruby has other uses for the sign
		case hash && c == '#', !hash && strings.HasPrefix(rest, "//"):
			if end = strings.IndexByte(rest, '\n'); end < 0 {
				end = len(rest)
			}
			end += i
			if !keptComments.MatchString(rest) {
				mark(i, end, comment)
			} else {
				mark(i, end, text)
			}
			i = end
			continue
		case !hash && strings.HasPrefix(rest, "/*"):
			if end = commentEnd(source, i, lang == "rs"); end < 0 {
				return nil, false
			}
			if !keptComments.MatchString(rest) {
				mark(i, end, comment)
			}
			i = end
			continue
		case lang == "py" && (strings.HasPrefix(rest, `"""`) || strings.HasPrefix(rest, "'''")),
			lang == "java" && strings.HasPrefix(rest, `"""`):
			end = ending(i, rest[:3], true)
		case lang == "rs" && c == 'r' && rustRaw.MatchString(rest) && (!isWord(before(source, i)) || rustPrefix.MatchString(source[max(0, i-2):i])):
			open := rustRaw.FindString(rest)
			if stop := strings.Index(rest[len(open):], `"`+strings.Repeat("#", strings.Count(open, "#"))); stop >= 0 {
				end = i + len(open) + stop + len(open) - 1
			} else {
				end = -1
			}
		case lang == "rs" && c == '\'':
			// 'a is a lifetime unless a quote closes it.
			if m := rustChar.FindString(rest); m != "" {
				end = i + len(m)
			}
		case c == '"' || c == '\'':
			end = ending(i, string(c), lang == "rs" || lang == "rb")
		case c == '`' && (js || lang == "rb"):
			if end = template(source, i+1); lang == "rb" {
				end = closing(source, i+1, "`", true)
			}
		case c == '`' && lang == "go":
			// A backslash means nothing here.
			if end = strings.IndexByte(rest[1:], '`'); end >= 0 {
				end += i + 2
			}
		case c == '/' && lang == "rb":
			if startsRegexp(last, word) || rubyWord.MatchString(word) {
				end = regexpEnd(source, i+1)
			} else if len(rest) > 1 && isSpace(before(source, i)) && !isSpace(rest[1]) {
				return nil, false // a division, or the argument of a method
			}
		case c == '/' && js && startsRegexp(last, word):
			end = regexpEnd(source, i+1)
			if end < 0 {
				end = i + 1 // a division after all, or the end of a JSX tag
				break
			}
			mark(i, end, text)
		case c == '/' && js && last == ')':
			// A division, unless the parenthesis belongs to an if. That matters for what has a
			// quote or a comment sign in it.
			if stop := regexpEnd(source, i+1); stop > 0 && quoteOrComment.MatchString(source[i+1:stop-1]) {
				return nil, false
			}
		}
		if end < 0 {
			return nil, false
		}
		if end > i+1 {
			mark(i, end, text)
		}
		if c := source[end-1]; c != ' ' && c != '\t' {
			if !isWord(c) || end > i+1 {
				word = ""
			} else if isWord(before(source, i)) {
				word += string(c)
			} else {
				word = string(c)
			}
			if c != '\n' || last == '\n' {
				last = c
			}
		}
		i = end
	}
	return kinds, len(open) == 0
}

var quoteOrComment = regexp.MustCompile("[\"'`]|/[/*]")

var (
	jsxTag        = regexp.MustCompile(`^<[A-Za-z_$>]`)
	typeParameter = regexp.MustCompile(`^<\s*(?:const\s+)?\w+\s*(?:,|=|extends\b)`)
)

// jsxStep reads what is at i in a JSX tag or in the content of an element, and returns the index
// after it. It stays at i for a comment in a tag.
func jsxStep(s string, i int, open *[]byte, mark func(from, to int, k kind)) (next int, ok bool) {
	top := len(*open) - 1
	if (*open)[top] == '>' {
		n := strings.IndexAny(s[i:], "<{")
		if n < 0 {
			return 0, false
		}
		mark(i, i+n, text)
		i += n
		if strings.HasPrefix(s[i:], "</") {
			*open = (*open)[:top]
			n = strings.IndexByte(s[i:], '>')
			return i + n + 1, n >= 0
		}
		*open = append(*open, s[i])
		return i + 1, true
	}
	switch c := s[i]; {
	case c == '"' || c == '\'':
		n := strings.IndexByte(s[i+1:], c)
		if n < 0 {
			return 0, false
		}
		mark(i, i+n+2, text)
		return i + n + 2, true
	case c == '{':
		*open = append(*open, '{')
	case c == '>':
		(*open)[top] = '>'
	case strings.HasPrefix(s[i:], "/>"):
		*open = (*open)[:top]
		return i + 2, true
	case strings.HasPrefix(s[i:], "//"), strings.HasPrefix(s[i:], "/*"):
		return i, true
	case c == '<':
		return 0, false // a type argument
	}
	return i + 1, true
}

// commentEnd returns the index after the comment that starts at i, or -1.
func commentEnd(s string, i int, nested bool) int {
	for depth := 0; i < len(s); i++ {
		switch {
		case strings.HasPrefix(s[i:], "/*") && (nested || depth == 0):
			depth++
			i++
		case strings.HasPrefix(s[i:], "*/"):
			if depth--; depth == 0 {
				return i + 2
			}
			i++
		}
	}
	return -1
}

var (
	rubyWord   = regexp.MustCompile(`^(?:if|elsif|unless|while|until|when|and|or|not|then)$`)
	rustPrefix = regexp.MustCompile(`(?:^|\W)[bc]$`)
	rustRaw    = regexp.MustCompile(`^r#*"`)
	rustChar   = regexp.MustCompile(`^'(?:\\(?:u\{[^}]*\}|x..|.)|[^\\'])'`)
)

func before(s string, i int) byte {
	if i == 0 {
		return '\n'
	}
	return s[i-1]
}

func isSpace(c byte) bool { return c == ' ' || c == '\t' || c == '\n' }

func isWord(c byte) bool {
	return c == '_' || c == '$' || c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= 0x80
}

// closing returns the index after the quote that closes a string, or -1. Only some strings may
// go over several lines.
func closing(s string, i int, quote string, long bool) int {
	for ; i < len(s); i++ {
		switch {
		case s[i] == '\\':
			i++
		case strings.HasPrefix(s[i:], quote):
			return i + len(quote)
		case s[i] == '\n' && !long:
			return -1
		}
	}
	return -1
}

// formatPrefix matches what stands in front of a Python string with code in braces.
var formatPrefix = regexp.MustCompile(`(?i)(?:^|\W)(?:[ft]r?|r[ft])$`)

// formatted is closing for a string with code in braces, such as f"{a}". That code may hold strings
// with the same quotes. It is -1 when the end depends on how these are read.
func formatted(s string, i int, quote string, long bool) int {
	end := closing(s, i, quote, long)
	for depth := 0; end > 0 && i < len(s); {
		switch {
		case depth == 0 && (s[i] == '\\' || strings.HasPrefix(s[i:], "{{") || strings.HasPrefix(s[i:], "}}")):
			i += 2
		case depth == 0 && strings.HasPrefix(s[i:], quote):
			if i+len(quote) == end {
				return end
			}
			return -1
		case depth > 0 && (s[i] == '"' || s[i] == '\''):
			inner := s[i : i+1]
			if strings.HasPrefix(s[i:], strings.Repeat(inner, 3)) {
				inner = strings.Repeat(inner, 3)
			}
			if i = closing(s, i+len(inner), inner, len(inner) == 3); i < 0 {
				return -1
			}
		case s[i] == '{':
			depth++
			i++
		case s[i] == '}':
			depth--
			i++
		default:
			i++
		}
	}
	return -1
}

// template returns the index after a JavaScript template, which may hold code with more
// templates in ${ }.
func template(s string, i int) int {
	for i < len(s) {
		switch {
		case s[i] == '\\':
			i += 2
		case s[i] == '`':
			return i + 1
		case strings.HasPrefix(s[i:], "${"):
			for depth := 0; ; {
				if i >= len(s) {
					return -1
				}
				switch s[i] {
				case '{':
					depth++
				case '}':
					depth--
				case '"', '\'':
					if i = closing(s, i+1, s[i:i+1], false); i < 0 {
						return -1
					}
					continue
				case '`':
					if i = template(s, i+1); i < 0 {
						return -1
					}
					continue
				}
				i++
				if depth == 0 && s[i-1] == '}' {
					break
				}
			}
		default:
			i++
		}
	}
	return -1
}

// startsRegexp reports whether a slash after this character or word starts a regular expression
// and doesn't divide.
func startsRegexp(last byte, word string) bool {
	switch word {
	case "return", "typeof", "case", "in", "of", "do", "else", "void", "delete", "throw", "yield", "await", "default":
		return true
	}
	return strings.IndexByte("(,=:[!&|?{};+-*%~^>\n", last) >= 0
}

func regexpEnd(s string, i int) int {
	for class := false; i < len(s) && s[i] != '\n'; i++ {
		switch {
		case s[i] == '\\':
			i++
		case s[i] == '[':
			class = true
		case s[i] == ']':
			class = false
		case s[i] == '/' && !class:
			return i + 1
		}
	}
	return -1
}

// withoutComments removes the comments, and the lines that have nothing else in them. Several
// blank lines in a row become one, except in strings.
func withoutComments(source string, kinds []kind) (string, []kind) {
	var out strings.Builder
	var left []kind
	blank := false
	for start := 0; start < len(source); {
		end := strings.IndexByte(source[start:], '\n')
		if end < 0 {
			end = len(source)
		} else {
			end += start + 1
		}
		var line []byte
		var lineKinds []kind
		removed := false
		for i := start; i < end; i++ {
			if kinds[i] != comment {
				line, lineKinds = append(line, source[i]), append(lineKinds, kinds[i])
				continue
			}
			removed = true
			if source[i] == '\n' {
				continue
			}
			// A comment may be all that keeps two words apart.
			if i+1 < end && kinds[i+1] != comment && len(line) > 0 && isWord(line[len(line)-1]) && isWord(source[i+1]) {
				line, lineKinds = append(line, ' '), append(lineKinds, code)
			}
		}
		start = end
		inText := len(lineKinds) > 0 && lineKinds[0] == text
		empty := len(strings.TrimSpace(string(line))) == 0
		if empty && !inText {
			if removed || blank {
				continue
			}
			blank = true
		} else {
			blank = false
			if removed {
				newline := source[end-1] == '\n' // it may be part of the comment
				line = []byte(strings.TrimRight(string(line), " \t\n"))
				lineKinds = lineKinds[:len(line)]
				if newline {
					line, lineKinds = append(line, '\n'), append(lineKinds, code)
				}
			}
		}
		out.Write(line)
		left = append(left, lineKinds...)
	}
	return out.String(), left
}

var (
	notFunction = regexp.MustCompile(`^(?:[\w:]+\s+)*?(?:if|else|for|while|switch|catch|do|try|finally|match|select|class|struct|interface|enum|trait|impl|namespace|mod|module|union|loop|unsafe|import|export \{)\b|\brecord\s+\w+\s*(?:<[^>]*>)?\s*\(`)
	functionRe  = regexp.MustCompile(`\b(?:function|fn)\b`)
	isFunction  = regexp.MustCompile(`=>\s*$|\)\s*(?:const|noexcept|override|final|throws\s+[\w.,\s]+|:\s*[^={}]+|->\s*[^={}]+|\s)*$`)
	defStart    = regexp.MustCompile(`^([ \t]*)(?:async +)?def `)
)

const folded = "..."

// foldBodies replaces the bodies of functions that are longer than two lines by "...".
func foldBodies(source string, kinds []kind, lang string) string {
	if lang == "py" || lang == "rb" {
		return foldDefs(source, kinds, lang)
	}
	var out strings.Builder
	from := 0 // the start of the statement in front of a brace
	for i := 0; i < len(source); i++ {
		c := source[i]
		out.WriteByte(c)
		if kinds[i] != code {
			continue
		}
		switch c {
		case ';', '}':
			from = i + 1
		case '{':
			end := matching(source, kinds, i)
			if end > 0 && !strings.Contains(source[i:end], "\n") {
				// Part of a type or a value, like interface{}, unless the statement ends here.
				out.WriteString(source[i+1 : end+1])
				if i = end; end+1 == len(source) || source[end+1] == '\n' {
					from = end + 1
				}
				continue
			}
			head := strings.TrimSpace(source[from:i])
			from = i + 1
			if end < 0 || !opensFunction(head, lang) || strings.Count(source[i:end], "\n") <= 3 {
				continue
			}
			out.WriteString(" " + folded + " }")
			i = end
			from = i + 1
		}
	}
	return out.String()
}

// opensFunction reports whether the brace after head starts the body of a function.
func opensFunction(head, lang string) bool {
	// The last line of head that starts outside of parentheses, since the statement in front may
	// have ended without a semicolon.
	from := len(head)
	for depth := 0; from > 0 && (head[from-1] != '\n' || depth > 0); from-- {
		switch head[from-1] {
		case ')':
			depth++
		case '(':
			depth--
		}
	}
	line := head[from:]
	closed := func(s string) bool { return strings.Count(s, "(") == strings.Count(s, ")") }
	if lang == "go" {
		return strings.HasPrefix(line, "func") && closed(line)
	}
	if notFunction.MatchString(head) || notFunction.MatchString(line) || strings.HasSuffix(head, ":") {
		return false
	}
	if at := functionRe.FindAllStringIndex(head, -1); at != nil {
		return closed(head[at[len(at)-1][1]:]) // or the brace belongs to a parameter
	}
	return isFunction.MatchString(head)
}

func matching(source string, kinds []kind, i int) int {
	depth := 0
	for ; i < len(source); i++ {
		if kinds[i] != code {
			continue
		}
		switch source[i] {
		case '{':
			depth++
		case '}':
			if depth--; depth == 0 {
				return i
			}
		}
	}
	return -1
}

// foldDefs is foldBodies for a language where the indent, or an end with the same indent, says
// where a function stops.
func foldDefs(source string, kinds []kind, lang string) string {
	type line struct {
		text   string
		inText bool // it starts inside a string
		depth  int  // brackets that are still open at its end
	}
	var rows []line
	depth := 0
	for at := 0; at < len(source); {
		end := strings.IndexByte(source[at:], '\n')
		if end < 0 {
			end = len(source)
		} else {
			end += at
		}
		for i := at; i < end; i++ {
			if kinds[i] == code && strings.IndexByte("([{", source[i]) >= 0 {
				depth++
			} else if kinds[i] == code && strings.IndexByte(")]}", source[i]) >= 0 {
				depth--
			}
		}
		rows = append(rows, line{source[at:end], at > 0 && at < len(source) && kinds[at-1] == text, depth})
		at = end + 1
	}
	var out []string
	for i := 0; i < len(rows); i++ {
		out = append(out, rows[i].text)
		m := defStart.FindStringSubmatch(rows[i].text)
		if m == nil || rows[i].inText {
			continue
		}
		for i+1 < len(rows) && rows[i].depth > 0 { // the parameters go on
			i++
			out = append(out, rows[i].text)
		}
		start, end := i+1, i+1
		for end < len(rows) {
			text := rows[end].text
			trimmed := strings.TrimLeft(text, " \t")
			if !rows[end].inText && trimmed != "" && len(text)-len(trimmed) <= len(m[1]) {
				break
			}
			end++
		}
		for end > start && strings.TrimSpace(rows[end-1].text) == "" {
			end--
		}
		if end-start > 2 {
			first := rows[start].text
			out = append(out, first[:len(first)-len(strings.TrimLeft(first, " \t"))]+folded)
			i = end - 1
		}
	}
	return strings.Join(out, "\n") + strings.Repeat("\n", len(source)-len(strings.TrimRight(source, "\n")))
}
