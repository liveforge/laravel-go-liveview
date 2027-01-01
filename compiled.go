package live

import (
	"bytes"
	"errors"
	"fmt"
	"html/template"
	"io"
	"os"
	"reflect"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	texttemplate "text/template"
	"text/template/parse"
)

// Compiled templates. html/template escapes the templates, prepare marks
// them, and then text/template would run them, which looks up each field,
// method, variable and function by its name each time. Here each template
// becomes a chain of Go functions the first time it runs: variables are
// numbered, functions found, and where a type keeps a field is remembered.
//
// What a template says and does is text/template's, down to its errors.
// The order of evaluation, the conversions of arguments and the messages
// follow its exec.go; compiled_test.go runs templates both ways. One that
// has something this doesn't know is run by text/template itself.
type compiledSet struct {
	t       *template.Template
	numbers map[string]int
	funcs   map[string]reflect.Value
	mu      sync.Mutex
	progs   map[string]*program
	of      *templateSet
}

// program is one template, compiled when it is first run.
type program struct {
	name string
	set  *compiledSet
	once sync.Once
	tree *parse.Tree
	body step // nil: text/template runs it
	vars int  // how many it has at once
}

// compileTemplates is off to compare with text/template: LIVE_COMPILE=0.
var compileTemplates = os.Getenv("LIVE_COMPILE") != "0"

// run is one execution.
type run struct {
	w     *bytes.Buffer
	prog  *program
	at    parse.Node // for errors
	data  any        // what it was run with
	vars  []reflect.Value
	base  int             // where the template's own variables start
	args  []reflect.Value // of the calls being made
	depth int
}

// flow is how a step ended.
type flow int

const (
	next flow = iota
	breaks
	continues
)

type (
	step  func(x *run, dot reflect.Value) flow
	value func(x *run, dot reflect.Value) reflect.Value
	// command is a step of a pipeline: final is what the one before it
	// gave, when there is one.
	command func(x *run, dot, final reflect.Value) reflect.Value
)

// unknown is thrown by what the compiler leaves to text/template.
type unknown struct{ what string }

const maxCallDepth = 100000

var runs = sync.Pool{New: func() any { return &run{} }}

func (cs *compiledSet) program(name string) *program {
	cs.mu.Lock()
	defer cs.mu.Unlock()
	return cs.progs[name]
}

// execute runs template name, whose number is known.
func (cs *compiledSet) execute(w io.Writer, name string, data any) (err error) {
	p := cs.program(name)
	if p == nil || !p.ready() {
		(&run{data: data}).unsettled() // what it calls isn't seen
		return cs.interpret(w, name, data)
	}
	buf, direct := w.(*bytes.Buffer)
	if !direct {
		buf = &bytes.Buffer{}
		defer func() {
			if _, werr := w.Write(buf.Bytes()); err == nil {
				err = werr
			}
		}()
	}
	x := runs.Get().(*run)
	x.w, x.data = buf, data
	defer func() {
		clear(x.vars[:cap(x.vars)])
		clear(x.args[:cap(x.args)])
		*x = run{vars: x.vars[:0], args: x.args[:0]}
		runs.Put(x)
	}()
	defer func() {
		switch e := recover().(type) {
		case nil:
		case runtime.Error:
			panic(e)
		case texttemplate.ExecError:
			err = e
		default:
			panic(e)
		}
	}()
	v := reflect.ValueOf(data)
	x.call(p, v)
	return nil
}

// interpret has text/template run it.
func (cs *compiledSet) interpret(w io.Writer, name string, data any) error {
	return cs.t.ExecuteTemplate(w, dispatch, callTo(cs.numbers[name], data))
}

// call runs p with dot, which is its $ too.
func (x *run) call(p *program, dot reflect.Value) {
	prog, base := x.prog, x.base
	x.prog, x.base = p, len(x.vars)
	for range p.vars {
		x.vars = append(x.vars, reflect.Value{})
	}
	x.vars[x.base] = dot
	p.body(x, dot)
	x.vars = x.vars[:x.base]
	x.prog, x.base = prog, base
}

func (x *run) fail(format string, args ...any) {
	name := strings.ReplaceAll(x.prog.name, "%", "%%")
	location, context := x.prog.tree.ErrorContext(x.at)
	format = fmt.Sprintf("template: %s: executing %q at <%s>: %s", location, name, strings.ReplaceAll(context, "%", "%%"), format)
	panic(texttemplate.ExecError{Name: x.prog.name, Err: fmt.Errorf(format, args...)})
}

// ready compiles the template, and is false when it can't be.
func (p *program) ready() bool {
	p.once.Do(func() {
		c := &compiling{set: p.set, prog: p, scope: []string{"$"}, most: 1}
		defer func() {
			if r := recover(); r != nil {
				if _, ok := r.(unknown); !ok {
					panic(r)
				}
				p.body = nil
			}
		}()
		body := c.list(p.tree.Root)
		p.vars, p.body = c.most, body
	})
	return p.body != nil
}

// compiling is one template's compilation: scope are the variables
// declared where it is, each at its number.
type compiling struct {
	set   *compiledSet
	prog  *program
	scope []string
	most  int
}

func (c *compiling) declare(name string) int {
	c.scope = append(c.scope, name)
	c.most = max(c.most, len(c.scope))
	return len(c.scope) - 1
}

func (c *compiling) variable(name string) int {
	for i := len(c.scope) - 1; i >= 0; i-- {
		if c.scope[i] == name {
			return i
		}
	}
	panic(unknown{"variable " + name})
}

func (c *compiling) list(l *parse.ListNode) step {
	var steps []step
	var text []byte
	flush := func() {
		if len(text) > 0 {
			t := string(text)
			steps = append(steps, func(x *run, _ reflect.Value) flow {
				x.w.WriteString(t)
				return next
			})
			text = nil
		}
	}
	if l != nil {
		for _, n := range l.Nodes {
			switch n := n.(type) {
			case *parse.TextNode:
				text = append(text, n.Text...)
				continue
			case *parse.CommentNode:
				continue
			}
			s := c.node(n)
			flush()
			steps = append(steps, s)
		}
	}
	flush()
	switch len(steps) {
	case 0:
		return func(*run, reflect.Value) flow { return next }
	case 1:
		return steps[0]
	}
	return func(x *run, dot reflect.Value) flow {
		for _, s := range steps {
			if f := s(x, dot); f != next {
				return f
			}
		}
		return next
	}
}

func (c *compiling) node(n parse.Node) step {
	switch n := n.(type) {
	case *parse.ActionNode:
		return c.action(n)
	case *parse.BreakNode:
		return func(*run, reflect.Value) flow { return breaks }
	case *parse.ContinueNode:
		return func(*run, reflect.Value) flow { return continues }
	case *parse.IfNode:
		return c.branch(n, n.Pipe, n.List, n.ElseList, false)
	case *parse.WithNode:
		return c.branch(n, n.Pipe, n.List, n.ElseList, true)
	case *parse.RangeNode:
		return c.ranges(n)
	case *parse.TemplateNode:
		return c.template(n)
	}
	panic(unknown{fmt.Sprintf("%T", n)})
}

func (c *compiling) template(n *parse.TemplateNode) step {
	p := c.set.program(n.Name)
	if p == nil {
		panic(unknown{"template " + n.Name}) // one html/template made of another
	}
	var pipe value
	if n.Pipe != nil {
		pipe = c.pipe(n.Pipe)
	}
	return func(x *run, dot reflect.Value) flow {
		x.at = n
		if x.depth == maxCallDepth {
			x.fail("exceeded maximum template depth (%v)", maxCallDepth)
		}
		var with reflect.Value
		if pipe != nil {
			with = pipe(x, dot)
		}
		if p.ready() {
			x.depth++
			x.call(p, with)
			x.depth--
			return next
		}
		var data any
		if with.IsValid() {
			data = with.Interface()
		}
		x.unsettled()
		if err := c.set.interpret(x.w, n.Name, data); err != nil {
			var exec texttemplate.ExecError
			if errors.As(err, &exec) {
				panic(exec)
			}
			x.fail("%w", err)
		}
		return next
	}
}

// within compiles a part whose variables end with it.
func (c *compiling) within(fn func()) {
	n := len(c.scope)
	fn()
	c.scope = c.scope[:n]
}

func (c *compiling) branch(n parse.Node, pipe *parse.PipeNode, list, elseList *parse.ListNode, with bool) step {
	if s := c.item(pipe, list, elseList); s != nil {
		return s
	}
	var cond value
	var then, other step
	c.within(func() {
		cond = c.pipe(pipe)
		c.within(func() { then = c.list(list) })
		if elseList != nil {
			c.within(func() { other = c.list(elseList) })
		}
	})
	return func(x *run, dot reflect.Value) flow {
		x.at = n
		v := cond(x, dot)
		truth, ok := isTrue(plainOf(v))
		switch {
		case !ok:
			x.fail("if/with can't use %v", v)
		case truth && with:
			return then(x, v)
		case truth:
			return then(x, dot)
		case other != nil:
			return other(x, dot)
		}
		return next
	}
}

func (c *compiling) ranges(n *parse.RangeNode) step {
	var over value
	var body, other step
	index, elem := -1, -1 // the variables an item is put in
	c.within(func() {
		over = c.pipe(n.Pipe)
		switch decl := n.Pipe.Decl; len(decl) {
		case 0:
		case 1:
			elem = c.variable(decl[0].Ident[0])
		default:
			index, elem = c.variable(decl[0].Ident[0]), c.variable(decl[1].Ident[0])
		}
		c.within(func() { body = c.list(n.List) })
		if n.ElseList != nil {
			c.within(func() { other = c.list(n.ElseList) })
		}
	})
	return func(x *run, dot reflect.Value) flow {
		x.at = n
		v, _ := indirect(over(x, dot))
		ran := x.each(v, index >= 0, func(i, e reflect.Value) bool {
			if index >= 0 {
				x.vars[x.base+index] = i
			}
			if elem >= 0 {
				x.vars[x.base+elem] = e
			}
			return body(x, e) != breaks
		})
		if !ran && other != nil {
			return other(x, dot)
		}
		return next
	}
}

// each calls fn for v's items until it says to stop; false when v has
// none.
func (x *run) each(v reflect.Value, two bool, fn func(i, e reflect.Value) bool) (ran bool) {
	switch v.Kind() {
	case reflect.Array, reflect.Slice:
		for i := range v.Len() {
			ran = true
			var at reflect.Value
			if two {
				at = reflect.ValueOf(i)
			}
			if !fn(at, v.Index(i)) {
				break
			}
		}
		return ran
	case reflect.Map:
		for _, e := range sortedMap(v) {
			ran = true
			if !fn(e[0], e[1]) {
				break
			}
		}
		return ran
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		if two {
			x.fail("can't use %v to iterate over more than one variable", v)
		}
		for e := range v.Seq() {
			ran = true
			if !fn(reflect.Value{}, e) {
				break
			}
		}
		return ran
	case reflect.Chan:
		if v.IsNil() {
			return false
		}
		if v.Type().ChanDir() == reflect.SendDir {
			x.fail("range over send-only channel %v", v)
		}
		for i := 0; ; i++ {
			e, ok := v.Recv()
			if !ok {
				return ran
			}
			ran = true
			if !fn(reflect.ValueOf(i), e) {
				return ran
			}
		}
	case reflect.Invalid:
		return false
	case reflect.Func:
		if v.Type().CanSeq() {
			if two {
				x.fail("can't use %v iterate over more than one variable", v)
			}
			for e := range v.Seq() {
				ran = true
				if !fn(reflect.Value{}, e) {
					break
				}
			}
			return ran
		}
		if v.Type().CanSeq2() {
			for i, e := range v.Seq2() {
				ran = true
				if !two {
					i, e = reflect.Value{}, i
				}
				if !fn(i, e) {
					break
				}
			}
			return ran
		}
	}
	x.fail("range can't iterate over %v", v)
	return false
}

func (c *compiling) action(n *parse.ActionNode) step {
	if len(n.Pipe.Decl) > 0 {
		pipe := c.pipe(n.Pipe)
		return func(x *run, dot reflect.Value) flow {
			x.at = n
			pipe(x, dot)
			return next
		}
	}
	// Most end in an escaper: a plain value is escaped into the page.
	if cmds := n.Pipe.Cmds; len(cmds) > 1 && len(cmds[len(cmds)-1].Args) == 1 {
		id, ok := cmds[len(cmds)-1].Args[0].(*parse.IdentifierNode)
		if ok && plainly[id.Ident] != nil {
			before := c.commands(n.Pipe, cmds[:len(cmds)-1])
			escape := c.command(cmds[len(cmds)-1], true)
			write := plainly[id.Ident]
			return func(x *run, dot reflect.Value) flow {
				x.at = n
				v := before(x, dot)
				if !v.IsValid() || !write(x.w, v) {
					x.print(n, escape(x, dot, v))
				}
				return next
			}
		}
	}
	pipe := c.pipe(n.Pipe)
	return func(x *run, dot reflect.Value) flow {
		x.at = n
		x.print(n, pipe(x, dot))
		return next
	}
}

func (x *run) print(n parse.Node, v reflect.Value) {
	x.at = n
	if writePlain(x.w, v) {
		return
	}
	x.says(v)
	p, ok := printable(v)
	if !ok {
		x.fail("can't print %s of type %s", n, v.Type())
	}
	fmt.Fprint(x.w, p)
}

func (c *compiling) pipe(p *parse.PipeNode) value {
	return c.commands(p, p.Cmds)
}

// commands is the pipeline p up to the last of cmds.
func (c *compiling) commands(p *parse.PipeNode, cmds []*parse.CommandNode) value {
	all := make([]command, len(cmds))
	for i, cmd := range cmds {
		all[i] = c.command(cmd, i > 0)
	}
	var into []int
	for _, d := range p.Decl {
		if p.IsAssign {
			into = append(into, c.variable(d.Ident[0]))
		} else {
			into = append(into, c.declare(d.Ident[0]))
		}
	}
	if len(all) == 1 && len(into) == 0 {
		one := all[0]
		return func(x *run, dot reflect.Value) reflect.Value {
			x.at = p
			return inside(one(x, dot, reflect.Value{}))
		}
	}
	return func(x *run, dot reflect.Value) (v reflect.Value) {
		x.at = p
		for _, cmd := range all {
			v = inside(cmd(x, dot, v))
		}
		for _, i := range into {
			x.vars[x.base+i] = v
		}
		return v
	}
}

// inside is the value an any holds.
func inside(v reflect.Value) reflect.Value {
	if v.Kind() == reflect.Interface && v.Type().NumMethod() == 0 {
		return v.Elem()
	}
	return v
}

func (c *compiling) command(cmd *parse.CommandNode, piped bool) command {
	first := cmd.Args[0]
	switch n := first.(type) {
	case *parse.FieldNode:
		chain := c.chain(n, n.Ident, cmd.Args[1:], piped)
		return func(x *run, dot, final reflect.Value) reflect.Value {
			x.at = n
			return chain(x, dot, dot, final)
		}
	case *parse.ChainNode:
		of := c.chained(n)
		chain := c.chain(n, n.Field, cmd.Args[1:], piped)
		return func(x *run, dot, final reflect.Value) reflect.Value {
			x.at = n
			return chain(x, dot, of(x, dot), final)
		}
	case *parse.IdentifierNode:
		return c.function(n, cmd, cmd.Args[1:], piped)
	case *parse.VariableNode:
		v := c.variable(n.Ident[0])
		if len(n.Ident) == 1 {
			c.noArgs(cmd, piped)
			return func(x *run, _, _ reflect.Value) reflect.Value {
				x.at = n
				return x.vars[x.base+v]
			}
		}
		chain := c.chain(n, n.Ident[1:], cmd.Args[1:], piped)
		return func(x *run, dot, final reflect.Value) reflect.Value {
			x.at = n
			return chain(x, dot, x.vars[x.base+v], final)
		}
	}
	c.noArgs(cmd, piped)
	switch n := first.(type) {
	case *parse.PipeNode:
		pipe := c.pipe(n)
		return func(x *run, dot, _ reflect.Value) reflect.Value { return pipe(x, dot) }
	case *parse.DotNode:
		return func(x *run, dot, _ reflect.Value) reflect.Value {
			x.at = n
			return dot
		}
	}
	v := constant(first)
	return func(x *run, _, _ reflect.Value) reflect.Value {
		x.at = first
		return v
	}
}

// noArgs leaves a value given arguments, an error, to text/template.
func (c *compiling) noArgs(cmd *parse.CommandNode, piped bool) {
	if len(cmd.Args) > 1 || piped {
		panic(unknown{"arguments of a value"})
	}
}

// constant is a literal where nothing says its type.
func constant(n parse.Node) reflect.Value {
	switch n := n.(type) {
	case *parse.BoolNode:
		return reflect.ValueOf(n.True)
	case *parse.StringNode:
		return reflect.ValueOf(n.Text)
	case *parse.NumberNode:
		hex := len(n.Text) > 2 && n.Text[0] == '0' && (n.Text[1] == 'x' || n.Text[1] == 'X') && !strings.ContainsAny(n.Text, "pP")
		switch {
		case n.IsComplex:
			return reflect.ValueOf(n.Complex128)
		case n.IsFloat && !hex && n.Text[0] != '\'' && strings.ContainsAny(n.Text, ".eEpP"):
			return reflect.ValueOf(n.Float64)
		case n.IsInt && int64(int(n.Int64)) == n.Int64:
			return reflect.ValueOf(int(n.Int64))
		}
	}
	panic(unknown{"literal " + n.String()})
}

// chained is what a chain's fields, (…).Field, are read of.
func (c *compiling) chained(n *parse.ChainNode) value {
	switch n.Node.(type) {
	case *parse.PipeNode, *parse.DotNode, *parse.FieldNode, *parse.VariableNode, *parse.IdentifierNode, *parse.ChainNode:
		a := c.arg(n.Node)
		return func(x *run, dot reflect.Value) reflect.Value { return x.convert(a.eval(x, dot), nil) }
	}
	panic(unknown{"chain of " + n.Node.String()})
}

// chain reads fields one of the other, the last with the arguments.
func (c *compiling) chain(n parse.Node, names []string, args []parse.Node, piped bool) func(x *run, dot, of, final reflect.Value) reflect.Value {
	fields := make([]*field, len(names))
	for i, name := range names {
		fields[i] = &field{name: name, node: n}
	}
	last := fields[len(fields)-1]
	last.args, last.piped = c.args(args), piped
	if len(fields) == 1 {
		return last.read
	}
	return func(x *run, dot, of, final reflect.Value) reflect.Value {
		for _, f := range fields[:len(fields)-1] {
			of = f.read(x, dot, of, reflect.Value{})
		}
		return last.read(x, dot, of, final)
	}
}

// field is a name read of values: seen is where the last one's type has it.
type field struct {
	name  string
	node  parse.Node
	args  []arg
	piped bool
	seen  atomic.Pointer[place]
}

type place struct {
	typ    reflect.Type
	addr   bool // the value could be addressed, which finds more methods
	index  int  // of the field, or
	method int  // of the method, when it is one; else -1
	moody  bool // the method may say something else each time
	sig    *signature
}

func (f *field) read(x *run, dot, of, final reflect.Value) reflect.Value {
	if !of.IsValid() {
		return reflect.Value{}
	}
	v, isNil := indirect(of)
	if p := f.seen.Load(); p != nil && !isNil && p.typ == v.Type() && p.addr == v.CanAddr() {
		if p.method < 0 {
			return v.Field(p.index)
		}
		if p.addr {
			v = v.Addr()
		}
		if p.moody {
			x.unsettled()
		}
		if f.name == "LiveAttrs" {
			// Each component's root calls this one.
			if c, ok := v.Interface().(interface {
				LiveAttrs(...any) (template.HTMLAttr, error)
			}); ok {
				in := x.gather(dot, p.sig, f.name, f.args, f.piped, final)
				got, err := safely(func() (reflect.Value, error) { return valueOf(c.LiveAttrs(anys(in)...)) })
				x.drop(in)
				return x.result(got, err, f.node, f.name)
			}
		}
		return x.invoke(dot, v.Method(p.method), p.sig, f.node, f.name, f.args, f.piped, final)
	}
	typ := of.Type()
	if v.Kind() == reflect.Interface && isNil {
		x.fail("nil pointer evaluating %s.%s", typ, f.name)
	}
	ptr := v
	if ptr.Kind() != reflect.Interface && ptr.Kind() != reflect.Pointer && ptr.CanAddr() {
		ptr = ptr.Addr()
	}
	if m, ok := ptr.Type().MethodByName(f.name); ok {
		sig := signatureOf(ptr.Method(m.Index).Type())
		moody := !settled(ptr.Type(), f.name)
		if moody {
			x.unsettled()
		}
		if !isNil {
			f.seen.Store(&place{typ: v.Type(), addr: v.CanAddr(), method: m.Index, moody: moody, sig: sig})
		}
		return x.invoke(dot, ptr.Method(m.Index), sig, f.node, f.name, f.args, f.piped, final)
	}
	hasArgs := len(f.args) > 0 || f.piped
	switch v.Kind() {
	case reflect.Struct:
		sf, ok := v.Type().FieldByName(f.name)
		if !ok {
			break
		}
		got, err := v.FieldByIndexErr(sf.Index)
		if !sf.IsExported() {
			x.fail("%s is an unexported field of struct type %s", f.name, typ)
		}
		if err != nil {
			x.fail("%v", err)
		}
		if hasArgs {
			x.fail("%s has arguments but cannot be invoked as function", f.name)
		}
		if len(sf.Index) == 1 {
			f.seen.Store(&place{typ: v.Type(), addr: v.CanAddr(), index: sf.Index[0], method: -1})
		}
		return got
	case reflect.Map:
		name := reflect.ValueOf(f.name)
		if name.Type().AssignableTo(v.Type().Key()) {
			if hasArgs {
				x.fail("%s is not a method but has arguments", f.name)
			}
			return v.MapIndex(name)
		}
	case reflect.Pointer:
		if et := v.Type().Elem(); et.Kind() == reflect.Struct {
			if _, ok := et.FieldByName(f.name); !ok {
				break
			}
		}
		if isNil {
			x.fail("nil pointer evaluating %s.%s", typ, f.name)
		}
	}
	x.fail("can't evaluate field %s in type %s", f.name, typ)
	return reflect.Value{}
}

// arg is an argument: a literal, which takes the type it is given to, or
// something evaluated.
type arg struct {
	node    parse.Node
	eval    value         // nil for a literal
	literal reflect.Value // as an any; invalid for nil
}

func (c *compiling) args(nodes []parse.Node) []arg {
	out := make([]arg, len(nodes))
	for i, n := range nodes {
		out[i] = c.arg(n)
	}
	return out
}

func (c *compiling) arg(n parse.Node) arg {
	switch n := n.(type) {
	case *parse.DotNode:
		return arg{node: n, eval: func(x *run, dot reflect.Value) reflect.Value {
			x.at = n
			return dot
		}}
	case *parse.PipeNode:
		pipe := c.pipe(n)
		return arg{node: n, eval: func(x *run, dot reflect.Value) reflect.Value {
			x.at = n
			return pipe(x, dot)
		}}
	case *parse.FieldNode, *parse.VariableNode, *parse.IdentifierNode, *parse.ChainNode:
		cmd := c.command(&parse.CommandNode{NodeType: parse.NodeCommand, Args: []parse.Node{n}}, false)
		return arg{node: n, eval: func(x *run, dot reflect.Value) reflect.Value {
			x.at = n
			return cmd(x, dot, reflect.Value{})
		}}
	case *parse.NilNode:
		return arg{node: n}
	}
	return arg{node: n, literal: constant(n)}
}

// as is the argument for a parameter of type typ.
func (a *arg) as(x *run, dot reflect.Value, typ reflect.Type) reflect.Value {
	if a.eval != nil {
		return x.convert(a.eval(x, dot), typ)
	}
	n := a.node
	x.at = n
	if _, ok := n.(*parse.NilNode); ok {
		if canBeNil(typ) {
			return reflect.Zero(typ)
		}
		x.fail("cannot assign nil to %s", typ)
	}
	set := func(ok bool, what string, put func(v reflect.Value)) reflect.Value {
		if !ok {
			x.fail("expected %s; found %s", what, n)
		}
		v := reflect.New(typ).Elem()
		put(v)
		return v
	}
	num, _ := n.(*parse.NumberNode)
	switch typ.Kind() {
	case reflect.Bool:
		b, ok := n.(*parse.BoolNode)
		return set(ok, "bool", func(v reflect.Value) { v.SetBool(b.True) })
	case reflect.String:
		s, ok := n.(*parse.StringNode)
		if ok && typ == stringType {
			return a.literal
		}
		return set(ok, "string", func(v reflect.Value) { v.SetString(s.Text) })
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return set(num != nil && num.IsInt, "integer", func(v reflect.Value) { v.SetInt(num.Int64) })
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		return set(num != nil && num.IsUint, "unsigned integer", func(v reflect.Value) { v.SetUint(num.Uint64) })
	case reflect.Float32, reflect.Float64:
		return set(num != nil && num.IsFloat, "float", func(v reflect.Value) { v.SetFloat(num.Float64) })
	case reflect.Complex64, reflect.Complex128:
		return set(num != nil && num.IsComplex, "complex", func(v reflect.Value) { v.SetComplex(num.Complex128) })
	case reflect.Interface:
		if typ.NumMethod() == 0 {
			return a.literal
		}
	}
	if typ == valueType {
		return reflect.ValueOf(a.literal)
	}
	x.fail("can't handle %s for arg of type %s", n, typ)
	return reflect.Value{}
}

// raw is the argument for a function that takes values as they are.
func (a *arg) raw(x *run, dot reflect.Value) reflect.Value {
	if a.eval != nil {
		return a.eval(x, dot)
	}
	x.at = a.node
	return a.literal
}

func canBeNil(typ reflect.Type) bool {
	switch typ.Kind() {
	case reflect.Chan, reflect.Func, reflect.Interface, reflect.Map, reflect.Pointer, reflect.Slice:
		return true
	}
	return typ == valueType
}

// convert checks that v can be given as a typ, of which it may be one
// pointer away. A nil typ takes anything.
func (x *run) convert(v reflect.Value, typ reflect.Type) reflect.Value {
	if typ == nil {
		return v
	}
	if !v.IsValid() {
		if !canBeNil(typ) {
			x.fail("invalid value; expected %s", typ)
		}
		return reflect.Zero(typ)
	}
	vt := v.Type()
	if vt == typ || typ == anyType {
		return v
	}
	if typ == valueType {
		return reflect.ValueOf(v)
	}
	if vt.AssignableTo(typ) {
		return v
	}
	if v.Kind() == reflect.Interface && !v.IsNil() {
		v = v.Elem()
		if v.Type().AssignableTo(typ) {
			return v
		}
	}
	switch {
	case v.Kind() == reflect.Pointer && v.Type().Elem().AssignableTo(typ):
		v = v.Elem()
		if !v.IsValid() {
			x.fail("dereference of nil pointer of type %s", typ)
		}
	case reflect.PointerTo(v.Type()).AssignableTo(typ) && v.CanAddr():
		v = v.Addr()
	default:
		x.fail("wrong type for value; expected %s; got %s", typ, v.Type())
	}
	return v
}

// signature is a function's type, looked at once.
type signature struct {
	in       []reflect.Type // the variadic one's element last
	variadic bool
	returns  string // what is wrong with what it returns; "%s" is its name
}

var signatures sync.Map // reflect.Type -> *signature

func signatureOf(t reflect.Type) *signature {
	if s, ok := signatures.Load(t); ok {
		return s.(*signature)
	}
	s := &signature{variadic: t.IsVariadic()}
	for in := range t.Ins() {
		s.in = append(s.in, in)
	}
	if s.variadic {
		s.in[len(s.in)-1] = s.in[len(s.in)-1].Elem()
	}
	switch n := t.NumOut(); {
	case n == 1 || n == 2 && t.Out(1) == errorType:
	case n == 2:
		s.returns = "invalid function signature for %s: second return value should be error; is " + t.Out(1).String()
	default:
		s.returns = fmt.Sprintf("function %%s has %d return values; should be 1 or 2", n)
	}
	signatures.Store(t, s)
	return s
}

// gather evaluates a call's arguments; drop follows the call.
func (x *run) gather(dot reflect.Value, sig *signature, name string, args []arg, piped bool, final reflect.Value) []reflect.Value {
	n := len(args)
	if piped {
		n++
	}
	if fixed := len(sig.in) - 1; sig.variadic && n < fixed {
		x.fail("wrong number of args for %s: want at least %d got %d", name, fixed, len(args))
	} else if !sig.variadic && n != len(sig.in) {
		x.fail("wrong number of args for %s: want %d got %d", name, len(sig.in), n)
	}
	if sig.returns != "" {
		x.fail("%s", fmt.Sprintf(sig.returns, name))
	}
	if n == 0 {
		return nil
	}
	at := x.room(n)
	for i := range args {
		v := args[i].as(x, dot, sig.in[min(i, len(sig.in)-1)])
		x.args[at+i] = v
	}
	if piped {
		x.args[at+n-1] = x.convert(final, sig.in[min(n-1, len(sig.in)-1)])
	}
	return x.args[at : at+n : at+n]
}

// room makes room for n arguments, and is where it starts.
func (x *run) room(n int) int {
	at := len(x.args)
	for range n {
		x.args = append(x.args, reflect.Value{})
	}
	return at
}

func (x *run) drop(in []reflect.Value) { x.args = x.args[:len(x.args)-len(in)] }

func (x *run) invoke(dot, fn reflect.Value, sig *signature, n parse.Node, name string, args []arg, piped bool, final reflect.Value) reflect.Value {
	in := x.gather(dot, sig, name, args, piped, final)
	v, err := safely(func() (reflect.Value, error) { return results(fn.Call(in)) })
	x.drop(in)
	return x.result(v, err, n, name)
}

func (x *run) result(v reflect.Value, err error, n parse.Node, name string) reflect.Value {
	if err != nil {
		x.at = n
		x.fail("error calling %s: %w", name, err)
	}
	if v.IsValid() && v.Type() == valueType {
		v = v.Interface().(reflect.Value)
	}
	return v
}

func results(out []reflect.Value) (reflect.Value, error) {
	if len(out) == 2 && !out[1].IsNil() {
		return out[0], out[1].Interface().(error)
	}
	return out[0], nil
}

// safely makes a panic in a function its error.
func safely(fn func() (reflect.Value, error)) (v reflect.Value, err error) {
	defer func() {
		if r := recover(); r != nil {
			if e, ok := r.(error); ok {
				err = e
			} else {
				err = fmt.Errorf("%v", r)
			}
		}
	}()
	return fn()
}

func (c *compiling) function(id *parse.IdentifierNode, node parse.Node, nodes []parse.Node, piped bool) command {
	name := id.Ident
	if len(nodes) == 0 && !piped {
		if cmd, ok := node.(*parse.CommandNode); ok && cmd.Position() == 0 {
			node = id // as an argument it is its own node
		}
	}
	fn, ok := c.set.funcs[name]
	if !ok {
		if escapers()[name] != nil {
			if len(nodes)+btoi(piped) != 1 {
				panic(unknown{name + " of several values"})
			}
			return c.escaper(id, node, c.args(nodes), piped)
		}
		return c.builtin(id, node, nodes, piped)
	}
	args, sig := c.args(nodes), signatureOf(fn.Type())
	if call := quickCall(fn.Interface()); call != nil {
		return func(x *run, dot, final reflect.Value) reflect.Value {
			x.at = id
			in := x.gather(dot, sig, name, args, piped, final)
			v, err := safely(func() (reflect.Value, error) { return call(in) })
			x.drop(in)
			return x.result(v, err, node, name)
		}
	}
	return func(x *run, dot, final reflect.Value) reflect.Value {
		x.at = id
		return x.invoke(dot, fn, sig, node, name, args, piped, final)
	}
}

func btoi(b bool) int {
	if b {
		return 1
	}
	return 0
}

// quickCall calls functions of the types live's own have without reflect.
func quickCall(fn any) func(in []reflect.Value) (reflect.Value, error) {
	switch fn := fn.(type) {
	case func(any) (template.HTML, error):
		return func(in []reflect.Value) (reflect.Value, error) { return valueOf(fn(anyOf(in[0]))) }
	case func(any, string) (template.HTML, error):
		return func(in []reflect.Value) (reflect.Value, error) { return valueOf(fn(anyOf(in[0]), in[1].String())) }
	case func(any) (template.HTMLAttr, error):
		return func(in []reflect.Value) (reflect.Value, error) { return valueOf(fn(anyOf(in[0]))) }
	case func(any) (template.JS, error):
		return func(in []reflect.Value) (reflect.Value, error) { return valueOf(fn(anyOf(in[0]))) }
	case func() template.HTML:
		return func([]reflect.Value) (reflect.Value, error) { return reflect.ValueOf(fn()), nil }
	case func(any) ([]any, error):
		return func(in []reflect.Value) (reflect.Value, error) { return valueOf(fn(anyOf(in[0]))) }
	case func(any) (any, error):
		return func(in []reflect.Value) (reflect.Value, error) { return valueOf(fn(anyOf(in[0]))) }
	case func(any, string) (any, error):
		return func(in []reflect.Value) (reflect.Value, error) { return valueOf(fn(anyOf(in[0]), in[1].String())) }
	case func(any, any, string) (any, error):
		return func(in []reflect.Value) (reflect.Value, error) {
			return valueOf(fn(anyOf(in[0]), anyOf(in[1]), in[2].String()))
		}
	case func(any, string, ...any) (any, error):
		return func(in []reflect.Value) (reflect.Value, error) {
			return valueOf(fn(anyOf(in[0]), in[1].String(), anys(in[2:])...))
		}
	case func(any, any, string, string, ...any) (any, error):
		return func(in []reflect.Value) (reflect.Value, error) {
			return valueOf(fn(anyOf(in[0]), anyOf(in[1]), in[2].String(), in[3].String(), anys(in[4:])...))
		}
	case func(any, int, any, ...any) lvMark:
		return func(in []reflect.Value) (reflect.Value, error) {
			return reflect.ValueOf(fn(anyOf(in[0]), int(in[1].Int()), anyOf(in[2]), anys(in[3:])...)), nil
		}
	case func(...any) []any:
		return func(in []reflect.Value) (reflect.Value, error) { return reflect.ValueOf(fn(anys(in)...)), nil }
	case func(any, ...string) (string, error):
		return func(in []reflect.Value) (reflect.Value, error) {
			rest := make([]string, len(in)-1)
			for i := range rest {
				rest[i] = in[i+1].String()
			}
			return valueOf(fn(anyOf(in[0]), rest...))
		}
	case func(string, ...any) slotEntry:
		return func(in []reflect.Value) (reflect.Value, error) {
			return reflect.ValueOf(fn(in[0].String(), anys(in[1:])...)), nil
		}
	case func(any) bool:
		return func(in []reflect.Value) (reflect.Value, error) { return reflect.ValueOf(fn(anyOf(in[0]))), nil }
	case func(any) any:
		return func(in []reflect.Value) (reflect.Value, error) { return valueOf(fn(anyOf(in[0])), nil) }
	case func(any, any) any:
		return func(in []reflect.Value) (reflect.Value, error) { return valueOf(fn(anyOf(in[0]), anyOf(in[1])), nil) }
	case func(any, any, any) any:
		return func(in []reflect.Value) (reflect.Value, error) {
			return valueOf(fn(anyOf(in[0]), anyOf(in[1]), anyOf(in[2])), nil)
		}
	case func(any, any) (any, error):
		return func(in []reflect.Value) (reflect.Value, error) { return valueOf(fn(anyOf(in[0]), anyOf(in[1]))) }
	case func(any, any, any) (any, error):
		return func(in []reflect.Value) (reflect.Value, error) {
			return valueOf(fn(anyOf(in[0]), anyOf(in[1]), anyOf(in[2])))
		}
	}
	return nil
}

func valueOf[T any](v T, err error) (reflect.Value, error) { return reflect.ValueOf(v), err }

func anyOf(v reflect.Value) any {
	if !v.IsValid() {
		return nil
	}
	return v.Interface()
}

func anys(in []reflect.Value) []any {
	if len(in) == 0 {
		return nil
	}
	out := make([]any, len(in))
	for i, v := range in {
		out[i] = anyOf(v)
	}
	return out
}

var (
	anyType      = reflect.TypeFor[any]()
	valueType    = reflect.TypeFor[reflect.Value]()
	markType     = reflect.TypeFor[lvMark]()
	stringerType = reflect.TypeFor[fmt.Stringer]()
)

// writePlain writes a value of a plain type as fmt does; false for others.
func writePlain(w *bytes.Buffer, v reflect.Value) bool {
	if !v.IsValid() {
		return false
	}
	switch v.Kind() {
	case reflect.String:
		if t := v.Type(); t == stringType || t == htmlType {
			w.WriteString(v.String())
			return true
		}
	case reflect.Int:
		if v.Type() == intType {
			w.Write(strconv.AppendInt(w.AvailableBuffer(), v.Int(), 10))
			return true
		}
	case reflect.Slice:
		if v.Type() == markType {
			if b := v.Bytes(); cap(b) != 1 {
				w.Write(b[:cap(b)])
			}
			return true
		}
	}
	return false
}

var intType = reflect.TypeFor[int]()

// plainly are the escapers that write plain values themselves, and are
// false for others.
var plainly = map[string]func(*bytes.Buffer, reflect.Value) bool{
	"_html_template_htmlescaper": func(w *bytes.Buffer, v reflect.Value) bool {
		if v.Type() == htmlType {
			w.WriteString(v.String())
			return true
		}
		return writeEscaped(w, v)
	},
	"_html_template_attrescaper": func(w *bytes.Buffer, v reflect.Value) bool {
		return v.Type() != htmlType && writeEscaped(w, v) // which loses its tags
	},
	// A component's attributes, as its root has them.
	"_html_template_htmlnamefilter": func(w *bytes.Buffer, v reflect.Value) bool {
		if v.Type() != attrType {
			return false
		}
		w.WriteString(v.String())
		return true
	},
}

var attrType = reflect.TypeFor[template.HTMLAttr]()

// writeEscaped writes a plain value as html/template escapes it among
// elements and in a quoted attribute; false for others.
func writeEscaped(w *bytes.Buffer, v reflect.Value) bool {
	t := v.Type()
	if t.NumMethod() > 0 {
		return false // it may say how it is written
	}
	switch {
	case v.Kind() == reflect.String:
		escapeTo(w, v.String())
	case v.CanInt():
		w.Write(strconv.AppendInt(w.AvailableBuffer(), v.Int(), 10))
	case v.CanUint() && v.Kind() != reflect.Uintptr:
		w.Write(strconv.AppendUint(w.AvailableBuffer(), v.Uint(), 10))
	case v.Kind() == reflect.Bool:
		w.Write(strconv.AppendBool(w.AvailableBuffer(), v.Bool()))
	default:
		return false
	}
	return true
}

func escapeTo(w *bytes.Buffer, s string) {
	from := 0
	for i := 0; i < len(s); i++ {
		var as string
		switch s[i] {
		case 0:
			as = "�"
		case '"':
			as = "&#34;"
		case '&':
			as = "&amp;"
		case '\'':
			as = "&#39;"
		case '+':
			as = "&#43;"
		case '<':
			as = "&lt;"
		case '>':
			as = "&gt;"
		default:
			continue
		}
		w.WriteString(s[from:i])
		w.WriteString(as)
		from = i + 1
	}
	w.WriteString(s[from:])
}

// printable is v as fmt prints it for a template.
func printable(v reflect.Value) (any, bool) {
	if v.Kind() == reflect.Pointer {
		v, _ = indirect(v)
	}
	if !v.IsValid() {
		return "<no value>", true
	}
	if t := v.Type(); !t.Implements(errorType) && !t.Implements(stringerType) {
		if p := reflect.PointerTo(t); v.CanAddr() && (p.Implements(errorType) || p.Implements(stringerType)) {
			v = v.Addr()
		} else if v.Kind() == reflect.Chan || v.Kind() == reflect.Func {
			return nil, false
		}
	}
	return v.Interface(), true
}

func indirect(v reflect.Value) (reflect.Value, bool) {
	for ; v.Kind() == reflect.Pointer || v.Kind() == reflect.Interface; v = v.Elem() {
		if v.IsNil() {
			return v, true
		}
	}
	return v, false
}

// plainOf is the value an interface holds.
func plainOf(v reflect.Value) reflect.Value {
	if v.Kind() != reflect.Interface {
		return v
	}
	return v.Elem() // of a nil one, the zero Value
}

func isTrue(v reflect.Value) (truth, ok bool) {
	switch v.Kind() {
	case reflect.Invalid:
		return false, true
	case reflect.Bool:
		return v.Bool(), true
	case reflect.Array, reflect.Map, reflect.Slice, reflect.String:
		return v.Len() > 0, true
	case reflect.Struct:
		return true, true
	case reflect.Chan, reflect.Func, reflect.Pointer, reflect.UnsafePointer, reflect.Interface:
		return !v.IsNil(), true
	}
	switch {
	case v.CanFloat():
		return v.Float() != 0, true // not IsZero, to which -0 isn't
	case v.CanComplex():
		return v.Complex() != 0, true
	}
	return !v.IsZero(), true
}
