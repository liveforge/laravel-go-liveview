package live

import (
	"fmt"
	"html/template"
	"math"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"text/template/parse"
)

// Change tracking. When the templates load, each {{range}}, {{if}} and
// {{with}} that is not inside a range body, and each item of such a
// range, is wrapped in a check:
//
//	{{$lvk := lvSkip $ <id> . $vars...}}{{$lvk}}{{if lvRun $lvk}}…{{end}}
//
// lvSkip hashes what the part reads (fields of the dot or of $, and the
// variables from outside it, found by walking its parse tree). When the
// browser already holds that part as rendered from the same values, it
// writes a keep marker and the part does not run; otherwise it writes the
// hash, kept with the part for the next event. A part that calls a
// function other than the pure built-ins, or another template, is never
// wrapped. The diff checks that a kept part stands where the browser
// holds it; when it doesn't, the instance renders again in full.
const (
	mDep  = "\x00h" // a part's dependency hash: 16 hex digits and \x00
	mKeep = "\x00s" // a kept part, by its dependency hash
)

// read is a value a part depends on: a path of fields from the dot, $
// or a variable.
type read struct {
	base byte // '.', '$' or 'v'
	vr   int  // the variable's index among the call's arguments
	path []string
	// eq says the part only reads whether this value equals the next
	// read's: of a table whose rows compare their id with the selected
	// one, only the two rows whose answer changed run again.
	eq bool
}

type partInfo struct {
	reads  []read
	reuse  bool // an item that draws components: see reuse.go
	parent int  // for an item: its range's part; -1 for a block
}

var htmlType = reflect.TypeFor[template.HTML]()

var parts = struct {
	sync.RWMutex
	list  []partInfo
	byKey map[string]int
}{byKey: map[string]int{}}

// addPart registers a part, by its source: templates parsed again (as in
// Dev) reuse the ids of the parts they had, so the registry stays bounded.
func addPart(p partInfo, src []parse.Node) int {
	var b strings.Builder
	b.WriteString(strconv.Itoa(p.parent))
	for _, n := range src {
		b.WriteByte(0)
		b.WriteString(n.String())
	}
	key := b.String()
	parts.Lock()
	defer parts.Unlock()
	if id, ok := parts.byKey[key]; ok {
		return id
	}
	parts.list = append(parts.list, p)
	parts.byKey[key] = len(parts.list) - 1
	return len(parts.list) - 1
}

func part(i int) partInfo {
	parts.RLock()
	defer parts.RUnlock()
	return parts.list[i]
}

// pure are the functions a tracked part may call: their output depends
// on their arguments only.
var pure = map[string]bool{
	"and": true, "or": true, "not": true, "len": true, "index": true, "slice": true,
	"eq": true, "ne": true, "lt": true, "le": true, "gt": true, "ge": true,
	"print": true, "printf": true, "println": true, "html": true, "js": true, "urlquery": true,
	"json": true, "list": true, "dict": true, "dump": true, "bind": true, "event": true,
	// The caller's scope for events in a slot: fixed by where the part
	// stands, which a kept part's check holds to.
	"liveScope": true, "liveScopeAttr": true,
	// A component's props for its script: read from the component alone.
	"lvProps": true,
	// Bound attributes (:name, :class, v-bind): their arguments only.
	"lvBind": true, "lvClass": true, "lvSpread": true,
	// A form's method worked out at render: its argument's value.
	"lvFormMethod": true, "lvMethodField": true,
	// Whether a component with a show State is drawn: its argument's value.
	"lvShown": true,
	// Go syntax's operators.
	"lvAdd": true, "lvSub": true, "lvMul": true, "lvDiv": true, "lvMod": true, "lvNeg": true, "lvIf": true,
}

// reads walks a part's nodes for what it reads. ok is false when the part
// can't be tracked, and why says why.
type reader struct {
	reads    []read
	vars     []string        // outside variables read, by first use
	declared map[string]bool // variables the part declares
	ok       bool
	why      string
	pure     map[string]bool // the engine's pure functions besides the built-in ones
	cx       *trackCtx       // the set's components, for a component call; nil: none is tracked
	lvd      bool            // the template declares $lvd (passRender)
	ranges   int             // ranges the walk is inside
	brk      bool            // a break of the range around the part
	logged   bool            // the calls it makes are noted as it draws (pure.go)
}

func (rd *reader) fail(why string) {
	if rd.ok {
		rd.ok, rd.why = false, why
	}
}

func (rd *reader) use(base byte, name string, path []string) {
	r := read{base: base, path: path}
	if base == 'v' {
		r.vr = -1
		for i, v := range rd.vars {
			if v == name {
				r.vr = i
			}
		}
		if r.vr < 0 {
			rd.vars = append(rd.vars, name)
			r.vr = len(rd.vars) - 1
		}
	}
	rd.reads = append(rd.reads, r)
}

func (rd *reader) node(n parse.Node, dot bool) {
	if !rd.ok || n == nil {
		return
	}
	switch n := n.(type) {
	case *parse.ListNode:
		if n != nil {
			for _, c := range n.Nodes {
				rd.node(c, dot)
			}
		}
	case *parse.BreakNode:
		if rd.ranges == 0 {
			rd.brk = true
		}
	case *parse.TextNode, *parse.CommentNode, *parse.ContinueNode,
		*parse.BoolNode, *parse.NumberNode, *parse.StringNode, *parse.NilNode:
	case *parse.ActionNode:
		rd.pipe(n.Pipe, dot)
	case *parse.IfNode:
		rd.pipe(n.Pipe, dot)
		rd.node(n.List, dot)
		rd.node(n.ElseList, dot)
	case *parse.WithNode:
		rd.pipe(n.Pipe, dot)
		rd.node(n.List, false) // the dot is the pipe's value, read above
		rd.node(n.ElseList, dot)
	case *parse.RangeNode:
		rd.pipe(n.Pipe, dot)
		rd.ranges++
		rd.node(n.List, false)
		rd.ranges--
		rd.node(n.ElseList, dot)
	case *parse.PipeNode:
		rd.pipe(n, dot)
	case *parse.DotNode:
		if dot {
			rd.use('.', "", nil)
		}
	case *parse.FieldNode:
		if dot {
			rd.use('.', "", n.Ident)
		}
	case *parse.VariableNode:
		name := n.Ident[0]
		switch {
		case name == "$":
			rd.use('$', "", n.Ident[1:])
		case rd.declared[name]:
		default:
			rd.use('v', name, n.Ident[1:])
		}
	case *parse.ChainNode:
		rd.node(n.Node, dot) // its fields read into that value, hashed whole
	case *parse.IdentifierNode:
		switch {
		case pure[n.Ident] || rd.pure[n.Ident] || strings.HasPrefix(n.Ident, "_html_template_"):
		case n.Ident == "slotDot" || n.Ident == "slotArg" || n.Ident == "slotVar":
			rd.fail("") // a slot's own body, tracked inside
		case rd.logged && (n.Ident == "lvCtx" || n.Ident == "lvMethod"):
		case n.Ident == "lvMethod":
			rd.fail("calls a method of the page")
		case n.Ident == "lvDefer":
			rd.fail("reads a deferred method")
		case n.Ident == "lvSlotList" || n.Ident == "lvSlotAppend":
			// Gathering a slot tag's :for rows, for a call that takes them.
			rd.fail("gathers the rows of a slot tag's :for, for a component that takes a Slot[T]")
		case rootFuncs[n.Ident]:
			rd.fail("uses " + n.Ident)
		default:
			rd.fail("calls " + n.Ident + ", which isn't pure (Config.PureFuncs)")
		}
	case *parse.TemplateNode:
		rd.template(n, dot)
	default: // anything new
		rd.fail("has a " + fmt.Sprintf("%T", n))
	}
}

func (rd *reader) pipe(p *parse.PipeNode, dot bool) {
	if p == nil {
		return
	}
	for _, c := range p.Cmds {
		if rd.deferRead(c, dot) || rd.stateRead(c, dot) {
			continue
		}
		at := len(rd.reads)
		args := c.Args
		if len(args) > 1 && finds(args[0], rd.logged) {
			args = args[2:] // $ finds the render, and isn't read
		}
		for _, a := range args {
			rd.node(a, dot)
		}
		if len(c.Args) == 3 && len(rd.reads) == at+2 && !rd.reads[at].eq {
			if id, ok := c.Args[0].(*parse.IdentifierNode); ok && (id.Ident == "eq" || id.Ident == "ne") && isPath(c.Args[1]) && isPath(c.Args[2]) {
				rd.reads[at].eq = true
			}
		}
	}
	for _, v := range p.Decl {
		if p.IsAssign && !rd.declared[v.Ident[0]] {
			rd.fail("sets " + v.Ident[0] + ", declared outside it") // a skipped part wouldn't
		}
		rd.declared[v.Ident[0]] = true
	}
}

// finds reports whether fn is a function whose first argument, $, only
// finds the render it is in.
func finds(fn parse.Node, logged bool) bool {
	id, ok := fn.(*parse.IdentifierNode)
	return ok && (id.Ident == "liveScope" || id.Ident == "liveScopeAttr" || logged && (id.Ident == "lvCtx" || id.Ident == "lvMethod"))
}

// isPath reports whether n is a value read as it is: the dot, a field or
// a variable, not a call that makes another of it.
func isPath(n parse.Node) bool {
	switch n.(type) {
	case *parse.DotNode, *parse.FieldNode, *parse.VariableNode:
		return true
	}
	return false
}

// equal compares two plain values as the template's eq does; ok is false
// for what it leaves to the values themselves.
func equal(a, b reflect.Value) (same, ok bool) {
	plain := func(v reflect.Value) reflect.Value {
		if v.IsValid() && v.Kind() == reflect.Interface {
			return v.Elem()
		}
		return v
	}
	a, b = plain(a), plain(b)
	if !a.IsValid() || !b.IsValid() {
		return false, false
	}
	switch {
	case a.CanInt() && b.CanInt():
		return a.Int() == b.Int(), true
	case a.CanUint() && b.CanUint():
		return a.Uint() == b.Uint(), true
	case a.Kind() == reflect.String && b.Kind() == reflect.String:
		return a.String() == b.String(), true
	case a.Kind() == reflect.Bool && b.Kind() == reflect.Bool:
		return a.Bool() == b.Bool(), true
	}
	return false, false
}

// stateRead reads passState's lvState x "Name" as the read x.Name it
// stands for: the State, whose value is hashed through it.
func (rd *reader) stateRead(c *parse.CommandNode, dot bool) bool {
	if len(c.Args) != 3 {
		return false
	}
	id, ok := c.Args[0].(*parse.IdentifierNode)
	name, ok2 := c.Args[2].(*parse.StringNode)
	if !ok || !ok2 || id.Ident != "lvState" {
		return false
	}
	return rd.readAt(c.Args[1], []string{name.Text}, dot)
}

// deferRead reads passDefer's lvDefer $ x "Name" as the read x.Name it
// stands for: a field's value is hashed, and a method's, which follow
// refuses, runs the part.
func (rd *reader) deferRead(c *parse.CommandNode, dot bool) bool {
	if len(c.Args) != 4 {
		return false
	}
	id, ok := c.Args[0].(*parse.IdentifierNode)
	name, ok2 := c.Args[3].(*parse.StringNode)
	if !ok || !ok2 || id.Ident != "lvDefer" && id.Ident != "lvSlot" {
		return false
	}
	return rd.readAt(c.Args[2], []string{name.Text}, dot)
}

// readAt reads path from the value of n: the dot, a field of it or a
// variable; false for another node.
func (rd *reader) readAt(n parse.Node, path []string, dot bool) bool {
	switch n := n.(type) {
	case *parse.DotNode:
		if dot {
			rd.use('.', "", path)
		}
	case *parse.FieldNode:
		if dot {
			rd.use('.', "", append(append([]string(nil), n.Ident...), path...))
		}
	case *parse.VariableNode:
		full := append(append([]string(nil), n.Ident[1:]...), path...)
		switch name := n.Ident[0]; {
		case name == "$":
			rd.use('$', "", full)
		case rd.declared[name]:
			// the part's own variable: what it holds is read already
		default:
			rd.use('v', name, full)
		}
	default:
		return false
	}
	return true
}

func (tr tracker) readsOf(nodes []parse.Node, declared []string) (*reader, bool) {
	rd := &reader{declared: map[string]bool{}, ok: true, pure: tr.pure, cx: tr.cx, lvd: tr.lvd()}
	for _, d := range declared {
		rd.declared[d] = true
	}
	for _, n := range nodes {
		rd.node(n, true)
	}
	return rd, rd.ok
}

// skipFuncs are the functions the wrappers call.
var skipFuncs = template.FuncMap{"lvSkip": lvSkip}

// lvMark is what lvSkip returns: the marker to write, held up to its
// capacity. Its length is what {{if}} tests: zero for a kept part, so one
// call both writes the marker and decides whether the part runs.
type lvMark []byte

func (m lvMark) String() string {
	if cap(m) == 1 {
		return "" // noMark: no hash, the part runs
	}
	return string(m[:cap(m)])
}

var noMark = lvMark(make([]byte, 1, 1)[:1:1])

// wrapper is a part's check, around body.
func wrapper(id int, vars []string, body []parse.Node) []parse.Node {
	src := `{{if $lvk := lvSkip $ ` + strconv.Itoa(id) + ` .}}{{$lvk}}{{else}}{{$lvk}}{{end}}`
	trees, err := parse.Parse("lv", src, "{{", "}}", map[string]any(skipFuncs))
	if err != nil {
		panic(err) // a fixed template
	}
	n := trees["lv"].Root.Nodes[0].(*parse.IfNode)
	call := n.Pipe.Cmds[0]
	for _, v := range vars {
		call.Args = append(call.Args, &parse.VariableNode{NodeType: parse.NodeVariable, Ident: []string{v}})
	}
	n.List.Nodes = append(n.List.Nodes, body...)
	return []parse.Node{n}
}

// tracker wraps the parts of an engine's templates; pure is the engine's
// own pure functions (Config.PureFuncs). cx, when set, lets a part call a
// pure component, and collects why the parts that can't be tracked can't.
type tracker struct {
	pure map[string]bool
	cx   *trackCtx
	tree *parse.Tree // the template being tracked, for the report
}

// lvd says the template being tracked declares $lvd.
func (tr tracker) lvd() bool {
	if tr.tree == nil || tr.tree.Root == nil {
		return false
	}
	for _, n := range tr.tree.Root.Nodes {
		if a, ok := n.(*parse.ActionNode); ok && isDeclArg(a) {
			return true
		}
	}
	return false
}

// untracked notes a part that runs on every render, and why.
func (tr tracker) untracked(n parse.Node, why string) {
	if tr.cx == nil || tr.tree == nil || why == "" {
		return
	}
	loc, _ := tr.tree.ErrorContext(n)
	tr.cx.report = append(tr.cx.report, loc+": "+why)
}

// track wraps the parts of a marked list that change tracking can skip.
// It runs after markList, on lists outside any range body.
func (tr tracker) track(l *parse.ListNode) {
	if l == nil {
		return
	}
	out := make([]parse.Node, 0, len(l.Nodes))
	for i := 0; i < len(l.Nodes); i++ {
		n := l.Nodes[i]
		// markList left each block as mBlock, the node, mBlockEnd.
		if t, ok := n.(*parse.TextNode); ok && string(t.Text) == mBlock && i+2 < len(l.Nodes) {
			blk := l.Nodes[i+1]
			out = append(out, n)
			if rd, ok := tr.readsOf([]parse.Node{blk}, nil); ok {
				id := addPart(partInfo{reads: rd.reads, parent: -1}, []parse.Node{blk})
				if r, isRange := blk.(*parse.RangeNode); isRange {
					tr.trackItems(r, id)
				} else {
					tr.trackInner(blk)
				}
				out = append(out, wrapper(id, rd.vars, []parse.Node{blk})...)
			} else {
				tr.untracked(blk, rd.why)
				tr.trackInner(blk)
				out = append(out, blk)
			}
			out = append(out, l.Nodes[i+2])
			i += 2
			continue
		}
		out = append(out, n)
	}
	l.Nodes = out
}

// trackInner tracks inside an if or with that isn't tracked whole.
func (tr tracker) trackInner(n parse.Node) {
	switch n := n.(type) {
	case *parse.IfNode:
		tr.track(n.List)
		tr.track(n.ElseList)
	case *parse.WithNode:
		tr.track(n.List)
		tr.track(n.ElseList)
	case *parse.RangeNode:
		tr.track(n.ElseList)
	}
}

// trackItems wraps each iteration of a tracked range: its body sits
// between mItem and mItemEnd.
func (tr tracker) trackItems(r *parse.RangeNode, parent int) {
	l := r.List
	if l == nil || len(l.Nodes) < 2 {
		return
	}
	body := l.Nodes[1 : len(l.Nodes)-1]
	// The range's own variables are outside the item: passed like any other.
	// A kept item doesn't run, so it can't break the range.
	rd, ok := tr.readsOf(body, nil)
	if !ok || rd.brk {
		if !ok {
			tr.untracked(r, "each item "+rd.why)
		}
		tr.track(r.ElseList)
		return
	}
	id := addPart(partInfo{reads: rd.reads, parent: parent, reuse: drawsComponent(body)}, body)
	nodes := []parse.Node{l.Nodes[0]}
	nodes = append(nodes, wrapper(id, rd.vars, append([]parse.Node(nil), body...))...)
	nodes = append(nodes, l.Nodes[len(l.Nodes)-1])
	l.Nodes = nodes
	tr.track(r.ElseList)
}

// drawsComponent reports whether nodes call a component.
func drawsComponent(nodes []parse.Node) bool {
	found := false
	for _, n := range nodes {
		walk(n, true, func(n parse.Node, _ bool) { found = found || isIdent(n, "xnew") })
	}
	return found
}

// lvSkip is a part's check: a keep marker when the browser holds the part
// as rendered from the same values, else the hash to keep with it ("" when
// the values can't be hashed).
func lvSkip(root any, id int, dot any, vars ...any) lvMark {
	f, err := frameOf(root)
	if err != nil || f.r.s == nil {
		return noMark
	}
	m, _, _ := checkPart(f, root, id, dot, false, vars)
	return m
}

// checkPart is lvSkip for the template of f, whose $ is root; with key, it
// is also what finds the part among those drawn before, if ok.
func checkPart(f *frame, root any, id int, dot any, key bool, vars []any) (m lvMark, k reuseKey, ok bool) {
	r := f.r
	if r.unmarked > 0 {
		return noMark, k, false
	}
	p := part(id)
	h := newDigest()
	defer h.free()
	h.num(uint64(id))
	if r.occ == nil {
		r.occ = map[occKey]int{}
	}
	at := occKey{f.cid, id}
	occ := r.occ[at]
	if p.parent >= 0 {
		occ = r.occ[occKey{f.cid, p.parent}] // the range this item is in
	} else {
		occ++
		r.occ[at] = occ
	}
	value := func(rd read) (reflect.Value, bool) {
		if len(f.slots) > 0 && len(rd.path) > 0 && (rd.base == '$' || rd.base == '.' && f.owns(dot)) {
			if _, lazy := f.slots[rd.path[0]]; lazy {
				return reflect.Value{}, false // a slot not drawn yet: the part runs
			}
		}
		var base reflect.Value
		switch rd.base {
		case '.':
			base = reflect.ValueOf(dot)
		case '$':
			base = reflect.ValueOf(root)
		default:
			if rd.vr >= len(vars) {
				return reflect.Value{}, false
			}
			base = reflect.ValueOf(vars[rd.vr])
		}
		return follow(base, rd.path)
	}
	for i := 0; i < len(p.reads); i++ {
		v, ok := value(p.reads[i])
		if !ok {
			return noMark, k, false
		}
		if p.reads[i].eq {
			other, ok := value(p.reads[i+1])
			if !ok {
				return noMark, k, false
			}
			if same, ok := equal(v, other); ok {
				i++
				if same {
					h.tag(3)
				} else {
					h.tag(4)
				}
				continue
			}
		}
		if !hashValue(h, v, 0, nil) {
			return noMark, k, false
		}
	}
	if key {
		n := len(h.b)
		h.text(f.cid)
		h.tag(0)
		h.bool(len(r.slotLive) > 0 && r.slotLive[len(r.slotLive)-1]) // what liveScope says
		k, ok = h.key(), true
		h.b = h.b[:n]
	}
	h.num(uint64(occ))
	sum := h.Sum64()
	if sum == 0 {
		sum = 1 // 0 means "no hash"
	}
	m = make(lvMark, 19)
	m[0], m[1], m[18] = 0, 'h', 0
	const digits = "0123456789abcdef"
	for i := 0; i < 16; i++ {
		m[17-i] = digits[sum>>(4*i)&15]
	}
	inst := f.cid
	if inst == "" {
		inst = "c0"
	}
	if r.s.track && r.s.sh.deps[inst][sum] {
		m[1] = 's'
		return m[:0], k, ok
	}
	return m, k, ok
}

type occKey struct {
	cid string
	id  int
}

// follow walks a path of fields (or string map keys) from v, as the
// template does; ok is false at anything else, a method included.
func follow(v reflect.Value, path []string) (reflect.Value, bool) {
	for _, name := range path {
		for v.IsValid() && (v.Kind() == reflect.Pointer || v.Kind() == reflect.Interface) {
			if v.IsNil() {
				return reflect.Value{}, false
			}
			v = v.Elem()
		}
		switch v.Kind() {
		case reflect.Struct:
			idx := fieldIndex(v.Type(), name)
			if idx == nil {
				return reflect.Value{}, false
			}
			v = v.FieldByIndex(idx)
		case reflect.Map:
			if v.Type().Key().Kind() != reflect.String {
				return reflect.Value{}, false
			}
			v = v.MapIndex(reflect.ValueOf(name).Convert(v.Type().Key()))
		default:
			return reflect.Value{}, false
		}
	}
	return v, true
}

var fields sync.Map // fieldKey -> []int; nil when there's no such exported field

type fieldKey struct {
	t    reflect.Type
	name string
}

// fieldIndex is the index of t's exported field name, or nil.
func fieldIndex(t reflect.Type, name string) []int {
	k := fieldKey{t, name}
	if v, ok := fields.Load(k); ok {
		return v.([]int)
	}
	sf, ok := t.FieldByName(name)
	var idx []int
	if ok && sf.IsExported() {
		idx = sf.Index
	}
	fields.Store(k, idx)
	return idx
}

// hashValue writes v, followed deeply, into h; false for what can't be
// hashed (a func or a channel) or nests too deep.
func hashValue(h *digest, v reflect.Value, depth int, seen map[uintptr]bool) bool {
	if depth > 32 {
		return false
	}
	u64 := h.num
	if !v.IsValid() {
		h.tag(0)
		return true
	}
	switch v.Kind() {
	case reflect.Bool:
		if v.Bool() {
			h.tag(1)
		} else {
			h.tag(2)
		}
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		u64(uint64(v.Int()))
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		u64(v.Uint())
	case reflect.Float32, reflect.Float64:
		u64(math.Float64bits(v.Float()))
	case reflect.Complex64, reflect.Complex128:
		c := v.Complex()
		u64(math.Float64bits(real(c)))
		u64(math.Float64bits(imag(c)))
	case reflect.String:
		str := v.String()
		// Rendered HTML (a slot) holds its parts' markers: the same part is
		// a keep marker where the browser holds it and a dependency marker
		// in a full render, by the same hash. Read both as one.
		if v.Type() == htmlType && strings.Contains(str, mKeep) {
			str = strings.ReplaceAll(str, mKeep, mDep)
		}
		u64(uint64(len(str)))
		h.text(str)
	case reflect.Slice, reflect.Array:
		if v.Kind() == reflect.Slice && v.IsNil() {
			h.tag(0)
			return true
		}
		h.tag(1)
		u64(uint64(v.Len()))
		if v.Type().Elem().Kind() == reflect.Uint8 && v.Kind() == reflect.Slice {
			h.bytes(v.Bytes())
			return true
		}
		for i := 0; i < v.Len(); i++ {
			if !hashValue(h, v.Index(i), depth+1, seen) {
				return false
			}
		}
	case reflect.Map:
		if v.IsNil() {
			h.tag(0)
			return true
		}
		h.tag(1)
		u64(uint64(v.Len()))
		// Entries in any order: sum their own hashes.
		var sum reuseKey
		e := newDigest()
		defer e.free()
		it := v.MapRange()
		for it.Next() {
			e.b = e.b[:0]
			if !hashValue(e, it.Key(), depth+1, seen) || !hashValue(e, it.Value(), depth+1, seen) {
				return false
			}
			k := e.key()
			sum[0] += k[0]
			sum[1] += k[1]
		}
		u64(sum[0])
		u64(sum[1])
	case reflect.Struct:
		// A time by what it says, not its zone's whole history.
		if v.Type() == timeType {
			u64(v.Field(0).Uint())
			u64(uint64(v.Field(1).Int()))
			u64(uint64(v.Field(2).Pointer()))
			return true
		}
		// A State by its value: its cell also holds a version that every
		// assignment moves and its owner, which a render doesn't show.
		if isState(v.Type()) && v.CanInterface() {
			return hashValue(h, reflect.ValueOf(v.Interface().(stateValuer).stateValue()), depth+1, seen)
		}
		for i := 0; i < v.NumField(); i++ {
			if !hashValue(h, v.Field(i), depth+1, seen) {
				return false
			}
		}
	case reflect.Pointer:
		if v.IsNil() {
			h.tag(0)
			return true
		}
		if seen == nil {
			seen = map[uintptr]bool{}
		}
		p := v.Pointer()
		if seen[p] {
			u64(uint64(p))
			return true
		}
		seen[p] = true
		defer delete(seen, p)
		h.tag(3)
		return hashValue(h, v.Elem(), depth+1, seen)
	case reflect.Interface:
		if v.IsNil() {
			h.tag(0)
			return true
		}
		h.tag(1)
		u64(uint64(reflect.ValueOf(v.Elem().Type()).Pointer())) // types of two packages may share a name
		return hashValue(h, v.Elem(), depth+1, seen)
	default: // func, chan, unsafe pointer
		return v.IsNil()
	}
	return true
}
