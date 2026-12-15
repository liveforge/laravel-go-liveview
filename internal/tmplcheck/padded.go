// Package tmplcheck holds template checks the engine and the editor share.
package tmplcheck

import (
	"strconv"
	"strings"
)

// Padded is a string literal compared with a space at its start or end:
// "{{ eq .Layout " grid" }}" can never be true. An HTML formatter that
// wraps or re-spaces template actions leaves these behind.
type Padded struct {
	At, To int    // the literal's offsets, quotes included
	Text   string // its value
}

// Message says what is wrong with p.
func (p Padded) Message() string {
	return "the string " + strconv.Quote(p.Text) + " is compared with a space at its edge, so it never matches " +
		strconv.Quote(strings.TrimSpace(p.Text)) + ": did a formatter add it?"
}

// PaddedStrings finds the padded strings of src's actions that are
// compared: an operand of == or !=, or an argument of eq, ne or or.
func PaddedStrings(src string) []Padded {
	var out []Padded
	for i := 0; i < len(src); i++ {
		if !strings.HasPrefix(src[i:], "{{") {
			continue
		}
		end := strings.Index(src[i:], "}}")
		if end < 0 {
			break
		}
		out = append(out, inAction(src, i+2, i+end)...)
		i += end + 1
	}
	return out
}

func inAction(src string, from, to int) []Padded {
	var out []Padded
	for j := from; j < to; j++ {
		c := src[j]
		if c == '`' {
			if k := strings.IndexByte(src[j+1:to], '`'); k >= 0 {
				j += k + 1
			}
			continue
		}
		if c != '"' {
			continue
		}
		k := j + 1
		for k < to && src[k] != '"' {
			if src[k] == '\\' {
				k++
			}
			k++
		}
		if k >= to {
			return out
		}
		lit := src[j : k+1]
		val, err := strconv.Unquote(lit)
		if err == nil && val != strings.TrimSpace(val) && strings.TrimSpace(val) != "" && compared(src, from, j, k+1, to) {
			out = append(out, Padded{At: j, To: k + 1, Text: val})
		}
		j = k
	}
	return out
}

// compared reports whether the literal at [at, end) is compared.
func compared(src string, from, at, end, to int) bool {
	before := strings.TrimRight(src[from:at], " \t\r\n")
	after := strings.TrimLeft(src[end:to], " \t\r\n")
	if strings.HasSuffix(before, "==") || strings.HasSuffix(before, "!=") ||
		strings.HasPrefix(after, "==") || strings.HasPrefix(after, "!=") {
		return true
	}
	switch head(src[from:at]) {
	case "eq", "ne", "or":
		return true
	}
	return false
}

// head is the function the innermost open command calls: the first word
// after the last unclosed ( or the action's start, or the word just
// before that ( in Go syntax (eq(a, " b")).
func head(s string) string {
	depth := 0
	for i := len(s) - 1; i >= 0; i-- {
		switch s[i] {
		case ')':
			depth++
		case '(':
			if depth > 0 {
				depth--
				continue
			}
			if w := lastWord(s[:i]); w != "" {
				return w // Go syntax: or(a, " b")
			}
			return firstWord(s[i+1:])
		case '|':
			if depth == 0 {
				return firstWord(s[i+1:])
			}
		}
	}
	w := firstWord(s)
	if w == "if" || w == "with" || w == "else" {
		rest := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(s), w))
		if w == "else" {
			rest = strings.TrimSpace(strings.TrimPrefix(rest, "if"))
		}
		return firstWord(rest)
	}
	return w
}

func firstWord(s string) string {
	s = strings.TrimLeft(s, " \t\r\n-")
	n := 0
	for n < len(s) && isWord(s[n]) {
		n++
	}
	return s[:n]
}

func lastWord(s string) string {
	n := len(s)
	for n > 0 && isWord(s[n-1]) {
		n--
	}
	return s[n:]
}

func isWord(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_'
}
