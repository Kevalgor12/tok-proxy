package hook

import "strings"

// word is one shell word: text with its quotes and escapes removed, raw as written.
type word struct {
	text, raw string
	glob      bool // has an unquoted * ? [ or ], which the shell may expand to file names
	tilde     bool // starts with an unquoted ~, the home folder
}

// part is one simple command of a command line: the text between &&, ||, ;, and |.
type part struct {
	words []word
	// simple is false when the part holds anything whose effect can't be read from its
	// words: an expansion or substitution, a subshell or brace group, a background job, a
	// comment, a second line, a carriage return, a word starting with =, or a redirect other
	// than to /dev/null or between stdout and stderr.
	simple bool
}

// text is the part as written, without its redirects and with single spaces between words.
func (p part) text() string {
	raws := make([]string, len(p.words))
	for i, w := range p.words {
		raws[i] = w.raw
	}
	return strings.Join(raws, " ")
}

// parseParts splits a command line into its simple commands. ok is false for unbalanced
// quotes.
func parseParts(cmd string) (parts []part, ok bool) {
	empty := part{simple: !strings.Contains(cmd, "\r")} // Git Bash drops one even inside quotes
	cur := empty
	var text, raw strings.Builder
	inWord, glob, tilde := false, false, false
	add := func(t, r string) {
		text.WriteString(t)
		raw.WriteString(r)
		inWord = true
	}
	dropWord := func() {
		text.Reset()
		raw.Reset()
		inWord, glob, tilde = false, false, false
	}
	endWord := func() {
		if inWord {
			cur.words = append(cur.words, word{text: text.String(), raw: raw.String(), glob: glob, tilde: tilde})
		}
		dropWord()
	}
	endPart := func() {
		endWord()
		parts = append(parts, cur)
		cur = empty
	}

	for i := 0; i < len(cmd); i++ {
		c := cmd[i]
		var next byte
		if i+1 < len(cmd) {
			next = cmd[i+1]
		}
		switch {
		case c == ' ' || c == '\t':
			endWord()
		case c == '\n' || c == '\r':
			cur.simple = false
			endWord()
		case c == '\'':
			j := strings.IndexByte(cmd[i+1:], '\'')
			if j < 0 {
				return nil, false
			}
			add(cmd[i+1:i+1+j], cmd[i:i+2+j])
			i += j + 1
		case c == '"':
			var t strings.Builder
			j := i + 1
			for ; j < len(cmd) && cmd[j] != '"'; j++ {
				switch {
				case cmd[j] == '\\' && j+1 < len(cmd) && strings.IndexByte("$`\"\\\n", cmd[j+1]) >= 0:
					if cmd[j+1] == '\n' {
						cur.simple = false
					}
					j++
					t.WriteByte(cmd[j])
				case cmd[j] == '$' || cmd[j] == '`':
					cur.simple = false
					t.WriteByte(cmd[j])
				default:
					t.WriteByte(cmd[j])
				}
			}
			if j >= len(cmd) {
				return nil, false
			}
			add(t.String(), cmd[i:j+1])
			i = j
		case c == '\\':
			if next == 0 || next == '\n' || next == '\r' {
				cur.simple = false
			}
			if next == 0 {
				add(`\`, `\`)
				continue
			}
			add(cmd[i+1:i+2], cmd[i:i+2])
			i++
		case (c == '&' && next == '&') || (c == '|' && next == '|'):
			endPart()
			i++
		case c == '|' || c == ';':
			if c == '|' && next == '&' {
				cur.simple = false
				i++
			}
			endPart()
		case c == '&' && next == '>':
			endWord()
			if n := redirectLen(cmd[i+1:]); n > 0 && cmd[i+2] != '&' {
				i += n
			} else {
				cur.simple = false
			}
		case c == '>' || c == '<':
			fd := raw.String()
			n := 0
			if !inWord || fd == "1" || fd == "2" {
				n = redirectLen(cmd[i:])
			}
			if n == 0 {
				cur.simple = false
				add(cmd[i:i+1], cmd[i:i+1])
				continue
			}
			dropWord() // the 1 or 2 that named the stream
			i += n - 1
		case c == '&':
			cur.simple = false // a background job
			endPart()
		case strings.IndexByte("$`(){}", c) >= 0, (c == '#' || c == '=') && !inWord:
			cur.simple = false // zsh turns =ls into the path of ls
			add(cmd[i:i+1], cmd[i:i+1])
		default:
			if strings.IndexByte("*?[]", c) >= 0 {
				glob = true
			}
			if c == '~' && !inWord {
				tilde = true
			}
			add(cmd[i:i+1], cmd[i:i+1])
		}
	}
	endPart()
	return parts, true
}

// redirectLen returns the length of a harmless redirect at the start of s: to or from
// /dev/null, or >&1 and >&2. It returns 0 for any other redirect.
func redirectLen(s string) int {
	if len(s) >= 3 && s[0] == '>' && s[1] == '&' && (s[2] == '1' || s[2] == '2') && (len(s) == 3 || endsWord(s[3])) {
		return 3
	}
	n := 1
	if strings.HasPrefix(s, ">>") {
		n = 2
	}
	rest := strings.TrimLeft(s[n:], " \t")
	n += len(s[n:]) - len(rest)
	if strings.HasPrefix(rest, "/dev/null") && (len(rest) == 9 || endsWord(rest[9])) {
		return n + 9
	}
	return 0
}

// endsWord reports whether c ends a shell word.
func endsWord(c byte) bool { return strings.IndexByte(" \t\n\r;&|()<>", c) >= 0 }
