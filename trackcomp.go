package live

import (
	"html/template"
	"reflect"
	"strings"
	"text/template/parse"
)

// Change tracking across component calls. A part that draws a stateless
// component can be kept like any other when the component's output
// depends on what the call passes it alone: its props, attributes and
// slot contents. The part then reads the props' values and what its
// slot contents read, and the component isn't drawn again while they
// stay the same. A component is pure when it
//
//   - is stateless, embeds no other component and takes no Slot[T];
//   - has no Init hook and no deferred method;
//   - has no field besides its props, slots and Attrs (an injected
//     service could change what it draws);
//   - has a template that reads its fields only (no method of its own)
//     and calls only pure functions and pure components.
type trackCtx struct {
	comps map[string]*componentType
	orig  map[string]*parse.ListNode // each template before tracking wrapped its parts
	pure  map[string]bool            // Config.PureFuncs
	memo  map[string]string          // tag, and " logged" -> why it isn't pure ("" when it is)
	// report is, in development, each part that runs on every render and
	// why: "file:line:col: why".
	report []string
}

func newTrackCtx(t *template.Template, comps map[string]*componentType, pure map[string]bool) *trackCtx {
	cx := &trackCtx{comps: comps, orig: map[string]*parse.ListNode{}, pure: pure, memo: map[string]string{}}
	for _, tt := range t.Templates() {
		if tt.Tree != nil && tt.Tree.Root != nil {
			cx.orig[tt.Name()] = tt.Tree.Root.CopyList()
		}
	}
	return cx
}

// componentMethods are the methods every component has, which its
// template may call: they depend on what the call passed.
var componentMethods = func() map[string]bool {
	m := map[string]bool{}
	pt := reflect.PointerTo(componentT)
	for i := 0; i < pt.NumMethod(); i++ {
		m[pt.Method(i).Name] = true
	}
	return m
}()

// template reads a {{template}} call: a pure component's, as written
// for a tag: {{template "x-tag" (xnew $ . "tag" "site" key value…)}}.
func (rd *reader) template(n *parse.TemplateNode, dot bool) {
	if rd.cx == nil || !strings.HasPrefix(n.Name, "x-") {
		rd.fail("calls the template " + n.Name)
		return
	}
	tag := strings.TrimPrefix(n.Name, "x-")
	ct := rd.cx.comps[tag]
	args := xnewArgs(n)
	if ct == nil || args == nil {
		rd.fail("calls the template " + n.Name)
		return
	}
	if why := rd.cx.impure(tag, rd.logged); why != "" {
		rd.fail("draws <" + ct.typ.Name() + ">, which " + why)
		return
	}
	// args[0] and args[1] are $ and the dot the slots run with: what
	// the slots read is read below, through them.
	for i := 4; i+1 < len(args); i += 2 {
		k, ok := args[i].(*parse.StringNode)
		if !ok {
			rd.fail("draws <" + ct.typ.Name() + "> with a computed attribute name")
			return
		}
		switch {
		case strings.HasPrefix(k.Text, "$slot:"):
			conds, names, ok := slotChoice(args[i+1])
			if !ok {
				rd.fail("draws <" + ct.typ.Name() + "> with a computed slot")
				return
			}
			// An :if chain's: its conditions, and every branch's reads.
			for _, c := range conds {
				rd.node(c, dot)
			}
			for _, name := range names {
				reads, why := rd.cx.slotReads(name, rd.logged)
				if why != "" {
					rd.fail("draws <" + ct.typ.Name() + "> with a slot that " + why)
					return
				}
				for _, r := range reads {
					if !rd.slotRead(r, args[1], dot) {
						rd.fail("draws <" + ct.typ.Name() + "> with a slot it can't follow")
						return
					}
				}
			}
		case strings.HasPrefix(k.Text, "$aslot:"), strings.HasPrefix(k.Text, "$aslots:"), strings.HasPrefix(k.Text, "$on:"):
			rd.fail("draws <" + ct.typ.Name() + "> with " + k.Text)
			return
		default: // $key, $extra:…, props
			rd.node(args[i+1], dot)
		}
	}
}

// slotChoice reads a $slot: value: a template's name, or an :if chain's
// choice of them, (or (and C1 "t1") … "tn"), with its conditions.
func slotChoice(n parse.Node) (conds []parse.Node, names []string, ok bool) {
	if s, ok := n.(*parse.StringNode); ok {
		return nil, []string{s.Text}, true
	}
	cmd := soleCmd(n)
	if cmd == nil || len(cmd.Args) < 2 || !isIdent(cmd.Args[0], "or") {
		return nil, nil, false
	}
	for _, a := range cmd.Args[1:] {
		if s, ok := a.(*parse.StringNode); ok {
			names = append(names, s.Text)
			continue
		}
		b := soleCmd(a)
		if b == nil || len(b.Args) != 3 || !isIdent(b.Args[0], "and") {
			return nil, nil, false
		}
		s, ok := b.Args[2].(*parse.StringNode)
		if !ok {
			return nil, nil, false
		}
		conds, names = append(conds, b.Args[1]), append(names, s.Text)
	}
	return conds, names, true
}

// soleCmd is the one command of a parenthesized pipeline, or nil.
func soleCmd(n parse.Node) *parse.CommandNode {
	p, ok := n.(*parse.PipeNode)
	if !ok || len(p.Decl) > 0 || len(p.Cmds) != 1 {
		return nil
	}
	return p.Cmds[0]
}

func isIdent(n parse.Node, name string) bool {
	id, ok := n.(*parse.IdentifierNode)
	return ok && id.Ident == name
}

// slotRead reads, in the caller, what a slot's read r reads: its dot is
// the caller's expression sdot, its $lvd (the caller's data) the
// caller's $lvd, or $ in a template without one.
func (rd *reader) slotRead(r slotRead, sdot parse.Node, dot bool) bool {
	if !r.dot {
		if rd.lvd {
			rd.use('v', partialVar, r.path)
		} else {
			rd.use('$', "", r.path)
		}
		return true
	}
	return rd.readAt(sdot, r.path, dot)
}

// xnewArgs are the arguments of a component call's xnew, or nil.
func xnewArgs(n *parse.TemplateNode) []parse.Node {
	if n.Pipe == nil || len(n.Pipe.Cmds) != 1 || len(n.Pipe.Cmds[0].Args) != 1 {
		return nil
	}
	p, ok := n.Pipe.Cmds[0].Args[0].(*parse.PipeNode)
	if !ok || len(p.Cmds) != 1 || len(p.Cmds[0].Args) < 5 {
		return nil
	}
	if id, ok := p.Cmds[0].Args[0].(*parse.IdentifierNode); !ok || id.Ident != "xnew" {
		return nil
	}
	return p.Cmds[0].Args[1:]
}

// impure says why the component tag isn't pure; "" when it is. logged
// says the calls it makes of context functions are noted as it draws, in
// something that is Pure (pure.go).
func (cx *trackCtx) impure(tag string, logged bool) string {
	key := tag
	if logged {
		key += " logged"
	}
	if why, ok := cx.memo[key]; ok {
		return why
	}
	cx.memo[key] = "draws itself" // a component inside itself: not tracked
	why := cx.checkComponent(tag, logged)
	cx.memo[key] = why
	return why
}

func (cx *trackCtx) checkComponent(tag string, logged bool) string {
	ct := cx.comps[tag]
	if ct == nil || ct == suspenseCT {
		return "isn't a plain component"
	}
	switch {
	case ct.live:
		return "is a live component"
	case ct.layout || ct.base != nil:
		return "embeds another component"
	case len(ct.argSlots) > 0:
		return "takes a Slot[T]"
	case hasDeferred(ct.typ):
		return "has a deferred method"
	}
	if _, ok := reflect.PointerTo(ct.typ).MethodByName("Init"); ok {
		return "has an Init hook"
	}
	if _, ok := reflect.PointerTo(ct.typ).MethodByName("Mount"); ok {
		return "has a Mount hook"
	}
	pure := isPure(ct.typ)
	for i := 0; i < ct.typ.NumField(); i++ {
		f := ct.typ.Field(i)
		if f.Anonymous && (f.Type == componentT || f.Type == pureT) {
			continue
		}
		if !f.IsExported() || injectedField(f) || f.Tag.Get("live") == "-" {
			return "has the field " + f.Name + ", which isn't a prop"
		}
	}
	root := cx.orig["x-"+tag]
	if root == nil {
		return "has no template"
	}
	rd := &reader{declared: map[string]bool{}, ok: true, pure: cx.pure, cx: cx, logged: logged}
	rd.node(root, true)
	if !rd.ok {
		return rd.why
	}
	for _, r := range rd.reads {
		if r.base == 'v' || len(r.path) == 0 {
			continue
		}
		name := r.path[0]
		if _, ok := ct.typ.FieldByName(name); !ok && !componentMethods[name] && !pure {
			return "calls its method " + name
		}
	}
	return ""
}

// slotRead is a read of a slot's body: of its dot (the caller's dot)
// or of $lvd (the caller's data).
type slotRead struct {
	dot  bool
	path []string
}

// slotReads is what the slot template name reads of its caller: a
// slot's body is {{$lvd := lvArg $}}{{range slotDot $}}…{{end}}, run
// with the caller's $ and dot. why is "" when it can be tracked.
func (cx *trackCtx) slotReads(name string, logged bool) ([]slotRead, string) {
	root := cx.orig[name]
	if root == nil {
		return nil, "isn't there"
	}
	rd := &reader{declared: map[string]bool{}, ok: true, pure: cx.pure, cx: cx, lvd: true, logged: logged}
	var body *parse.ListNode
	for _, n := range root.Nodes {
		switch n := n.(type) {
		case *parse.TextNode:
			continue
		case *parse.ActionNode:
			if isDeclArg(n) {
				continue
			}
			if isSlotVar(n) {
				// A variable of its caller, which the call passes: read there.
				rd.declared[n.Pipe.Decl[0].Ident[0]] = true
				continue
			}
		case *parse.RangeNode:
			if body == nil && isSlotDot(n.Pipe) {
				body = n.List
				continue
			}
		}
		return nil, "takes a value"
	}
	if body == nil {
		return nil, ""
	}
	rd.node(body, true)
	if !rd.ok {
		return nil, rd.why
	}
	var out []slotRead
	for _, r := range rd.reads {
		switch {
		case r.base == '.':
			out = append(out, slotRead{dot: true, path: r.path})
		case r.base == 'v' && rd.vars[r.vr] == partialVar:
			out = append(out, slotRead{path: r.path})
		default:
			return nil, "reads $ or a variable from outside"
		}
	}
	return out, ""
}

// isDeclArg is passRender's {{$lvd := lvArg $}}.
func isDeclArg(n *parse.ActionNode) bool {
	p := n.Pipe
	if p == nil || len(p.Decl) != 1 || p.Decl[0].Ident[0] != partialVar || len(p.Cmds) != 1 || len(p.Cmds[0].Args) != 2 {
		return false
	}
	id, ok := p.Cmds[0].Args[0].(*parse.IdentifierNode)
	return ok && id.Ident == "lvArg"
}

// isSlotVar is slotPrelude's {{$v := slotVar $ "v"}}.
func isSlotVar(n *parse.ActionNode) bool {
	p := n.Pipe
	if p == nil || len(p.Decl) != 1 || len(p.Cmds) != 1 || len(p.Cmds[0].Args) != 3 {
		return false
	}
	id, ok := p.Cmds[0].Args[0].(*parse.IdentifierNode)
	return ok && id.Ident == "slotVar"
}

func isSlotDot(p *parse.PipeNode) bool {
	if p == nil || len(p.Cmds) != 1 || len(p.Cmds[0].Args) != 2 {
		return false
	}
	id, ok := p.Cmds[0].Args[0].(*parse.IdentifierNode)
	return ok && id.Ident == "slotDot"
}

// holdFields says what a live component's render reads of it, when its
// render depends on that alone: the fields its template reads (by index)
// and no method, impure function or other live component. A parent's
// render then keeps the component as the browser holds it while those
// fields' values stay the same. why is "" when it can be held.
func (cx *trackCtx) holdFields(tag string) (fields [][]int, why string) {
	ct := cx.comps[tag]
	switch {
	case ct == nil || !ct.live:
		return nil, "isn't a live component"
	case ct.layout || ct.base != nil:
		return nil, "embeds another component"
	case len(ct.argSlots) > 0:
		return nil, "takes a Slot[T]"
	case hasDeferred(ct.typ):
		return nil, "has a deferred method"
	}
	root := cx.orig["x-"+tag+":live"]
	if root == nil {
		return nil, "has no template"
	}
	rd := &reader{declared: map[string]bool{}, ok: true, pure: cx.pure, cx: cx}
	rd.node(root, true)
	if !rd.ok {
		return nil, rd.why
	}
	seen := map[string]bool{}
	for _, r := range rd.reads {
		if r.base == 'v' && (r.vr < 0 || rd.vars[r.vr] != partialVar) {
			continue
		}
		if len(r.path) == 0 {
			return nil, "reads itself whole"
		}
		name := r.path[0]
		if seen[name] {
			continue
		}
		seen[name] = true
		f, ok := ct.typ.FieldByName(name)
		if !ok {
			if componentMethods[name] {
				continue
			}
			return nil, "calls its method " + name
		}
		if injectedField(f) || f.Tag.Get("live") == "-" {
			return nil, "reads " + name + ", which isn't its state"
		}
		if f.Type.Implements(reflect.TypeFor[streamer]()) || reflect.PointerTo(f.Type).Implements(reflect.TypeFor[streamer]()) {
			return nil, "streams " + name
		}
		fields = append(fields, f.Index)
	}
	return fields, ""
}
