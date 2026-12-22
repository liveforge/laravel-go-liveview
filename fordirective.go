package live

import (
	"fmt"
	"reflect"
	"regexp"
	"strings"
)

// The :for directive repeats a tag, as Vue's v-for, with a Go range:
//
//	<li :for="i, row := range Rows" :key="row.ID">{{ i }}. {{ row.Name }}</li>
//	<template :for="_, g := range Groups"><dt>{{ g.Name }}</dt><dd>{{ g.Note }}</dd></template>
//	<slot:column :for="_, c := range Columns" :label="c.Label" as="r">{{ index r c.Key }}</slot:column>
//
// It is a loop when its value is one (k, v := range x, v := range x,
// range x); otherwise :for is the bound for attribute it always was, as
// <label :for="ID">. The variables are Go's: one is the index of a
// slice. It runs before translateGo, as a {{ for }} around the tag, so
// the variables are in scope as a {{ for }}'s are. A slot tag's loop is
// read by call, which makes each item a slot row.
//
// As in Vue 3, an :if on the same tag is read first, outside the loop:
// it can't read the loop's variables.

// forLoop matches a :for value that is a loop: its two variables and
// what it ranges over.
var forLoop = regexp.MustCompile(`^\s*(?:(\$?[A-Za-z_]\w*)\s*(?:,\s*(\$?[A-Za-z_]\w*)\s*)?:=\s*)?range\s+(\S[\s\S]*?)\s*$`)

// forAttr is a tag's :for loop, or nil when it has none.
func forAttr(t *tagToken) *tagAttr {
	for i, a := range t.attrs {
		if a.name == ":for" && a.hasValue && forLoop.MatchString(a.value) {
			return &t.attrs[i]
		}
	}
	return nil
}

// forAction is the loop as a template action: a {{ for }} with Go
// syntax's variables, a {{ range }} with the template language's ($i).
func forAction(v string) (open string, vars []string) {
	m := forLoop.FindStringSubmatch(v)
	k, val, x := m[1], m[2], singleQuoted(m[3])
	for _, n := range []string{k, val} {
		if n = strings.TrimPrefix(n, "$"); n != "" && n != "_" {
			vars = append(vars, n)
		}
	}
	decl := k
	if val != "" {
		decl += ", " + val
	}
	if strings.HasPrefix(k, "$") || strings.HasPrefix(val, "$") {
		if decl != "" {
			return "{{range " + decl + " := " + x + "}}", vars
		}
		return "{{range " + x + "}}", vars
	}
	if decl != "" {
		return "{{ for " + decl + " := range " + x + " }}", vars
	}
	return "{{ for range " + x + " }}", vars
}

// forDirectives rewrites src's :for loops into {{ for }} actions around
// their tags, keeping its line breaks.
func forDirectives(file, src string) (string, error) {
	if !strings.Contains(src, ":for") && !strings.Contains(src, "v-for") {
		return src, nil
	}
	return forsIn(file, src, src, 0)
}

func forsIn(file, whole, src string, offset int) (string, error) {
	var out strings.Builder
	raw := "" // inside a script or style
	for i := 0; i < len(src); {
		switch {
		case raw != "":
			end := strings.Index(strings.ToLower(src[i:]), "</"+raw)
			if end < 0 {
				out.WriteString(src[i:])
				return out.String(), nil
			}
			out.WriteString(src[i : i+end])
			i, raw = i+end, ""
			out.WriteByte(src[i])
			i++
		case strings.HasPrefix(src[i:], "{{"):
			k := actionEnd(src, i)
			if k < 0 {
				out.WriteString(src[i:])
				return out.String(), nil
			}
			out.WriteString(src[i:k])
			i = k
		case strings.HasPrefix(src[i:], "<!--"):
			k := strings.Index(src[i:], "-->")
			if k < 0 {
				out.WriteString(src[i:])
				return out.String(), nil
			}
			out.WriteString(src[i : i+k+3])
			i += k + 3
		case src[i] == '<' && i+1 < len(src) && isLetter(src[i+1]):
			t, err := readTag(src, i)
			if err != nil {
				out.WriteByte(src[i])
				i++
				continue
			}
			for _, a := range t.attrs {
				if a.name == "v-for" {
					return "", fmt.Errorf("%s:%d: <%s v-for>: write :for, as :for=\"_, row := range Rows\"", file, line(whole, offset+i), t.name)
				}
			}
			if l := strings.ToLower(t.name); l == "script" || l == "style" {
				out.WriteString(src[i:t.end])
				i, raw = t.end, l
				continue
			}
			fa := forAttr(t)
			if fa == nil {
				out.WriteString(src[i:t.end])
				i = t.end
				continue
			}
			s, next, err := forTag(file, whole, src, offset, i, t, *fa)
			if err != nil {
				return "", err
			}
			out.WriteString(s)
			i = next
		default:
			out.WriteByte(src[i])
			i++
		}
	}
	return out.String(), nil
}

// forTag rewrites the tag t at src[i], whose :for is fa.
func forTag(file, whole, src string, offset, i int, t *tagToken, fa tagAttr) (string, int, error) {
	ln := line(whole, offset+i)
	open, vars := forAction(fa.value)
	// An :if on the tag is read first, outside the loop (as Vue 3's).
	var cond *tagAttr
	for j, a := range t.attrs {
		if a.name == ":if" || a.name == ":else-if" || a.name == ":else" {
			cond = &t.attrs[j]
		}
	}
	if cond != nil {
		if isSlotTag(t.name) {
			return "", 0, fmt.Errorf("%s:%d: <%s>: a slot tag takes :for or %s, not both; to leave rows out, filter the list in Go", file, ln, t.name, cond.name)
		}
		for _, v := range vars {
			if regexp.MustCompile(`(?:^|[^\w.$])\$?` + regexp.QuoteMeta(v) + `\b`).MatchString(cond.value) {
				return "", 0, fmt.Errorf("%s:%d: <%s %s=%q>: it reads %s, which the :for declares, but %s is read first, outside the loop; to test each item, put the :for on a <template> around the tag", file, ln, t.name, cond.name, cond.value, v, cond.name)
			}
		}
	}
	// The tag without :for (and the :if, which goes on a <template>
	// around the loop), its lines kept as line breaks.
	cut := []tagAttr{fa}
	if cond != nil {
		cut = append(cut, *cond)
	}
	start := withoutAttrs(src, i, t, cut)
	tmpl := strings.EqualFold(t.name, "template")
	var body, end string
	after := t.end
	if !t.selfClosing && !voidElements[strings.ToLower(t.name)] {
		close, a, err := findClose(src, t.end, t.name)
		if err != nil {
			return "", 0, fmt.Errorf("%s:%d: <%s>: %v", file, ln, t.name, err)
		}
		inner, err := forsIn(file, whole, src[t.end:close], offset+t.end)
		if err != nil {
			return "", 0, err
		}
		body, end, after = inner, src[close:a], a
	}
	var s string
	if tmpl {
		// A <template> draws only its children.
		s = open + lineBreaks(start) + body + "{{ end }}"
	} else {
		s = open + start + body + end + "{{ end }}"
	}
	if cond != nil {
		wrap := "<template " + cond.name
		if cond.hasValue {
			q := `"`
			if strings.Contains(cond.value, `"`) {
				q = "'"
			}
			wrap += "=" + q + cond.value + q
		}
		s = wrap + ">" + s + "</template>"
	}
	return s, after, nil
}

// withoutAttrs is t's start tag at src[i] without the attributes cut,
// each with the spaces before it; their line breaks stay.
func withoutAttrs(src string, i int, t *tagToken, cut []tagAttr) string {
	var b strings.Builder
	from := i
	for _, a := range t.attrs {
		drop := false
		for _, c := range cut {
			drop = drop || c.at == a.at
		}
		if !drop {
			continue
		}
		at := a.at
		for at > from && isSpace(src[at-1]) {
			at--
		}
		b.WriteString(src[from:at])
		b.WriteString(strings.Repeat("\n", strings.Count(src[at:a.to], "\n")))
		from = a.to
	}
	b.WriteString(src[from:t.end])
	return b.String()
}

// translateTemplate readies a template file's text for the compiler:
// HTML comments out, :for loops, then Go syntax, then :if chains, the
// forms that post, and bound attributes.
func translateTemplate(file, src string, root reflect.Type, funcs map[string]bool, helpers map[string]importedHelper, strict bool) (string, error) {
	src, err := forDirectives(file, dropComments(src))
	if err == nil {
		src, err = translateGoWith(file, src, root, funcs, helpers, strict)
	}
	if err == nil {
		src, err = ifDirectives(file, src)
	}
	if err == nil {
		src, err = liveForms(file, src)
	}
	if err == nil {
		src, err = bindAttrs(file, src)
	}
	return src, err
}

// slotLoop is a {{range}} around one slot tag in a component's children.
type slotLoop struct {
	open   string   // the range action, as it ends pre
	action string   // the same, to write again
	vars   []string // its variables, without $ (not _)
	end    int      // where its {{end}} ends
}

var (
	slotRangeOpen = regexp.MustCompile(`^\{\{-?\s*range\s+(?:(\$\w+)\s*(?:,\s*(\$\w+)\s*)?:=\s*)?[\s\S]+\}\}\s*$`)
	slotRangeEnd  = regexp.MustCompile(`^\s*\{\{-?\s*end\s*-?\}\}`)
)

// slotLoopAt is the loop around the slot tag st at children[i], pre
// being the text before it, or nil when there is none.
func slotLoopAt(children, pre string, i int, st *tagToken) *slotLoop {
	k := strings.LastIndex(pre, "{{")
	if k < 0 {
		return nil
	}
	m := slotRangeOpen.FindStringSubmatch(pre[k:])
	if m == nil || actionClose(pre[k:]) != len(strings.TrimRight(pre[k:], " \t\r\n"))-2 {
		return nil
	}
	_, after, err := slotClose(children, st)
	if err != nil {
		return nil
	}
	e := slotRangeEnd.FindStringIndex(children[after:])
	if e == nil {
		return nil
	}
	lp := &slotLoop{open: pre[k:], action: strings.TrimRight(pre[k:], " \t\r\n"), end: after + e[1]}
	for _, v := range m[1:] {
		if v = strings.TrimPrefix(v, "$"); v != "" && v != "_" {
			lp.vars = append(lp.vars, v)
		}
	}
	return lp
}
