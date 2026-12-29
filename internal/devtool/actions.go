package devtool

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"unicode"
)

// Code actions in a template:
//   - on a handler the owner doesn't have: create it on the struct;
//   - on an attribute of a component tag that isn't a prop: add the
//     field to the component's struct.
//
// Rename on a handler name renames the Go method and its calls in the
// template together.

type codeActionParams struct {
	TextDocument struct {
		URI string `json:"uri"`
	} `json:"textDocument"`
	Range rng `json:"range"`
}

func (s *lsp) codeActions(p codeActionParams) []map[string]any {
	uri := p.TextDocument.URI
	text := s.docs[uri]
	off := posOffset(text, p.Range.Start)
	out := []map[string]any{}
	if t := s.ownerOf(uri); t != nil && t.File != "" {
		for _, tag := range scanAllTags(text) {
			for _, a := range tag.attrs {
				if !isEventAttr(a.name) || a.valAt < 0 || off < a.valAt || off > a.valTo {
					continue
				}
				for _, c := range calls(text, a) {
					name := text[c[0]:c[1]]
					if off < c[0] || off > c[1]+len(callArgs(text, c[1])) || t.Methods[name] != nil || reserved[name] {
						continue
					}
					if edit, ok := newHandlerEdit(t, name, callArgs(text, c[1]), a.name); ok {
						out = append(out, map[string]any{"title": fmt.Sprintf("Create handler %s on %s", name, t.Name), "kind": "quickfix", "isPreferred": true, "edit": edit})
					}
				}
			}
		}
	}
	comps := s.componentsFor(text)
	for _, tag := range scanTags(text) {
		c := comps[tag.component()]
		if c == nil || c.File == "" || !inRoot(s.root, c.File) || off < tag.start || off > tag.end {
			continue
		}
		props := map[string]bool{}
		for _, pr := range c.Props {
			props[pr.Name] = true
		}
		for _, a := range tag.attrs {
			prop := a.prop()
			if off < a.nameAt || off > a.nameTo || props[prop] || isEventAttr(a.name) || strings.Contains(prop, ":") || plainAttr[prop] || strings.HasPrefix(prop, "data-") || strings.HasPrefix(prop, "aria-") {
				continue
			}
			typ := "string"
			if strings.HasPrefix(a.name, ":") {
				typ = "any"
			}
			if edit, ok := newFieldEdit(c, pascal(prop), typ); ok {
				out = append(out, map[string]any{"title": fmt.Sprintf("Add field %s %s to %s", pascal(prop), typ, c.Name), "kind": "quickfix", "edit": edit})
			}
		}
	}
	return out
}

// plainAttr are attributes that fall through to a component's root
// element; they don't want a field.
var plainAttr = map[string]bool{"class": true, "id": true, "style": true, "key": true, "hidden": true, "role": true, "tabindex": true, "async": true, "delay": true}

// callArgs is the "(…)" after a handler name, or "".
func callArgs(text string, at int) string {
	if at >= len(text) || text[at] != '(' {
		return ""
	}
	depth := 0
	for i := at; i < len(text); i++ {
		switch text[i] {
		case '(':
			depth++
		case ')':
			depth--
			if depth == 0 {
				return text[at : i+1]
			}
		case '"', '\n':
			return ""
		}
	}
	return ""
}

// newHandlerEdit adds func (x *T) name(ctx context.Context, …) error to
// the end of T's file, and imports context if the file doesn't.
func newHandlerEdit(t *typeInfo, name, args, attr string) (map[string]any, bool) {
	src, err := os.ReadFile(t.File)
	if err != nil {
		return nil, false
	}
	text := string(src)
	params := []string{"ctx context.Context"}
	used := map[string]bool{"ctx": true}
	if inner := strings.TrimSuffix(strings.TrimPrefix(args, "("), ")"); strings.TrimSpace(inner) != "" {
		for _, a := range splitArgs(inner) {
			params = append(params, paramFor(strings.TrimSpace(a), used))
		}
	}
	recv := strings.ToLower(t.Name[:1])
	fn := fmt.Sprintf("\n// %s runs on %s=%q.\nfunc (%s *%s) %s(%s) error {\n\treturn nil\n}\n", name, attr, name+args, recv, t.Name, name, strings.Join(params, ", "))
	end := offsetPos(text, len(text))
	edits := []map[string]any{{"range": rng{end, end}, "newText": fn}}
	if !strings.Contains(text, `"context"`) {
		at := 0
		if i := strings.Index(text, "\npackage "); i >= 0 || strings.HasPrefix(text, "package ") {
			at = i + 1
			if strings.HasPrefix(text, "package ") {
				at = 0
			}
			if nl := strings.IndexByte(text[at:], '\n'); nl >= 0 {
				at += nl + 1
			}
		}
		pos := offsetPos(text, at)
		edits = append([]map[string]any{{"range": rng{pos, pos}, "newText": "\nimport \"context\"\n"}}, edits...)
	}
	return map[string]any{"changes": map[string]any{pathURI(t.File): edits}}, true
}

// splitArgs splits a call's arguments at its top-level commas.
func splitArgs(s string) []string {
	var out []string
	depth, start := 0, 0
	var quote byte
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case quote != 0:
			if c == quote {
				quote = 0
			}
		case c == '\'' || c == '"':
			quote = c
		case c == '(':
			depth++
		case c == ')':
			depth--
		case c == ',' && depth == 0:
			out = append(out, s[start:i])
			start = i + 1
		}
	}
	return append(out, s[start:])
}

// paramFor names and types a parameter after the template expression
// that fills it: .ID is id any, 1 is n int, 'x' is s string.
func paramFor(expr string, used map[string]bool) string {
	name, typ := "v", "any"
	switch {
	case expr == "true" || expr == "false":
		name, typ = "on", "bool"
	case strings.HasPrefix(expr, "'") || strings.HasPrefix(expr, `"`):
		name, typ = "s", "string"
	case expr != "" && (unicode.IsDigit(rune(expr[0])) || expr[0] == '-'):
		name, typ = "n", "int"
		if strings.Contains(expr, ".") {
			typ = "float64"
		}
	case strings.HasPrefix(expr, ".") || strings.HasPrefix(expr, "$"):
		parts := strings.FieldsFunc(expr, func(r rune) bool { return r == '.' || r == '$' })
		if len(parts) > 0 {
			name = lowerFirst(parts[len(parts)-1])
		}
	}
	base := name
	for i := 2; used[name]; i++ {
		name = fmt.Sprintf("%s%d", base, i)
	}
	used[name] = true
	return name + " " + typ
}

// lowerFirst is ID as id, OrderID as orderID, Name as name.
func lowerFirst(s string) string {
	rs := []rune(s)
	i := 0
	for i < len(rs) && unicode.IsUpper(rs[i]) {
		i++
	}
	switch {
	case i == len(rs):
		return strings.ToLower(s)
	case i > 1:
		i-- // the last capital starts the next word
	}
	return strings.ToLower(string(rs[:i])) + string(rs[i:])
}

// newFieldEdit adds a field to the start of c's struct.
func newFieldEdit(c *compInfo, field, typ string) (map[string]any, bool) {
	src, err := os.ReadFile(c.File)
	if err != nil {
		return nil, false
	}
	text := string(src)
	lines := strings.SplitAfter(text, "\n")
	if c.Line < 1 || c.Line > len(lines) {
		return nil, false
	}
	off := 0
	for _, l := range lines[:c.Line-1] {
		off += len(l)
	}
	open := strings.Index(text[off:], "struct {")
	if open < 0 {
		return nil, false
	}
	nl := strings.IndexByte(text[off+open:], '\n')
	if nl < 0 {
		return nil, false
	}
	at := offsetPos(text, off+open+nl+1)
	return map[string]any{"changes": map[string]any{pathURI(c.File): []map[string]any{{"range": rng{at, at}, "newText": "\t" + field + " " + typ + "\n"}}}}, true
}

type renameParams struct {
	docPos
	NewName string `json:"newName"`
}

// rename renames a handler: its method in Go and its calls in the
// template.
func (s *lsp) rename(p renameParams) (any, error) {
	uri := p.TextDocument.URI
	text := s.docs[uri]
	off := posOffset(text, p.Position)
	t := s.ownerOf(uri)
	if t == nil {
		return nil, fmt.Errorf("live: only a handler in a template renames here")
	}
	if p.NewName == "" || !unicode.IsUpper(rune(p.NewName[0])) {
		return nil, fmt.Errorf("live: a handler is exported: start %q with a capital", p.NewName)
	}
	old := ""
	for _, tag := range scanAllTags(text) {
		for _, a := range tag.attrs {
			if !isEventAttr(a.name) || a.valAt < 0 {
				continue
			}
			for _, c := range calls(text, a) {
				if off >= c[0] && off <= c[1] {
					old = text[c[0]:c[1]]
				}
			}
		}
	}
	m := t.Methods[old]
	if old == "" || m == nil {
		return nil, fmt.Errorf("live: put the cursor on a handler the struct has")
	}
	var here []map[string]any
	for _, tag := range scanAllTags(text) {
		for _, a := range tag.attrs {
			if !isEventAttr(a.name) || a.valAt < 0 {
				continue
			}
			for _, c := range calls(text, a) {
				if text[c[0]:c[1]] == old {
					here = append(here, map[string]any{"range": rng{offsetPos(text, c[0]), offsetPos(text, c[1])}, "newText": p.NewName})
				}
			}
		}
	}
	decl := position{m.Line - 1, m.Col - 1}
	changes := map[string]any{
		uri:             here,
		pathURI(m.File): []map[string]any{{"range": rng{decl, position{decl.Line, decl.Character + len(old)}}, "newText": p.NewName}},
	}
	return map[string]any{"changes": changes}, nil
}

// inRoot reports whether path is in the module at root: a kit's file in
// the module cache isn't the app's to edit.
func inRoot(root, path string) bool {
	r, err := filepath.Rel(root, path)
	return err == nil && r != ".." && !strings.HasPrefix(r, ".."+string(filepath.Separator))
}
