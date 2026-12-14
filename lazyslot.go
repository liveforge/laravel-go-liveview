package live

import (
	"bytes"
	"fmt"
	"html/template"
	"reflect"
	"text/template/parse"
)

// Lazy slots. A stateless component's slot contents are drawn when its
// template reads them, not when it is called: a slot under an {{if}}
// that is false isn't drawn at all, so it may read what is only there
// when the slot is shown. A component whose template calls a method of
// its own, or that has a Mount or Update hook, gets its slots drawn
// first, as Go code may read them.

// pendingSlot is a slot's contents, to draw when read.
type pendingSlot struct {
	name   string // the slot's template
	root   any    // the caller's $
	dot    any    // the caller's dot
	inLive bool
	field  int
}

// lazySlots are the stateless components whose slots can wait, and the
// names of their slot fields.
func lazySlots(t *template.Template, comps map[string]*componentType) (map[string]bool, map[string]bool) {
	lazy, names := map[string]bool{}, map[string]bool{}
	for tag, ct := range comps {
		if ct == nil || ct == suspenseCT || ct.live || ct.layout || ct.base != nil || len(ct.slots) == 0 {
			continue
		}
		pt := reflect.PointerTo(ct.typ)
		if _, ok := pt.MethodByName("Mount"); ok {
			continue
		}
		if _, ok := pt.MethodByName("Update"); ok {
			continue
		}
		tt := t.Lookup("x-" + tag)
		if tt == nil || tt.Tree == nil || callsOwnMethod(tt.Tree.Root, ct) {
			continue
		}
		lazy[tag] = true
		for _, i := range ct.slots {
			names[ct.typ.Field(i).Name] = true
		}
	}
	return lazy, names
}

// callsOwnMethod reports whether a component's template reads a method
// of the component, through its dot or $.
func callsOwnMethod(root parse.Node, ct *componentType) bool {
	found := false
	isMethod := func(name string) bool {
		if _, ok := ct.typ.FieldByName(name); ok {
			return false
		}
		_, ok := reflect.PointerTo(ct.typ).MethodByName(name)
		return ok && !componentMethods[name]
	}
	walk(root, true, func(n parse.Node, top bool) {
		switch n := n.(type) {
		case *parse.FieldNode:
			if top && isMethod(n.Ident[0]) {
				found = true
			}
		case *parse.VariableNode:
			if n.Ident[0] == "$" && len(n.Ident) > 1 && isMethod(n.Ident[1]) {
				found = true
			}
		}
	})
	return found
}

// lvSlot is dot's name: a slot's contents, drawn on this first read, or
// else the field or method as the template reads it.
func (s *templateSet) lvSlot(root, dot any, name string) (any, error) {
	v := reflect.ValueOf(dot)
	if !v.IsValid() {
		return nil, fmt.Errorf("can't evaluate field %s of nil", name)
	}
	if f, err := frameOf(root); err == nil && f.owns(dot) {
		if p, ok := f.slots[name]; ok {
			delete(f.slots, name)
			html, err := s.drawSlot(f.r, p)
			if err != nil {
				return nil, err
			}
			v.Elem().Field(p.field).SetString(html)
		}
	}
	return fieldOf(v, name)
}

// drawSlot draws a slot's contents, with its caller's $ and dot.
func (s *templateSet) drawSlot(r *renderPass, p pendingSlot) (string, error) {
	var buf bytes.Buffer
	r.dots = append(r.dots, p.dot)
	r.slotLive = append(r.slotLive, p.inLive)
	err := executeTo(s.t, &buf, p.name, p.root)
	r.dots = r.dots[:len(r.dots)-1]
	r.slotLive = r.slotLive[:len(r.slotLive)-1]
	return buf.String(), err
}
