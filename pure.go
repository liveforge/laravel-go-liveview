package live

import (
	"fmt"
	"html/template"
	"reflect"
	"strings"
	"text/template/parse"
)

// Pure is embedded by a component whose methods read its fields and their
// arguments alone: no clock, no request, no variable that changes.
//
//	type DataTable struct {
//		live.LiveComponent
//		live.Pure
//		Rows any
//	}
//
// The page around it then draws again without it, while its fields, and
// what its slots read of their caller, stay the same: a click elsewhere on
// the page costs nothing for a table of rows. A method that breaks the
// promise shows what it said before; tests, which draw everything again
// after each event, fail then.
type Pure struct{}

var pureT = reflect.TypeFor[Pure]()

// isPure reports whether component type t embeds Pure.
func isPure(t reflect.Type) bool {
	f, ok := t.FieldByName("Pure")
	return ok && f.Anonymous && f.Type == pureT
}

// A live Pure component may take a Slot[T], whose content is its caller's
// template: it reads the caller's fields, calls its methods and the
// helpers that know the request (can, route). The fields are known when
// the templates load (slotDeps). The calls are written down as the
// component is drawn, with what they answered (drawLog), and made again
// before the next draw: the same answers, and the fields the same, and
// the browser already has what would be drawn.

// drawLog is the calls one draw of a Pure component made.
type drawLog struct {
	calls []loggedCall
	bad   bool // something it did can't be compared
	// impure is set when it may be another for someone else, or later, as
	// a row's method may read the clock: it is drawn each time.
	impure bool
}

// maxLogged is how many calls are worth making again.
const maxLogged = 4000

type loggedCall struct {
	method bool // of the caller; else a context function
	name   string
	args   []any
	sum    reuseKey // of what it answered
}

func (l *drawLog) note(method bool, name string, args []any, result any) {
	if l == nil || l.bad {
		return
	}
	sum, ok := hashOf(result)
	if !ok || len(l.calls) == maxLogged {
		l.bad, l.calls = true, nil
		return
	}
	l.calls = append(l.calls, loggedCall{method, name, args, sum})
}

func hashOf(v any) (reuseKey, bool) {
	h := newDigest()
	defer h.free()
	ok := hashValue(h, reflect.ValueOf(v), 0, nil)
	return h.key(), ok
}

// take adds what a part of the draw did.
func (l *drawLog) take(part *drawLog) {
	if l == nil {
		return
	}
	l.impure = l.impure || part.impure
	if l.bad || part.bad || len(l.calls)+len(part.calls) > maxLogged {
		l.bad, l.calls = true, nil
		return
	}
	l.calls = append(l.calls, part.calls...)
}

// write writes the calls and, with answers, what they answered.
func (l *drawLog) write(h *digest, answers bool) bool {
	for _, c := range l.calls {
		h.bool(c.method)
		h.text(c.name)
		h.tag(0)
		h.num(uint64(len(c.args)))
		for _, a := range c.args {
			if !hashValue(h, reflect.ValueOf(&a).Elem(), 0, nil) {
				return false
			}
		}
		if answers {
			h.num(c.sum[0])
			h.num(c.sum[1])
		}
	}
	return true
}

// key is the whole draw's: from is its fields' and slots'.
func (l *drawLog) key(from reuseKey) (reuseKey, bool) {
	if l == nil || l.bad {
		return reuseKey{}, false
	}
	h := newDigest()
	defer h.free()
	h.num(from[0])
	h.num(from[1])
	ok := l.write(h, true)
	return h.key(), ok
}

// sum is key for what one browser holds.
func (l *drawLog) sum(fields reuseKey) (uint64, bool) {
	if l != nil && l.impure {
		return 0, false
	}
	k, ok := l.key(fields)
	return k[0], ok
}

// sameCalls reports whether two draws asked the same.
func (l *drawLog) sameCalls(o *drawLog) bool {
	a, b := newDigest(), newDigest()
	defer a.free()
	defer b.free()
	return len(l.calls) == len(o.calls) && l.write(a, false) && o.write(b, false) && string(a.b) == string(b.b)
}

// remake makes a draw's calls again for the caller whose data is root:
// they are what its draw would make, while they answer the same. It is nil
// when one can't be made.
func (s *templateSet) remake(l *drawLog, root any) *drawLog {
	if l == nil || l.bad {
		return nil
	}
	now := &drawLog{impure: l.impure, calls: make([]loggedCall, len(l.calls))}
	for i, c := range l.calls {
		var out any
		var err error
		if c.method {
			out, err = callMethod(lvArg(root), c.name, c.args)
		} else {
			var fn any
			if fn, err = s.ctxFunc(root, c.name); err == nil {
				out, err = callFunc(c.name, fn, c.args)
			}
		}
		if err != nil {
			return nil
		}
		sum, ok := hashOf(out)
		if !ok {
			return nil
		}
		now.calls[i] = loggedCall{c.method, c.name, c.args, sum}
	}
	return now
}

// callMethod calls the method name of data, or of a field of it
// (Form.Label), as a template does.
func callMethod(data any, name string, args []any) (any, error) {
	path := strings.Split(name, ".")
	v := reflect.ValueOf(data)
	if len(path) > 1 {
		var ok bool
		if v, ok = follow(v, path[:len(path)-1]); !ok {
			return nil, fmt.Errorf("can't evaluate field %s in type %T", path[0], data)
		}
	}
	last := path[len(path)-1]
	for v.Kind() == reflect.Interface && !v.IsNil() {
		v = v.Elem()
	}
	m := v
	if v.Kind() != reflect.Pointer && v.CanAddr() {
		m = v.Addr()
	}
	if m.IsValid() && m.Kind() == reflect.Pointer && m.IsNil() {
		return nil, fmt.Errorf("nil pointer evaluating %s.%s", m.Type(), last)
	}
	if m.IsValid() {
		if fn := m.MethodByName(last); fn.IsValid() {
			return callFunc(last, fn.Interface(), args)
		}
	}
	if f, ok := follow(v, []string{last}); ok && f.Kind() == reflect.Func && !f.IsNil() {
		return callFunc(last, f.Interface(), args)
	}
	return nil, fmt.Errorf("can't evaluate field %s in type %T", last, data)
}

// isArgSlot reports whether root is the template of a Slot[T]'s content:
// {{$it := slotArg $}} comes before its body.
func isArgSlot(root *parse.ListNode) bool {
	for _, n := range root.Nodes {
		if a, ok := n.(*parse.ActionNode); ok && declares(a, "slotArg") {
			return true
		}
	}
	return false
}

func declares(n *parse.ActionNode, fn string) bool {
	p := n.Pipe
	return p != nil && len(p.Decl) == 1 && len(p.Cmds) == 1 && len(p.Cmds[0].Args) == 2 && isIdent(p.Cmds[0].Args[0], fn)
}

// passCalls rewrites each call of the caller's method in a slot's content, $lvd.Tone $row.State, into lvMethod $ "Tone" $row.State, which
// notes it for the component being drawn.
func passCalls(t *template.Template) {
	for _, tt := range t.Templates() {
		if tt.Tree == nil || tt.Tree.Root == nil || !strings.HasPrefix(tt.Name(), "slot:") {
			continue
		}
		walk(tt.Tree.Root, true, func(n parse.Node, _ bool) {
			cmd, ok := n.(*parse.CommandNode)
			if !ok || len(cmd.Args) < 2 {
				return
			}
			v, ok := cmd.Args[0].(*parse.VariableNode)
			if !ok || v.Ident[0] != partialVar || len(v.Ident) < 2 {
				return
			}
			name := strings.Join(v.Ident[1:], ".")
			cmd.Args = append([]parse.Node{
				&parse.IdentifierNode{NodeType: parse.NodeIdentifier, Pos: v.Pos, Ident: "lvMethod"},
				&parse.VariableNode{NodeType: parse.NodeVariable, Pos: v.Pos, Ident: []string{"$"}},
				&parse.StringNode{NodeType: parse.NodeString, Pos: v.Pos, Quoted: fmt.Sprintf("%q", name), Text: name},
			}, cmd.Args[1:]...)
		})
	}
}

// lvMethod calls the caller's method name for a slot's content.
func lvMethod(root any, name string, args ...any) (any, error) {
	out, err := callMethod(lvArg(root), name, args)
	if f, ferr := frameOf(root); ferr == nil && err == nil {
		f.r.log.note(true, name, args, out)
	}
	return out, err
}

// slotDeps is what a Slot[T]'s content reads of its caller besides the
// calls it makes; nil when it can't be told.
func (cx *trackCtx) slotDeps(name string) ([]read, string) {
	root := cx.orig[name]
	if root == nil {
		return nil, "isn't there"
	}
	rd := &reader{declared: map[string]bool{}, ok: true, pure: cx.pure, cx: cx, lvd: true, logged: true}
	var body *parse.ListNode
	for _, n := range root.Nodes {
		switch n := n.(type) {
		case *parse.TextNode:
			continue
		case *parse.ActionNode:
			if isDeclArg(n) {
				continue
			}
			// The value, its parts by name, and the variables around the
			// component's tag, which are hashed as they are passed.
			if n.Pipe != nil && len(n.Pipe.Decl) == 1 {
				if !declares(n, "slotArg") && !isSlotVar(n) {
					rd.pipe(n.Pipe, true)
				}
				rd.declared[n.Pipe.Decl[0].Ident[0]] = true
				continue
			}
		case *parse.RangeNode:
			if body == nil && isSlotDot(n.Pipe) {
				body = n.List
				continue
			}
		}
		return nil, "has a part that can't be followed"
	}
	rd.node(body, true)
	if !rd.ok {
		return nil, rd.why
	}
	for _, r := range rd.reads {
		if r.base == 'v' && rd.vars[r.vr] != partialVar {
			return nil, "reads a variable from outside"
		}
	}
	if rd.reads == nil {
		rd.reads = []read{}
	}
	return rd.reads, ""
}

// purelyHeld says why a live Pure component can't be kept as the browser
// has it; "" when it can.
func (cx *trackCtx) purelyHeld(tag string) string {
	ct := cx.comps[tag]
	switch {
	case ct.layout || ct.base != nil:
		return "embeds another component"
	case hasDeferred(ct.typ):
		return "has a deferred method"
	}
	for i := range ct.typ.NumField() {
		f := ct.typ.Field(i)
		if f.Type != pureT && f.Type != urlType && injectedField(f) {
			return "has the field " + f.Name + ", which isn't its own"
		}
		if f.Type.Implements(streamerT) || reflect.PointerTo(f.Type).Implements(streamerT) {
			return "streams " + f.Name
		}
	}
	root := cx.orig["x-"+tag+":live"]
	if root == nil {
		return "has no template"
	}
	rd := &reader{declared: map[string]bool{}, ok: true, pure: cx.pure, cx: cx, logged: true}
	rd.node(root, true)
	return rd.why
}

var streamerT = reflect.TypeFor[streamer]()

// pureHash hashes everything a draw of a Pure component depends on but the
// calls it makes: its fields, its attributes, and what its slots read of
// their caller, whose data is root.
func (s *templateSet) pureHash(ct *componentType, sv reflect.Value, comp *Component, slots []slotEntry, root, dot any) (reuseKey, bool) {
	none := reuseKey{}
	f, err := frameOf(root)
	if err != nil {
		return none, false
	}
	h := newDigest()
	defer h.free()
	h.text(s.id)
	h.text(ct.tag)
	h.tag(0)
	h.num(uint64(comp.load.changes))
	asOf := map[int]*argSlot{}
	for _, as := range ct.argSlots {
		asOf[as.index] = as
	}
	for i := range sv.NumField() {
		f := ct.typ.Field(i)
		if f.Anonymous && (f.Type == componentT || f.Type == liveComponentT || f.Type == pureT) {
			continue
		}
		as := asOf[i]
		switch {
		case as == nil:
			if !hashValue(h, sv.Field(i), 0, nil) {
				return none, false
			}
		case as.repeated:
			rows := sv.Field(i)
			h.num(uint64(rows.Len()))
			for j := range rows.Len() {
				for k := range rows.Index(j).NumField() {
					if k != as.slot && !hashValue(h, rows.Index(j).Field(k), 0, nil) {
						return none, false
					}
				}
			}
		}
	}
	for _, a := range comp.extra {
		h.text(a.name)
		h.tag(0)
		if !hashValue(h, reflect.ValueOf(a.value), 0, nil) {
			return none, false
		}
	}
	plain := dot
	if sc, ok := dot.(slotScope); ok {
		plain = sc.dot
		if !hashValue(h, reflect.ValueOf(sc.vars), 0, nil) {
			return none, false
		}
	}
	for _, e := range slots {
		if !hashValue(h, reflect.ValueOf(e.vars), 0, nil) || !s.slotHash(h, f, e, root, plain) {
			return none, false
		}
	}
	return h.key(), true
}

// slotHash writes what a Slot[T]'s content reads of its caller, whose
// frame is f: its $ is root and its dot is dot.
func (s *templateSet) slotHash(h *digest, f *frame, e slotEntry, root, dot any) bool {
	reads, ok := s.slotReads[e.tmpl]
	if !ok {
		return false
	}
	h.text(e.tmpl)
	h.tag(0)
	for _, r := range reads {
		base := root
		switch r.base {
		case '.':
			base = dot
		case 'v':
			base = lvArg(root)
		}
		if len(r.path) > 0 {
			if _, waits := f.slots[r.path[0]]; waits && (r.base == '$' || r.base == '.' && f.owns(base)) {
				return false // a slot of the caller's own, not drawn yet
			}
		}
		v, ok := follow(reflect.ValueOf(base), r.path)
		if !ok || !hashValue(h, v, 0, nil) {
			return false
		}
	}
	return true
}
