package live

import (
	"bytes"
	"encoding/json"
	"fmt"
	"html/template"
	"io"
	"math/bits"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"text/template/parse"
)

// Render trees. After html/template has escaped the templates, every
// {{action}}, {{range}}/{{if}}/{{with}} and live component is wrapped in
// markers, so a render's output says which parts the template fixes
// (statics) and which it computed (dynamics). The session keeps the trees
// the browser holds and sends only what changed in them.
const (
	mDyn      = "\x00d" // a dynamic: an action's output
	mDynEnd   = "\x00e"
	mBlock    = "\x00b" // a block: range, if or with
	mBlockEnd = "\x00f"
	mItem     = "\x00i" // one item of a block: an iteration or a branch
	mItemEnd  = "\x00j"
	mInst     = "\x00c" // a live component: followed by its id and \x00
	mInstEnd  = "\x00k"
	mInstHeld = "\x00g" // a live component the browser holds as is: its id, \x00, then mInstEnd
)

// dispatch is the one template executed directly: html/template escapes
// it, and with it everything it may call, exactly once. It is a tree of
// yes-or-no steps down to the template asked for, by the bits of its
// number, so finding one costs the same in an app of ten templates and of
// a thousand.
const dispatch = "$lv"

type lvCall struct {
	D                                                                    any
	On                                                                   bool
	B0, B1, B2, B3, B4, B5, B6, B7, B8, B9, B10, B11, B12, B13, B14, B15 bool
}

// maxDispatch is how many templates lvCall's bits tell apart.
const maxDispatch = 1 << 16

// dispatched maps a template set to how its templates run.
var dispatched sync.Map // *template.Template -> *compiledSet

func callTo(n int, data any) *lvCall {
	bit := func(i int) bool { return n>>i&1 == 1 }
	return &lvCall{D: data, On: true, B0: bit(0), B1: bit(1), B2: bit(2), B3: bit(3), B4: bit(4), B5: bit(5), B6: bit(6), B7: bit(7),
		B8: bit(8), B9: bit(9), B10: bit(10), B11: bit(11), B12: bit(12), B13: bit(13), B14: bit(14), B15: bit(15)}
}

// dispatchTree writes the steps to names, whose numbers differ in the
// bits below bit.
func dispatchTree(b *strings.Builder, names []string, bit int) {
	if bit == 0 {
		b.WriteString(`{{template ` + quote(names[0]) + ` .D}}`)
		return
	}
	bit--
	if len(names) <= 1<<bit {
		dispatchTree(b, names, bit)
		return
	}
	fmt.Fprintf(b, "{{if .B%d}}", bit)
	dispatchTree(b, names[1<<bit:], bit)
	b.WriteString(`{{else}}`)
	dispatchTree(b, names[:1<<bit], bit)
	b.WriteString(`{{end}}`)
}

// prepare escapes the set through the dispatch template and marks the
// escaped trees.
func prepare(t *template.Template, tracking bool, pure map[string]bool, comps map[string]*componentType, funcs map[string]reflect.Value) (*trackCtx, error) {
	var names []string
	for _, tt := range t.Templates() {
		n := tt.Name()
		if n == "" || n == dispatch || tt.Tree == nil || tt.Tree.Root == nil || strings.HasSuffix(n, ".html") && isBlank(tt.Tree.Root) {
			continue
		}
		names = append(names, n)
	}
	if len(names) > maxDispatch {
		return nil, fmt.Errorf("live: %d templates; at most %d", len(names), maxDispatch)
	}
	numbers := make(map[string]int, len(names))
	for i, n := range names {
		numbers[n] = i
	}
	set := &compiledSet{t: t, numbers: numbers, funcs: funcs, progs: map[string]*program{}}
	dispatched.Store(t, set)
	var b strings.Builder
	b.WriteString(`{{define "` + dispatch + `"}}{{if .On}}`)
	if len(names) > 0 {
		dispatchTree(&b, names, bits.Len(uint(len(names)-1)))
	}
	b.WriteString(`{{end}}{{end}}`)
	if _, err := t.New(dispatch).Parse(b.String()); err != nil {
		return nil, err
	}
	// Executing it turned off runs nothing, but escapes everything.
	if err := t.ExecuteTemplate(io.Discard, dispatch, &lvCall{}); err != nil {
		return nil, err
	}
	for _, tt := range t.Templates() {
		if tt.Name() == dispatch || tt.Tree == nil || tt.Tree.Root == nil {
			continue
		}
		markList(tt.Tree.Root, "")
		if _, ok := numbers[tt.Name()]; ok && compileTemplates {
			set.progs[tt.Name()] = &program{name: tt.Name(), set: set, tree: tt.Tree}
		}
	}
	if !tracking {
		return nil, nil
	}
	cx := newTrackCtx(t, comps, pure)
	for _, tt := range t.Templates() {
		if tt.Name() == dispatch || tt.Tree == nil || tt.Tree.Root == nil {
			continue
		}
		tracker{pure: pure, cx: cx, tree: tt.Tree}.track(tt.Tree.Root)
	}
	return cx, nil
}

func quote(s string) string { return fmt.Sprintf("%q", s) }

func isBlank(l *parse.ListNode) bool {
	for _, n := range l.Nodes {
		if t, ok := n.(*parse.TextNode); !ok || len(bytes.TrimSpace(t.Text)) > 0 {
			return false
		}
	}
	return true
}

func text(s string) *parse.TextNode {
	return &parse.TextNode{NodeType: parse.NodeText, Text: []byte(s)}
}

// markList wraps the nodes of a list in markers. closers is what a
// {{break}} or {{continue}} here must write to close the markers open
// since its range's item began.
func markList(l *parse.ListNode, closers string) {
	if l == nil {
		return
	}
	out := make([]parse.Node, 0, len(l.Nodes)*3)
	for _, n := range l.Nodes {
		switch n := n.(type) {
		case *parse.ActionNode:
			if len(n.Pipe.Decl) > 0 || isMarkerCall(n) {
				out = append(out, n) // a declaration writes nothing
				continue
			}
			out = append(out, text(mDyn), n, text(mDynEnd))
		case *parse.TemplateNode:
			out = append(out, text(mDyn), n, text(mDynEnd))
		case *parse.IfNode:
			inner := ""
			if closers != "" {
				inner = mItemEnd + mBlockEnd + closers
			}
			markItem(n.List, inner)
			markItem(n.ElseList, inner)
			out = append(out, text(mBlock), n, text(mBlockEnd))
		case *parse.RangeNode:
			if x := streamRange(n); x != nil {
				out = append(out, streamMarker(x))
			}
			markItem(n.List, mItemEnd)
			markItem(n.ElseList, "")
			out = append(out, text(mBlock), n, text(mBlockEnd))
		case *parse.WithNode:
			inner := ""
			if closers != "" {
				inner = mItemEnd + mBlockEnd + closers
			}
			markItem(n.List, inner)
			markItem(n.ElseList, inner)
			out = append(out, text(mBlock), n, text(mBlockEnd))
		case *parse.BreakNode, *parse.ContinueNode:
			// The iteration ends here: close what is open in it first.
			out = append(out, text(closers), n)
		default:
			out = append(out, n)
		}
	}
	l.Nodes = out
}

func markItem(l *parse.ListNode, closers string) {
	if l == nil {
		return
	}
	markList(l, closers)
	l.Nodes = append(append([]parse.Node{text(mItem)}, l.Nodes...), text(mItemEnd))
}

// isMarkerCall is {{lvC $}} or {{lvE}}, which write markers themselves.
func isMarkerCall(n *parse.ActionNode) bool {
	if len(n.Pipe.Cmds) == 0 || len(n.Pipe.Cmds[0].Args) == 0 {
		return false
	}
	id, ok := n.Pipe.Cmds[0].Args[0].(*parse.IdentifierNode)
	return ok && (id.Ident == "lvC" || id.Ident == "lvE" || id.Ident == "lvBody")
}

// executeTo runs template name.
func executeTo(t *template.Template, w io.Writer, name string, data any) error {
	known, _ := dispatched.Load(t)
	set, _ := known.(*compiledSet)
	if set == nil {
		return fmt.Errorf("html/template: no such template %q", name)
	}
	if _, ok := set.numbers[name]; !ok {
		return fmt.Errorf("html/template: no such template %q", name)
	}
	return explainNil(set.execute(w, name, data))
}

var drawings = sync.Pool{New: func() any { return new(bytes.Buffer) }}

// draw is what template name draws of data: what it had drawn, when there
// is an error.
func draw(t *template.Template, name string, data any) (string, error) {
	b := drawings.Get().(*bytes.Buffer)
	b.Reset()
	err := executeTo(t, b, name, data)
	out := b.String()
	if b.Cap() <= 1<<20 { // a huge page's isn't kept
		drawings.Put(b)
	}
	return out, err
}

// stripMarkers is a render's plain HTML.
func stripMarkers(s string) string {
	k := strings.IndexByte(s, 0)
	if k < 0 {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	for ; k >= 0 && k+1 < len(s); k = strings.IndexByte(s, 0) {
		b.WriteString(s[:k])
		c := s[k+1]
		s = s[k+2:]
		if c == 'c' || c == 'h' || c == 's' || c == 't' {
			if end := strings.IndexByte(s, 0); end >= 0 {
				s = s[end+1:]
			}
		}
	}
	b.WriteString(s)
	return b.String()
}

// The tree a render builds. A dynamic is a string (markup), a *tframe
// (a nested frame), a *tblock (a block's items) or a tref (a live
// component, whose tree is kept by its id).
type tframe struct {
	s    []string
	d    []any
	sid  int    // statics id + 1, once looked up
	ikey string // item key, once read
	ikd  bool   // ikey was read
	dep  uint64 // the dependency hash it was rendered from (track.go)
	keep uint64 // kept: the browser's part of this dependency hash stands
	held *hframe
}

type tblock struct {
	items  []*tframe
	stream *streamOps // a stream's block: items to add, kept by the browser
	dep    uint64
	keep   uint64
	held   *hblock
}

type tref string

// parseTree reads a marked render into the tree of its root and the
// trees of the live components it rendered (by id, in render order).
func parseTree(out string) (root *tframe, insts map[string]*tframe, order []string) {
	p := &treeParser{src: out, insts: map[string]*tframe{}}
	root = p.frame()
	return root, p.insts, p.order
}

type treeParser struct {
	src   string
	i     int
	insts map[string]*tframe
	order []string
	ops   *streamOps // read, for the block that follows
}

// frame reads text and dynamics up to a closing marker (left unread).
func (p *treeParser) frame() *tframe {
	f := &tframe{}
	var cur strings.Builder
	push := func(d any) {
		f.s = append(f.s, cur.String())
		cur.Reset()
		f.d = append(f.d, d)
	}
	for p.i < len(p.src) {
		k := strings.IndexByte(p.src[p.i:], 0)
		if k < 0 || p.i+k+1 >= len(p.src) {
			cur.WriteString(p.src[p.i:])
			p.i = len(p.src)
			break
		}
		cur.WriteString(p.src[p.i : p.i+k])
		p.i += k
		switch p.src[p.i+1] {
		case 'e', 'f', 'j', 'k':
			f.s = append(f.s, cur.String())
			return f
		case 'd':
			p.i += 2
			inner := p.frame()
			p.expect('e')
			push(collapse(inner))
		case 't':
			end := strings.IndexByte(p.src[p.i+2:], 0)
			if end < 0 {
				p.i = len(p.src)
				continue
			}
			ops := &streamOps{}
			if json.Unmarshal([]byte(p.src[p.i+2:p.i+2+end]), ops) == nil {
				p.ops = ops
			}
			p.i += 2 + end + 1
		case 'b':
			p.i += 2
			b := &tblock{stream: p.ops}
			p.ops = nil
			switch k, h := p.hash(); k {
			case 'h':
				b.dep = h
			case 's':
				b.keep = h
				p.skipTo('f')
				push(b)
				continue
			}
			for p.i+1 < len(p.src) && p.src[p.i] == 0 && p.src[p.i+1] == 'i' {
				p.i += 2
				b.items = append(b.items, p.frame())
				p.expect('j')
			}
			p.skipTo('f')
			push(b)
		case 'c':
			end := strings.IndexByte(p.src[p.i+2:], 0)
			if end < 0 {
				p.i = len(p.src)
				continue
			}
			id := p.src[p.i+2 : p.i+2+end]
			p.i += 2 + end + 1
			inner := p.frame()
			p.expect('k')
			if _, dup := p.insts[id]; !dup {
				p.order = append(p.order, id)
			}
			p.insts[id] = inner
			push(tref(id))
		case 'g':
			end := strings.IndexByte(p.src[p.i+2:], 0)
			if end < 0 {
				p.i = len(p.src)
				continue
			}
			id := p.src[p.i+2 : p.i+2+end]
			p.i += 2 + end + 1
			p.expect('k')
			push(tref(id))
		case 'h', 's':
			k, h := p.hash()
			if k == 'h' {
				f.dep = h
			} else {
				f.keep = h
			}
		default:
			cur.WriteByte(0)
			p.i++
		}
	}
	f.s = append(f.s, cur.String())
	return f
}

// hash reads a dependency or keep marker at the cursor: its kind and hash,
// or 0 when there is none.
func (p *treeParser) hash() (byte, uint64) {
	if p.i+19 > len(p.src) || p.src[p.i] != 0 || (p.src[p.i+1] != 'h' && p.src[p.i+1] != 's') || p.src[p.i+18] != 0 {
		return 0, 0
	}
	h, err := strconv.ParseUint(p.src[p.i+2:p.i+18], 16, 64)
	if err != nil {
		return 0, 0
	}
	k := p.src[p.i+1]
	p.i += 19
	return k, h
}

func (p *treeParser) expect(c byte) {
	if p.i+1 < len(p.src) && p.src[p.i] == 0 && p.src[p.i+1] == c {
		p.i += 2
	}
}

// skipTo moves past the next marker c, dropping what an unbalanced
// render left before it.
func (p *treeParser) skipTo(c byte) {
	for p.i+1 < len(p.src) {
		if p.src[p.i] == 0 && p.src[p.i+1] == c {
			p.i += 2
			return
		}
		p.i++
	}
}

// collapse makes a dynamic's frame plain markup when it holds none, and
// the frame it holds when it is nothing but that.
func collapse(f *tframe) any {
	if len(f.d) == 0 {
		return f.s[0]
	}
	if len(f.d) == 1 && f.s[0] == "" && f.s[1] == "" {
		switch d := f.d[0].(type) {
		case *tframe, tref:
			return d
		}
	}
	return f
}

// html writes a tree's markup, each component's from its own tree.
func treeHTML(b *strings.Builder, n any, insts map[string]*tframe) {
	switch n := n.(type) {
	case string:
		b.WriteString(n)
	case *tframe:
		for i, s := range n.s {
			b.WriteString(s)
			if i < len(n.d) {
				treeHTML(b, n.d[i], insts)
			}
		}
	case *tblock:
		for _, it := range n.items {
			treeHTML(b, it, insts)
		}
	case tref:
		if t := insts[string(n)]; t != nil {
			treeHTML(b, t, insts)
		}
	}
}

func htmlOf(n any, insts map[string]*tframe) string {
	var b strings.Builder
	treeHTML(&b, n, insts)
	return b.String()
}

// hasRefs reports whether a tree renders another component.
func hasRefs(n any) bool {
	switch n := n.(type) {
	case tref:
		return true
	case *tframe:
		for _, d := range n.d {
			if hasRefs(d) {
				return true
			}
		}
	case *tblock:
		for _, it := range n.items {
			if hasRefs(it) {
				return true
			}
		}
	}
	return false
}
