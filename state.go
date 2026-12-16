package live

import (
	"encoding/json"
	"fmt"
	"html/template"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"text/template/parse"
)

// State is a value a page or component owns and others share, like a
// Vue ref. Passed as a prop, the component gets the same value, not a
// copy: what either sets, both see, and the one that owns it draws again.
//
//	type Users struct {
//		live.LiveComponent
//		Editing live.State[bool]
//	}
//
//	func (u *Users) Edit(ctx context.Context) error {
//		u.Editing.Set(true)
//		return nil
//	}
//
//	<EditUser :open=".Editing" />
//
// A template reads its value: {{if .Editing}} is its bool. The browser
// may write it, as a live:"client" field (a component script's
// set("open", false), or an island's bind:), so keep in a plain field
// anything the browser mustn't change.
//
// A component's State field tagged live:",show" draws and mounts the
// component only while its value is true, so the caller needs no {{if}}:
// a closed dialog costs nothing, and opens fresh.
type State[T any] struct{ c *stateCell[T] }

type stateCell[T any] struct {
	v     T
	ver   uint64
	owner stateOwner
}

// stateOwner is the page or live component a State is a field of, which
// draws again when it changes.
type stateOwner struct {
	set         bool
	path, cid   string
	field, page string
}

// Get is the value.
func (s State[T]) Get() T {
	if s.c == nil {
		var zero T
		return zero
	}
	return s.c.v
}

// Set changes the value, everywhere it was passed.
func (s *State[T]) Set(v T) {
	if s.c == nil {
		s.c = &stateCell[T]{}
	}
	s.c.v = v
	s.c.ver++
}

// MarshalJSON is the value's JSON, as a component script's props see it.
func (s State[T]) MarshalJSON() ([]byte, error) { return json.Marshal(s.Get()) }

// UnmarshalJSON sets the value, so a plain attribute passed to a State
// prop (value="week") becomes the component's own.
func (s *State[T]) UnmarshalJSON(b []byte) error {
	var v T
	if err := json.Unmarshal(b, &v); err != nil {
		// An attribute is text: "3" for a State[int] converts as a prop would.
		var str string
		if json.Unmarshal(b, &str) != nil {
			return err
		}
		return s.setAny(str)
	}
	s.Set(v)
	return nil
}

func (s State[T]) String() string { return fmt.Sprint(s.Get()) }

func (s State[T]) stateValue() any { return s.Get() }

func (s *State[T]) stateRef() stateRef { return s }

func (s *State[T]) cell() any { return s.c }

func (s *State[T]) adopt(o stateOwner) {
	if s.c == nil {
		s.c = &stateCell[T]{}
	}
	if !s.c.owner.set {
		o.set = true
		s.c.owner = o
	}
}

func (s *State[T]) version() uint64 {
	if s.c == nil {
		return 0
	}
	return s.c.ver
}

func (s *State[T]) ownedBy() stateOwner {
	if s.c == nil {
		return stateOwner{}
	}
	return s.c.owner
}

func (s *State[T]) setAny(raw any) error {
	if v, ok := raw.(T); ok {
		s.Set(v)
		return nil
	}
	v, err := convert(reflect.TypeFor[T](), raw)
	if err != nil {
		return err
	}
	s.Set(v.Interface().(T))
	return nil
}

// stateRef is a *State[T] of any T.
type stateRef interface {
	stateRef() stateRef
	cell() any
	adopt(stateOwner)
	version() uint64
	ownedBy() stateOwner
	setAny(raw any) error
}

// stateValuer is a State[T] of any T, by value.
type stateValuer interface{ stateValue() any }

var stateRefT = reflect.TypeFor[stateRef]()

// isState reports whether t is a State[T].
func isState(t reflect.Type) bool {
	return t.Kind() == reflect.Struct && reflect.PointerTo(t).Implements(stateRefT)
}

// stateFields are t's State fields, by name.
func stateFields(t reflect.Type) []string {
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	if t.Kind() != reflect.Struct {
		return nil
	}
	var out []string
	for i := 0; i < t.NumField(); i++ {
		if f := t.Field(i); f.IsExported() && isState(f.Type) {
			out = append(out, f.Name)
		}
	}
	return out
}

// adoptStates makes v (a pointer to a page or live component, at path
// with cid) the owner of its State fields that no one passed it, and
// lists them with the session.
func adoptStates(s *Session, v reflect.Value, path, cid string) {
	if v.Kind() != reflect.Pointer || v.IsNil() || v.Elem().Kind() != reflect.Struct {
		return
	}
	sv := v.Elem()
	t := sv.Type()
	for i := 0; i < t.NumField(); i++ {
		f := t.Field(i)
		if !f.IsExported() || !isState(f.Type) {
			continue
		}
		ref := sv.Field(i).Addr().Interface().(stateRef)
		ref.adopt(stateOwner{path: path, cid: cid, field: f.Name, page: t.Name()})
		if s != nil {
			if s.states == nil {
				s.states = map[any]stateRef{}
			}
			s.states[ref.cell()] = ref
		}
	}
}

// stateVersions is where each of the session's States stands; s.mu is held.
func (s *Session) stateVersions() map[any]uint64 {
	out := make(map[any]uint64, len(s.states))
	for c, ref := range s.states {
		out[c] = ref.version()
	}
	return out
}

// statePath widens path, where an event's render starts, to each owner
// of a State the event changed; s.mu is held.
func (s *Session) statePath(path string, before map[any]uint64) string {
	for c, ref := range s.states {
		o := ref.ownedBy()
		if o.path != "" && s.comps[o.path] == nil {
			delete(s.states, c) // its owner is gone
			continue
		}
		if ref.version() == before[c] || o.path == path {
			continue
		}
		if o.path != "" && strings.HasPrefix(path, o.path+"/") {
			path = o.path
		} else if !strings.HasPrefix(o.path, path+"/") || path == "" {
			path = "" // the page, or a line this one isn't on
		}
	}
	return path
}

// lvState reads dot's name: a State's value, else the field or method as
// the template reads it (see passState).
func lvState(dot any, name string) (any, error) {
	v := reflect.ValueOf(dot)
	if !v.IsValid() {
		return nil, fmt.Errorf("can't evaluate field %s of nil", name)
	}
	got, err := fieldOf(v, name)
	if err != nil {
		return nil, err
	}
	return unState(got), nil
}

func unState(v any) any {
	if sv, ok := v.(stateValuer); ok {
		return sv.stateValue()
	}
	return v
}

// lvShown is whether a component with a show State is drawn: its value.
func lvShown(v any) bool {
	v = unState(v)
	if v == nil {
		return false
	}
	t, _ := template.IsTrue(v)
	return t
}

// passState turns each read .Name or $.Name of a State field (by the
// names of the registered components' and pages' State fields) into
// lvState x "Name", its value. A component's props are left as they are,
// so a State passed to one is shared, not copied.
func passState(t *template.Template, names map[string]bool) {
	if len(names) == 0 {
		return
	}
	for _, tt := range t.Templates() {
		if tt.Tree == nil || tt.Tree.Root == nil {
			continue
		}
		keep := map[*parse.CommandNode]bool{}
		walk(tt.Tree.Root, true, func(n parse.Node, _ bool) {
			cmd, ok := n.(*parse.CommandNode)
			if !ok || len(cmd.Args) == 0 {
				return
			}
			if id, ok := cmd.Args[0].(*parse.IdentifierNode); ok && (id.Ident == "xnew" || id.Ident == "lvShown") {
				for _, a := range cmd.Args[1:] {
					walk(a, true, func(n parse.Node, _ bool) {
						if c, ok := n.(*parse.CommandNode); ok {
							keep[c] = true
						}
					})
				}
			}
		})
		walk(tt.Tree.Root, true, func(n parse.Node, _ bool) {
			cmd, ok := n.(*parse.CommandNode)
			if !ok || keep[cmd] {
				return
			}
			for i, a := range cmd.Args {
				var dot parse.Node
				var idents []string
				switch a := a.(type) {
				case *parse.FieldNode:
					dot, idents = &parse.DotNode{NodeType: parse.NodeDot, Pos: a.Pos}, a.Ident
				case *parse.VariableNode:
					if a.Ident[0] != "$" || len(a.Ident) < 2 {
						continue
					}
					dot, idents = &parse.VariableNode{NodeType: parse.NodeVariable, Pos: a.Pos, Ident: []string{"$"}}, a.Ident[1:]
				default:
					continue
				}
				if !names[idents[0]] || i == 0 && len(cmd.Args) > 1 {
					continue
				}
				pos := a.Position()
				call := []parse.Node{
					&parse.IdentifierNode{NodeType: parse.NodeIdentifier, Pos: pos, Ident: "lvState"},
					dot,
					&parse.StringNode{NodeType: parse.NodeString, Pos: pos, Quoted: strconv.Quote(idents[0]), Text: idents[0]},
				}
				if i == 0 && len(idents) == 1 {
					cmd.Args = call
					break
				}
				var v parse.Node = &parse.PipeNode{NodeType: parse.NodePipe, Pos: pos,
					Cmds: []*parse.CommandNode{{NodeType: parse.NodeCommand, Pos: pos, Args: call}}}
				if len(idents) > 1 {
					v = &parse.ChainNode{NodeType: parse.NodeChain, Pos: pos, Node: v, Field: idents[1:]}
				}
				cmd.Args[i] = v
			}
		})
	}
}

// stateNamesOf are the State field names of the components.
func stateNamesOf(comps map[string]*componentType) map[string]bool {
	out := map[string]bool{}
	for _, ct := range comps {
		for _, n := range stateFields(ct.typ) {
			out[n] = true
		}
	}
	return out
}

// stateBindings is what a component script's set(prop, value) writes:
// for each State prop, its owner's component and field.
func stateBindings(rv reflect.Value, ct *componentType) map[string]map[string]string {
	var out map[string]map[string]string
	names := make([]string, 0, len(ct.props))
	for n := range ct.props {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, name := range names {
		p := ct.props[name]
		if !isState(p.typ) {
			continue
		}
		o := rv.Field(p.index).Addr().Interface().(stateRef).ownedBy()
		if !o.set {
			continue
		}
		if out == nil {
			out = map[string]map[string]string{}
		}
		key := name
		if k, ok := propKey(ct.typ.Field(p.index)); ok {
			key = k
		}
		out[key] = map[string]string{"c": o.cid, "f": o.field}
	}
	return out
}

// pageStateNames is a copy of the pages' State field names.
func (e *Engine) pageStateNames() map[string]bool {
	e.deferMu.Lock()
	defer e.deferMu.Unlock()
	out := make(map[string]bool, len(e.stateNames))
	for n := range e.stateNames {
		out[n] = true
	}
	return out
}

// addStates adds page's State fields to the names templates read as
// values, parsing them again for a new one.
func (e *Engine) addStates(page any) error {
	added := false
	e.deferMu.Lock()
	for _, n := range stateFields(reflect.TypeOf(page)) {
		if !e.stateNames[n] {
			if e.stateNames == nil {
				e.stateNames = map[string]bool{}
			}
			e.stateNames[n], added = true, true
		}
	}
	e.deferMu.Unlock()
	if !added {
		return nil
	}
	if e.cfg.Dev {
		e.devChanged() // the next render parses with them
		return nil
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	t, err := e.parse()
	if err != nil {
		return err
	}
	e.tmpl = t
	return nil
}
