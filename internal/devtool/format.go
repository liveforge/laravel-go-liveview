package devtool

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// Fmt formats the templates under each path (the module's root when
// none), in place, as gofmt formats Go: one style, no options. It
// prints the files it changed.
func Fmt(root string, paths []string) error {
	if len(paths) == 0 {
		paths = []string{root}
	}
	for _, p := range paths {
		err := filepath.WalkDir(p, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() {
				switch d.Name() {
				case "node_modules", ".git", "vendor", ".live", "dist":
					if path != p {
						return filepath.SkipDir
					}
				}
				return nil
			}
			if !strings.HasSuffix(path, ".html") {
				return nil
			}
			b, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			out := FormatTemplate(string(b))
			if out == string(b) {
				return nil
			}
			fmt.Println(path)
			return os.WriteFile(path, []byte(out), d.Type().Perm()|0o644)
		})
		if err != nil {
			return err
		}
	}
	return nil
}

var formatVoid = map[string]bool{"area": true, "base": true, "br": true, "col": true, "embed": true, "hr": true, "img": true, "input": true, "link": true, "meta": true, "source": true, "track": true, "wbr": true}

// lineState is what the formatter knows at the start of a line.
type lineState struct {
	depth   int    // elements and blocks open
	inTag   bool   // inside a start tag that spans lines
	tagName string // its name
	counted bool   // whether it opened an element (not a void one)
	raw     string // "pre", "textarea": kept as written; "script", "style": indented by braces
	rawBase int    // the depth of the raw element
	braces  int    // indent levels the open brackets of a script or style add
	stack   []bool // its open brackets: whether each added a level
}

// FormatTemplate re-indents a template: two spaces per open element
// and per {{if}}/{{range}}/{{with}}/{{define}}/{{block}}, script and
// style bodies by their braces; trailing spaces go, blank lines
// collapse to one, the file ends with one newline. Lines are never
// joined or split, and <pre> and <textarea> keep their text, so what
// the page shows doesn't change.
func FormatTemplate(src string) string {
	lines := strings.Split(strings.ReplaceAll(src, "\r\n", "\n"), "\n")
	var out []string
	st := lineState{}
	blank := false
	for _, ln := range lines {
		at := st
		st = advance(st, ln)
		if at.raw == "pre" || at.raw == "textarea" {
			out = append(out, strings.TrimRight(ln, " \t"))
			blank = false
			continue
		}
		t := strings.TrimSpace(ln)
		if t == "" {
			if !blank && len(out) > 0 {
				out = append(out, "")
			}
			blank = true
			continue
		}
		blank = false
		var indent int
		switch {
		case at.raw == "script" || at.raw == "style":
			indent = at.rawBase + 1 + at.braces
			if strings.HasPrefix(t, "</") {
				indent = at.rawBase
			} else if (t[0] == '}' || t[0] == ')' || t[0] == ']') && len(at.stack) > 0 && at.stack[len(at.stack)-1] {
				indent--
			}
		case at.inTag:
			indent = at.depth // one deeper than the tag: counted already
			if !at.counted {
				indent++
			}
		default:
			indent = at.depth - leadingClosers(t)
		}
		out = append(out, strings.Repeat("  ", max(indent, 0))+t)
	}
	for len(out) > 0 && out[len(out)-1] == "" {
		out = out[:len(out)-1]
	}
	return strings.Join(out, "\n") + "\n"
}

// leadingClosers counts the closing tags, {{end}}s and {{else}}s a line
// starts with: it is indented that much less.
func leadingClosers(t string) int {
	n := 0
	for {
		t = strings.TrimSpace(t)
		switch {
		case strings.HasPrefix(t, "</"):
			k := strings.IndexByte(t, '>')
			if k < 0 {
				return n
			}
			t = t[k+1:]
		case strings.HasPrefix(t, "{{"):
			word := actionWord(t)
			if word != "end" && word != "else" {
				return n
			}
			k := strings.Index(t, "}}")
			if k < 0 {
				return n
			}
			t = t[k+2:]
			if word == "else" {
				return n + 1
			}
		default:
			return n
		}
		n++
	}
}

func actionWord(s string) string {
	s = strings.TrimPrefix(s, "{{")
	s = strings.TrimLeft(strings.TrimPrefix(s, "-"), " \t")
	end := strings.IndexAny(s, " \t}-")
	if end < 0 {
		return s
	}
	return s[:end]
}

// advance reads a line and returns the state at the next one.
func advance(st lineState, ln string) (res lineState) {
	st.stack = append([]bool(nil), st.stack...)
	low := len(st.stack) // the brackets below stay from earlier lines
	defer func() {
		// Of the brackets this line leaves open, the innermost adds a
		// level: a line indents the next by one, however many it opens.
		if res.raw != "" && len(res.stack) > low {
			res.stack[len(res.stack)-1] = true
			res.braces++
		}
	}()
	for i := 0; i < len(ln); i++ {
		if st.raw != "" {
			closeTag := "</" + st.raw
			if strings.HasPrefix(strings.ToLower(ln[i:]), closeTag) {
				st.raw = ""
				st.depth = st.rawBase
				if k := strings.IndexByte(ln[i:], '>'); k >= 0 {
					i += k
				}
				continue
			}
			if st.raw == "script" || st.raw == "style" {
				switch c := ln[i]; c {
				case '{', '(', '[':
					st.stack = append(st.stack, false)
				case '}', ')', ']':
					if n := len(st.stack); n > 0 {
						if st.stack[n-1] {
							st.braces--
						}
						st.stack = st.stack[:n-1]
						low = min(low, len(st.stack))
					}
				case '"', '\'', '`':
					if k := strings.IndexByte(ln[i+1:], c); k >= 0 {
						i += k + 1
					}
				case '/':
					if strings.HasPrefix(ln[i:], "//") && st.raw == "script" {
						i = len(ln)
					}
				}
			}
			continue
		}
		if st.inTag {
			switch ln[i] {
			case '"', '\'':
				if k := strings.IndexByte(ln[i+1:], ln[i]); k >= 0 {
					i += k + 1
				}
			case '{':
				if strings.HasPrefix(ln[i:], "{{") {
					if k := strings.Index(ln[i:], "}}"); k >= 0 {
						i += k + 1
					}
				}
			case '>':
				st.inTag = false
				selfClose := i > 0 && ln[i-1] == '/'
				if selfClose && st.counted {
					st.depth-- // <x-card ... />
				}
				st = enterRaw(st, st.tagName, selfClose || !st.counted)
			}
			continue
		}
		switch {
		case strings.HasPrefix(ln[i:], "{{"):
			k := strings.Index(ln[i:], "}}")
			if k < 0 {
				return st
			}
			switch actionWord(ln[i:]) {
			case "if", "range", "for", "with", "define", "block":
				st.depth++
			case "end":
				st.depth--
			}
			i += k + 1
		case strings.HasPrefix(ln[i:], "<!--"):
			if k := strings.Index(ln[i:], "-->"); k >= 0 {
				i += k + 2
			} else {
				i = len(ln)
			}
		case strings.HasPrefix(ln[i:], "</"):
			st.depth--
			if k := strings.IndexByte(ln[i:], '>'); k >= 0 {
				i += k
			}
		case ln[i] == '<' && i+1 < len(ln) && (ln[i+1] >= 'a' && ln[i+1] <= 'z' || ln[i+1] >= 'A' && ln[i+1] <= 'Z'):
			j := i + 1
			for j < len(ln) && !strings.ContainsRune(" \t/>", rune(ln[j])) {
				j++
			}
			name := strings.ToLower(ln[i+1 : j])
			// Find the tag's end on this line.
			end, selfClose := -1, false
			for k := j; k < len(ln); k++ {
				c := ln[k]
				if c == '"' || c == '\'' {
					if e := strings.IndexByte(ln[k+1:], c); e >= 0 {
						k += e + 1
						continue
					}
					break
				}
				if strings.HasPrefix(ln[k:], "{{") {
					if e := strings.Index(ln[k:], "}}"); e >= 0 {
						k += e + 1
						continue
					}
				}
				if c == '>' {
					end, selfClose = k, k > 0 && ln[k-1] == '/'
					break
				}
			}
			counted := !formatVoid[name]
			if counted {
				st.depth++
			}
			if end < 0 {
				st.inTag, st.tagName, st.counted = true, name, counted
				return st
			}
			if selfClose && counted {
				st.depth--
			}
			i = end
			st = enterRaw(st, name, selfClose || !counted)
		}
	}
	return st
}

// enterRaw starts a <pre>, <textarea>, <script> or <style> body.
func enterRaw(st lineState, name string, closed bool) lineState {
	switch name {
	case "pre", "textarea", "script", "style":
		if !closed {
			st.raw, st.rawBase, st.braces, st.stack = name, st.depth-1, 0, nil
		}
	}
	return st
}

// format is textDocument/formatting: the document as live fmt writes
// it, one edit for the whole text, or none when it is formatted.
func (s *lsp) format(uri string) []map[string]any {
	text, ok := s.docs[uri]
	if !ok {
		return []map[string]any{}
	}
	out := FormatTemplate(text)
	if out == text {
		return []map[string]any{}
	}
	return []map[string]any{{"range": rng{position{0, 0}, offsetPos(text, len(text))}, "newText": out}}
}
