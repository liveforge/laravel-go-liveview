package devtool

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// rowSlots turns a component's slice-of-struct props into the repeated
// slots they are, as the engine does (describeSlot): a []Col whose Col
// holds one live.Slot field is <slot:col>, and Col's other fields are
// the tag's attributes. The row struct may sit in another file of the
// package or in another package of the module.
func rowSlots(root string, comps map[string]*compInfo) {
	mod := modulePath(root)
	cache := map[string]map[string]*rowStruct{}
	structsIn := func(dir string) map[string]*rowStruct {
		if m, ok := cache[dir]; ok {
			return m
		}
		m := packageStructs(dir)
		cache[dir] = m
		return m
	}
	for _, c := range comps {
		kept := c.Props[:0:0]
		for _, p := range c.Props {
			elem, ok := strings.CutPrefix(p.Type, "[]")
			if !ok || strings.HasPrefix(elem, "*") {
				kept = append(kept, p)
				continue
			}
			dir, name := filepath.Dir(c.File), elem
			if q, n, ok := strings.Cut(elem, "."); ok {
				path := c.imports[q]
				rest, in := strings.CutPrefix(path, mod+"/")
				if mod == "" || !in {
					kept = append(kept, p)
					continue
				}
				dir, name = filepath.Join(root, filepath.FromSlash(rest)), n
			}
			rs := structsIn(dir)[name]
			if rs == nil || rs.slots != 1 {
				kept = append(kept, p)
				continue
			}
			slot := singular(kebab(p.Field))
			c.Slots = append(c.Slots, slot)
			if c.Rows == nil {
				c.Rows = map[string]*rowSlot{}
			}
			row := &rowSlot{Field: p.Field, Type: name, Attrs: rs.attrs}
			// What the slot passes its content, for v-slot: the value's
			// live-tagged fields, or the value, named by the slot field's tag.
			if vs := structsIn(dir)[rs.value]; vs != nil && len(vs.props) > 0 {
				row.Props = vs.props
			} else if rs.valueTag != "" {
				row.Props = []propInfo{{Name: rs.valueTag, Type: rs.value}}
			}
			c.Rows[slot] = row
		}
		c.Props = kept
	}
}

// rowSlot is a repeated slot: the component's field and its rows'
// attributes.
type rowSlot struct {
	Field, Type string
	Attrs       []propInfo
	Props       []propInfo // what v-slot takes: Name is the prop's
}

func (r *rowSlot) prop(name string) *propInfo {
	for i := range r.Props {
		if r.Props[i].Name == name {
			return &r.Props[i]
		}
	}
	return nil
}

func (r *rowSlot) attr(name string) *propInfo {
	for i := range r.Attrs {
		if r.Attrs[i].Name == name {
			return &r.Attrs[i]
		}
	}
	return nil
}

type rowStruct struct {
	slots    int
	attrs    []propInfo
	value    string     // its live.Slot's T
	valueTag string     // that field's live tag: a one-prop slot's name
	props    []propInfo // its fields tagged live:"name", as a slot's value
}

// packageStructs reads the struct types of the package in dir: their
// exported fields as attributes, and how many live.Slot fields each has.
func packageStructs(dir string) map[string]*rowStruct {
	out := map[string]*rowStruct{}
	files, _ := filepath.Glob(filepath.Join(dir, "*.go"))
	for _, path := range files {
		if strings.HasSuffix(path, "_test.go") {
			continue
		}
		src, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		fset := token.NewFileSet()
		f, err := parser.ParseFile(fset, path, src, parser.ParseComments|parser.SkipObjectResolution)
		if f == nil {
			continue
		}
		_ = err
		alias := ""
		for _, im := range f.Imports {
			if p, _ := strconv.Unquote(im.Path.Value); p == livePath {
				alias = "live"
				if im.Name != nil {
					alias = im.Name.Name
				}
			}
		}
		for _, d := range f.Decls {
			g, ok := d.(*ast.GenDecl)
			if !ok || g.Tok != token.TYPE {
				continue
			}
			for _, spec := range g.Specs {
				n := spec.(*ast.TypeSpec)
				st, ok := n.Type.(*ast.StructType)
				if !ok || n.TypeParams != nil {
					continue
				}
				rs := &rowStruct{}
				for _, fld := range st.Fields.List {
					typ := types.ExprString(fld.Type)
					tag := ""
					if fld.Tag != nil {
						s, _ := strconv.Unquote(fld.Tag.Value)
						tag, _, _ = strings.Cut(reflect.StructTag(s).Get("live"), ",")
					}
					if alias != "" && strings.HasPrefix(typ, alias+".Slot[") {
						rs.slots += max(1, len(fld.Names))
						rs.value = strings.TrimSuffix(strings.TrimPrefix(typ, alias+".Slot["), "]")
						if tag != "-" {
							rs.valueTag = tag
						}
						continue
					}
					doc := strings.TrimSpace(fld.Doc.Text())
					if doc == "" {
						doc = strings.TrimSpace(fld.Comment.Text())
					}
					if tag != "" && tag != "-" && len(fld.Names) == 1 && fld.Names[0].IsExported() {
						pos := fset.Position(fld.Names[0].Pos())
						of := ""
						if fld.Tag != nil {
							s, _ := strconv.Unquote(fld.Tag.Value)
							of = reflect.StructTag(s).Get("of")
						}
						rs.props = append(rs.props, propInfo{Name: tag, Field: fld.Names[0].Name, Type: typ, Doc: doc, Line: pos.Line, Col: pos.Column, File: path, Of: of})
					}
					for _, name := range fld.Names {
						if !name.IsExported() {
							continue
						}
						pos := fset.Position(name.Pos())
						p := propInfo{Name: kebab(name.Name), Field: name.Name, Type: typ, Doc: doc, Line: pos.Line, Col: pos.Column, File: path}
						if fld.Tag != nil {
							s, _ := strconv.Unquote(fld.Tag.Value)
							p.Default, p.HasDefault = reflect.StructTag(s).Lookup("default")
						}
						rs.attrs = append(rs.attrs, p)
					}
				}
				out[n.Name.Name] = rs
			}
		}
	}
	return out
}

// singular is a slice field's slot name, as the engine derives it: cols
// is col, entries entry.
func singular(name string) string {
	switch {
	case strings.HasSuffix(name, "ies"):
		return strings.TrimSuffix(name, "ies") + "y"
	case strings.HasSuffix(name, "s") && !strings.HasSuffix(name, "ss"):
		return strings.TrimSuffix(name, "s")
	}
	return name
}

// slotTag is the <slot:name …> tag under off, if any, and the component
// tag it sits in.
func slotTag(text string, off int) (slot xtag, parent *xtag, ok bool) {
	for _, t := range scanAllTags(text) {
		if !strings.HasPrefix(t.name, "slot:") || off < t.nameAt || off > t.end || off == t.end && t.end != len(text) {
			continue
		}
		return t, enclosingComponent(text, t.start), true
	}
	return xtag{}, nil, false
}

// enclosingComponent is the component tag whose children hold off.
func enclosingComponent(text string, off int) *xtag {
	tags := scanTags(text)
	for i := len(tags) - 1; i >= 0; i-- {
		t := tags[i]
		if t.end > off || t.component() == "" {
			continue
		}
		if t.end >= 2 && text[t.end-2] == '/' {
			continue // self-closing
		}
		if closedBefore(text, tags[i+1:], t, off) {
			continue
		}
		return &tags[i]
	}
	return nil
}

// closedBefore is whether t's close comes before off, counting the tags
// of its name opened in it (a Card in a Card); later is the tags after t.
func closedBefore(text string, later []xtag, t xtag, off int) bool {
	depth := 1
	next := 0
	for k := t.end; k < off; {
		if next < len(later) && later[next].start == k {
			o := later[next]
			next++
			if o.name == t.name && !(o.end >= 2 && text[o.end-2] == '/') {
				depth++
			}
			k = o.end
			continue
		}
		if next < len(later) && later[next].start < k {
			next++
			continue
		}
		if strings.HasPrefix(text[k:], "</"+t.name+">") {
			if depth--; depth == 0 {
				return true
			}
		}
		k++
	}
	return false
}

// slotCompletion completes a slot's name after <slot: and its
// attributes inside the tag.
func (s *lsp) slotCompletion(text string, off int) ([]map[string]any, bool) {
	comps := s.componentsFor(text)
	i := off
	for i > 0 && isNameByte(text[i-1]) {
		i--
	}
	if i > 0 && text[i-1] == '<' && strings.HasPrefix(text[i:off], "slot:") {
		c := comps[componentOf(enclosingComponent(text, i-1))]
		if c == nil {
			return nil, false
		}
		r := rng{offsetPos(text, i+5), offsetPos(text, off)}
		items := []map[string]any{}
		for _, sl := range c.Slots {
			if sl == "" {
				continue
			}
			detail := c.Name + " slot"
			if row := c.Rows[sl]; row != nil {
				detail = c.Name + "." + row.Field + " []" + row.Type
			}
			items = append(items, map[string]any{
				"label": sl, "kind": 7, "detail": detail,
				"textEdit": map[string]any{"range": r, "newText": sl},
			})
		}
		return items, true
	}

	t, parent, ok := slotTag(text, off)
	if !ok || off <= t.nameTo {
		return nil, false
	}
	row := rowOf(comps, t, parent)
	if row == nil {
		return nil, false
	}
	set := map[string]bool{}
	for _, a := range t.attrs {
		if a.valAt >= 0 && off >= a.valAt && off <= a.valTo {
			if a.name == "v-slot" {
				return vslotItems(row, text[a.valAt:off]), true
			}
			return nil, false // inside a value
		}
		if !(off >= a.nameAt && off <= a.nameTo) {
			set[a.prop()] = true
		}
	}
	items := []map[string]any{}
	for _, p := range row.Attrs {
		if set[p.Name] {
			continue
		}
		detail := p.Field + " " + p.Type
		if p.Type == "bool" {
			items = append(items, map[string]any{
				"label": p.Name, "kind": 5, "detail": detail, "documentation": p.Doc,
				"insertText": p.Name, "sortText": "1" + p.Name,
			})
			continue
		}
		items = append(items, map[string]any{
			"label": p.Name, "kind": 5, "detail": detail, "documentation": p.Doc,
			"insertText": p.Name + `="$1"`, "insertTextFormat": 2, "sortText": "1" + p.Name,
		}, map[string]any{
			"label": ":" + p.Name, "kind": 5, "detail": detail + " (a Go expression)", "documentation": p.Doc,
			"insertText": ":" + p.Name + `="$1"`, "insertTextFormat": 2, "sortText": "2" + p.Name,
		})
	}
	if !set["v-slot"] && !set["as"] {
		detail := "takes the slot's value"
		insert := `v-slot="$1"`
		if len(row.Props) > 0 {
			var names []string
			for _, p := range row.Props {
				names = append(names, p.Name)
			}
			detail = "takes the slot's props: " + strings.Join(names, ", ")
			insert = `v-slot="{ ${1:` + row.Props[0].Name + `} }"`
		}
		items = append(items, map[string]any{
			"label": "v-slot", "kind": 5, "detail": detail,
			"insertText": insert, "insertTextFormat": 2, "sortText": "3v-slot",
		})
	}
	// A slot tag takes :for or an :if, not both.
	items = append(items, directiveItems(set, !set["if"] && !set["else-if"] && !set["else"])...)
	if set["for"] {
		items = slices.DeleteFunc(items, func(it map[string]any) bool {
			return strings.HasPrefix(it["label"].(string), ":if") || strings.HasPrefix(it["label"].(string), ":else")
		})
	}
	return items, true
}

// slotAttrAt is the repeated slot, and attribute if any, under off: on
// the tag's name, attr is nil.
func (s *lsp) slotAttrAt(text string, off int) (c *compInfo, slot string, row *rowSlot, attr *propInfo, at, to int) {
	t, parent, ok := slotTag(text, off)
	if !ok {
		return
	}
	comps := s.componentsFor(text)
	c = comps[componentOf(parent)]
	row = rowOf(comps, t, parent)
	if row == nil {
		return nil, "", nil, nil, 0, 0
	}
	slot = strings.TrimPrefix(t.name, "slot:")
	if off <= t.nameTo {
		return c, slot, row, nil, t.nameAt, t.nameTo
	}
	for _, a := range t.attrs {
		if off >= a.nameAt && off <= a.nameTo {
			if p := row.attr(a.prop()); p != nil {
				return c, slot, row, p, a.nameAt, a.nameTo
			}
		}
	}
	return nil, "", nil, nil, 0, 0
}

// slotHover describes a repeated slot's tag or attribute.
func slotHover(c *compInfo, slot string, row *rowSlot, attr *propInfo) string {
	var b strings.Builder
	if attr != nil {
		fmt.Fprintf(&b, "```go\n%s %s\n```\n`<slot:%s>` sets %s.%s of %s.%s", attr.Field, attr.Type, slot, row.Type, attr.Field, c.Name, row.Field)
		if attr.HasDefault {
			fmt.Fprintf(&b, ". Default `%s`", attr.Default)
		}
		if attr.Doc != "" {
			b.WriteString("\n\n" + attr.Doc)
		}
		return b.String()
	}
	fmt.Fprintf(&b, "```go\n%s []%s\n```\nA row of %s.%s, written once per tag.\n\n", row.Field, row.Type, c.Name, row.Field)
	for _, p := range row.Attrs {
		fmt.Fprintf(&b, "- `%s` %s\n", p.Name, p.Type)
	}
	b.WriteString("- `as` the name of the slot's value\n")
	return b.String()
}

// diagnoseSlots reports a slot tag its component lacks, and a repeated
// slot's attribute its rows lack, as the template compiler does.
func (s *lsp) diagnoseSlots(text string) []diag {
	comps := s.componentsFor(text)
	var out []diag
	for _, t := range scanAllTags(text) {
		if !strings.HasPrefix(t.name, "slot:") {
			continue
		}
		parent := enclosingComponent(text, t.start)
		c := comps[componentOf(parent)]
		if c == nil {
			continue
		}
		slot := strings.TrimPrefix(t.name, "slot:")
		row := c.Rows[slot]
		if row == nil {
			known := false
			for _, sl := range c.Slots {
				known = known || sl == slot
			}
			if !known {
				var names []string
				for _, sl := range c.Slots {
					if sl != "" {
						names = append(names, sl)
					}
				}
				msg := fmt.Sprintf("<%s>: %s has no slot %s", t.name, c.Name, slot)
				if dm := didYouMean(slot, names); dm != "" {
					msg += fmt.Sprintf(" (did you mean %s?)", dm)
				}
				out = append(out, diag{t.nameAt, t.nameTo, msg})
			}
			continue
		}
		var names []string
		for _, p := range row.Attrs {
			names = append(names, p.Name)
		}
		for _, a := range t.attrs {
			if a.name == "v-slot" {
				out = append(out, diagnoseVSlot(t, a, text, slot, row)...)
				continue
			}
			if a.prop() == "as" || a.name == ":if" || a.name == ":else-if" || a.name == ":else" || a.name == ":for" && a.valAt >= 0 && forLoopRe.MatchString(text[a.valAt:a.valTo]) || row.attr(a.prop()) != nil {
				continue
			}
			msg := fmt.Sprintf("<%s %s>: the slot's rows have no field %s", t.name, a.name, a.prop())
			if dm := didYouMean(a.prop(), names); dm != "" {
				msg += fmt.Sprintf(" (did you mean %s?)", dm)
			}
			out = append(out, diag{a.nameAt, a.nameTo, msg})
		}
	}
	return out
}

func componentOf(t *xtag) string {
	if t == nil {
		return ""
	}
	return t.component()
}

func rowOf(comps map[string]*compInfo, t xtag, parent *xtag) *rowSlot {
	c := comps[componentOf(parent)]
	if c == nil {
		return nil
	}
	return c.Rows[strings.TrimPrefix(t.name, "slot:")]
}

// vslotItems completes a v-slot value's prop names, before is the value
// up to the cursor: inside { }, where a name goes.
func vslotItems(row *rowSlot, before string) []map[string]any {
	items := []map[string]any{}
	open := strings.LastIndexByte(before, '{')
	if open < 0 || strings.Contains(before[open:], "}") {
		return items
	}
	part := before[strings.LastIndexAny(before, "{,")+1:]
	if strings.Contains(part, ":") {
		return items // the variable's name is the caller's
	}
	taken := map[string]bool{}
	for _, p := range strings.Split(before[open+1:], ",") {
		name, _, _ := strings.Cut(p, ":")
		taken[strings.TrimSpace(name)] = true
	}
	for _, p := range row.Props {
		if taken[p.Name] && strings.TrimSpace(part) != p.Name {
			continue
		}
		detail := p.Type
		if p.Field != "" {
			detail = row.Type + "'s " + p.Field + " " + p.Type
		}
		items = append(items, map[string]any{"label": p.Name, "kind": 6, "detail": detail, "documentation": p.Doc})
	}
	return items
}

var vslotNameRe = regexp.MustCompile(`^\$?[A-Za-z_]\w*$`)

// diagnoseVSlot reports a v-slot prop the slot doesn't pass, as the
// template compiler does.
func diagnoseVSlot(t xtag, a xattr, text, slot string, row *rowSlot) []diag {
	if a.valAt < 0 {
		return nil
	}
	v := text[a.valAt:a.valTo]
	if vslotNameRe.MatchString(strings.TrimSpace(v)) {
		return nil // the value whole
	}
	inner := strings.TrimSpace(v)
	if !strings.HasPrefix(inner, "{") || !strings.HasSuffix(inner, "}") {
		return []diag{{a.valAt, a.valTo, fmt.Sprintf(`<%s v-slot>: write v-slot="{ row }" to take the slot's props by name, or v-slot="cell" to take them whole`, t.name)}}
	}
	var names []string
	for _, p := range row.Props {
		names = append(names, p.Name)
	}
	if len(names) == 0 {
		return []diag{{a.valAt, a.valTo, fmt.Sprintf(`<%s v-slot>: the %s slot names no props: take its value whole, as v-slot="value"`, t.name, slot)}}
	}
	var out []diag
	at := a.valAt + strings.IndexByte(v, '{') + 1
	for _, part := range strings.Split(v[strings.IndexByte(v, '{')+1:strings.LastIndexByte(v, '}')], ",") {
		name, _, _ := strings.Cut(part, ":")
		if n := strings.TrimSpace(name); n != "" && row.prop(n) == nil {
			from := at + strings.Index(part, n)
			msg := fmt.Sprintf("v-slot: the %s slot has no prop %s", slot, n)
			if dm := didYouMean(n, names); dm != "" {
				msg += fmt.Sprintf(" (did you mean %s?)", dm)
			}
			out = append(out, diag{from, from + len(n), msg + "; it has " + strings.Join(names, ", ")})
		}
		at += len(part) + 1
	}
	return out
}

// slotWarnings are a slot tag's as, which v-slot replaces.
func (s *lsp) slotWarnings(text string) []diag {
	comps := s.componentsFor(text)
	var out []diag
	for _, t := range scanAllTags(text) {
		if !strings.HasPrefix(t.name, "slot:") {
			continue
		}
		row := rowOf(comps, t, enclosingComponent(text, t.start))
		if row == nil {
			continue
		}
		for _, a := range t.attrs {
			if a.name != "as" || a.valAt < 0 {
				continue
			}
			v := strings.TrimPrefix(strings.TrimSpace(text[a.valAt:a.valTo]), "$")
			with := `v-slot="` + v + `"`
			if len(row.Props) > 0 {
				with = `v-slot="{ ` + row.Props[0].Name + `: ` + v + ` }"`
			}
			out = append(out, diag{a.nameAt, a.valTo + 1, fmt.Sprintf("as is deprecated: write %s", with)})
		}
	}
	return out
}

// slotRegions are the slot tags whose v-slot (or as) takes a prop typed
// of:"Rows": its variable is an element of the caller's :rows, in scope
// from the tag to its end tag.
func (s *lsp) slotRegions(text string) []forRegion {
	comps := s.componentsFor(text)
	var out []forRegion
	for _, t := range scanAllTags(text) {
		if !strings.HasPrefix(t.name, "slot:") {
			continue
		}
		parent := enclosingComponent(text, t.start)
		row := rowOf(comps, t, parent)
		if row == nil || len(row.Props) == 0 {
			continue
		}
		expr := func(p *propInfo) string {
			if p == nil || p.Of == "" {
				return ""
			}
			for _, a := range parent.attrs {
				if a.name == ":"+kebab(p.Of) && a.valAt >= 0 {
					return text[a.valAt:a.valTo]
				}
			}
			return ""
		}
		var vars []slotVar
		for _, a := range t.attrs {
			if a.valAt < 0 {
				continue
			}
			v := text[a.valAt:a.valTo]
			switch a.name {
			case "as":
				if e := expr(&row.Props[0]); e != "" {
					vars = append(vars, slotVar{strings.TrimPrefix(strings.TrimSpace(v), "$"), a.valAt, e})
				}
			case "v-slot":
				in := strings.TrimSpace(v)
				if !strings.HasPrefix(in, "{") || !strings.HasSuffix(in, "}") {
					continue
				}
				at := a.valAt + strings.IndexByte(v, '{') + 1
				for _, part := range strings.Split(v[strings.IndexByte(v, '{')+1:strings.LastIndexByte(v, '}')], ",") {
					prop, name, renamed := strings.Cut(part, ":")
					prop = strings.TrimSpace(prop)
					if !renamed {
						name = prop
					}
					name = strings.TrimPrefix(strings.TrimSpace(name), "$")
					if e := expr(row.prop(prop)); e != "" && name != "" {
						vars = append(vars, slotVar{name, at + strings.Index(part, name), e})
					}
					at += len(part) + 1
				}
			}
		}
		if len(vars) > 0 {
			out = append(out, forRegion{start: t.start, end: tagEnd(text, t), valAt: -1, slot: vars})
		}
	}
	return out
}
