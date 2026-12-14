package devtool

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// choices are the app's Config.Choices as its last dev run wrote them:
// function, argument (from 1), the strings it takes.
func (s *lsp) choices() map[string]map[string][]string {
	if s.root == "" {
		s.root = moduleOf(".")
	}
	b, err := os.ReadFile(filepath.Join(s.root, ".live", "choices.json"))
	if err != nil {
		return nil
	}
	var out map[string]map[string][]string
	json.Unmarshal(b, &out)
	return out
}

// choiceCompletion completes a string argument of a function the app
// gives choices for: {{ icon("del…") }} or {{icon "del…"}}.
func (s *lsp) choiceCompletion(text string, off int) ([]map[string]any, bool) {
	a, ok := actionAround(text, off)
	if !ok {
		return nil, false
	}
	fn, arg, from, to, ok := stringArg(text, a.at, a.to, off)
	if !ok {
		return nil, false
	}
	list := s.choices()[fn][strconv.Itoa(arg)]
	if list == nil {
		return nil, false
	}
	r := rng{offsetPos(text, from), offsetPos(text, to)}
	items := []map[string]any{}
	for i, c := range list {
		items = append(items, map[string]any{
			"label": c, "kind": 12, "detail": fn + " argument " + strconv.Itoa(arg),
			"sortText": strconv.Itoa(100000 + i), "filterText": c,
			"textEdit": map[string]any{"range": r, "newText": c},
		})
	}
	return items, true
}

// stringArg finds the string literal off is in, within an action's
// [at, to), and the call it is an argument of: its function, the
// argument's place from 1, and the string's content span.
func stringArg(text string, at, to, off int) (fn string, arg, from, end int, ok bool) {
	type group struct {
		open   int // the '(' or the action's start
		words  []int
		commas int
		goCall bool
	}
	stack := []group{{open: at}}
	quoteAt := -1
	var quote byte
	inWord := false
	for i := at; i < off; i++ {
		c := text[i]
		top := &stack[len(stack)-1]
		if quote != 0 {
			if c == quote && (quote == '`' || text[i-1] != '\\') {
				quote, quoteAt = 0, -1
			}
			continue
		}
		switch {
		case c == '"' || c == '`':
			quote, quoteAt = c, i
			top.words = append(top.words, i)
			inWord = false
		case c == '(':
			// A call in Go syntax: name( with no space before it.
			goCall := i > at && (isIdentByte(text[i-1]))
			stack = append(stack, group{open: i, goCall: goCall})
			inWord = false
		case c == ')':
			if len(stack) > 1 {
				stack = stack[:len(stack)-1]
			}
			inWord = true
		case c == ',':
			top.commas++
			inWord = false
		case c == '|':
			top.words = nil
			inWord = false
		case c == ' ' || c == '\t' || c == '\n':
			inWord = false
		default:
			if !inWord {
				top.words = append(top.words, i)
				inWord = true
			}
		}
	}
	if quote == 0 || quoteAt < 0 {
		return "", 0, 0, 0, false
	}
	end = off
	for end < to && text[end] != quote && text[end] != '\n' {
		end++
	}
	top := stack[len(stack)-1]
	if top.goCall {
		j := top.open
		for j > at && isIdentByte(text[j-1]) {
			j--
		}
		return text[j:top.open], top.commas + 1, quoteAt + 1, end, true
	}
	// The template language: the function is the group's first word.
	if len(top.words) < 2 {
		return "", 0, 0, 0, false
	}
	w := top.words[0]
	k := w
	for k < len(text) && isIdentByte(text[k]) {
		k++
	}
	name := text[w:k]
	if name == "" || strings.ContainsAny(text[w:w+1], ".$") {
		return "", 0, 0, 0, false
	}
	return name, len(top.words) - 1, quoteAt + 1, end, true
}
