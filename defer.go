package live

import (
	"context"
	"fmt"
	"html/template"
	"log/slog"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"sync"
	"text/template/parse"

	"github.com/liveforge/laravel-go-liveview/internal/requestfield"
)

// Deferred methods. A method that takes the request's context and
// returns a value and an error is a deferred value of its page or
// component:
//
//	func (p *Dashboard) Stats(ctx context.Context) (Stats, error)
//
// The template reads it as a field, {{.Stats.Users}}: the engine calls
// it with the render's context, once per session, and keeps the value
// until Reload names it. Inside <Suspense> it runs after the browser
// joins (the page's in parallel); an error shows the nearest error slot.
//
// One that takes a *web.Request instead reads what the address asks for:
//
//	func (p *Levels) Levels(r *web.Request) (ui.Rows[models.Level], error)
//
// It is kept the same way, and loaded again when the page's address
// changes or a handler answers with web.Back.

// deferred reports whether m, a method of a pointer type, is a deferred
// value: func (ctx context.Context) (V, error), or with a *web.Request.
func deferred(m reflect.Method) bool {
	mt := m.Type
	return mt.NumIn() == 2 && (mt.In(1) == ctxType || requestfield.Is(mt.In(1))) && mt.NumOut() == 2 && mt.Out(1) == errType &&
		!reservedMethods[m.Name]
}

// loaded reports whether deferred method m reads the request, and so the
// address.
func loaded(m reflect.Method) bool { return requestfield.Is(m.Type.In(1)) }

var hasLoadedCache sync.Map // reflect.Type -> bool

// hasLoaded reports whether *t has a method that loads from the request.
func hasLoaded(pt reflect.Type) bool {
	if v, ok := hasLoadedCache.Load(pt); ok {
		return v.(bool)
	}
	has := false
	for i := 0; i < pt.NumMethod() && !has; i++ {
		m := pt.Method(i)
		has = deferred(m) && loaded(m)
	}
	hasLoadedCache.Store(pt, has)
	return has
}

// loads reports whether the page or a live component loads from the
// request; s.mu is held.
func (s *Session) loads() bool {
	if hasLoaded(reflect.TypeOf(s.page)) {
		return true
	}
	for _, en := range s.comps {
		if hasLoaded(en.inst.Type()) {
			return true
		}
	}
	return false
}

// dropLoaded forgets what was loaded from the request.
func (s *Session) dropLoaded() {
	s.deferMu.Lock()
	defer s.deferMu.Unlock()
	for key := range s.fromRequest {
		delete(s.deferred, key)
	}
	clear(s.fromRequest)
	clear(s.aheadDone) // drawn from the page's data
}

// markLoaded records that key's value came from the request; deferMu is held.
func (s *Session) markLoaded(key string) {
	if s.fromRequest == nil {
		s.fromRequest = map[string]bool{}
	}
	s.fromRequest[key] = true
}

// deferredNames are the deferred methods of the registered types.
func deferredNames(comps map[string]*componentType) map[string]bool {
	names := map[string]bool{}
	for _, ct := range comps {
		if ct.typ == nil {
			continue
		}
		pt := reflect.PointerTo(ct.typ)
		for i := 0; i < pt.NumMethod(); i++ {
			if m := pt.Method(i); deferred(m) {
				names[m.Name] = true
			}
		}
	}
	return names
}

var hasDeferredCache sync.Map // reflect.Type -> bool

// hasDeferred reports whether *t has a deferred method.
func hasDeferred(t reflect.Type) bool {
	if v, ok := hasDeferredCache.Load(t); ok {
		return v.(bool)
	}
	pt, has := reflect.PointerTo(t), false
	for i := 0; i < pt.NumMethod() && !has; i++ {
		has = deferred(pt.Method(i))
	}
	hasDeferredCache.Store(t, has)
	return has
}

// propsKey is the props passed to a stateless instance, for its
// deferred values' key: other props load them again.
func propsKey(sv reflect.Value, ct *componentType, passed []string) string {
	names := append([]string(nil), passed...)
	sort.Strings(names)
	var b strings.Builder
	for _, n := range names {
		fmt.Fprintf(&b, "%s=%#v;", n, sv.Field(ct.props[n].index).Interface())
	}
	return b.String()
}

// pageDeferNames is a copy of the pages' deferred names.
func (e *Engine) pageDeferNames() map[string]bool {
	e.deferMu.Lock()
	defer e.deferMu.Unlock()
	out := make(map[string]bool, len(e.deferNames))
	for n := range e.deferNames {
		out[n] = true
	}
	return out
}

// addDeferred adds page's deferred methods to the names the templates
// read with the context, parsing them again for a new one. Pages are
// known after New, when Page names them.
func (e *Engine) addDeferred(page any) error {
	pt := reflect.TypeOf(page)
	if pt == nil || pt.Kind() != reflect.Pointer {
		return nil
	}
	e.deferMu.Lock()
	added := false
	for i := 0; i < pt.NumMethod(); i++ {
		if m := pt.Method(i); deferred(m) && !e.deferNames[m.Name] {
			if e.deferNames == nil {
				e.deferNames = map[string]bool{}
			}
			e.deferNames[m.Name], added = true, true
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

// deferUses maps a parsed template set to the deferred names its
// templates read, which a page loads in parallel once a browser joins.
var deferUses sync.Map // *template.Template -> map[string]bool

// passDefer rewrites each read of a deferred name, .Stats or $.Stats,
// into lvDefer $ . "Stats", which calls the method with the render's
// context. A read on a value without such a method is the field's.
func passDefer(t *template.Template, names map[string]bool) {
	used := map[string]bool{}
	deferUses.Store(t, used)
	if len(names) == 0 {
		return
	}
	rewriteReads(t, names, "lvDefer", used)
}

// rewriteReads turns each read .Name or $.Name of names into fn $ x
// "Name" (x the dot or $), which finds the value at run time.
func rewriteReads(t *template.Template, names map[string]bool, fn string, used map[string]bool) {
	rewriteTemplateReads(t.Templates(), names, fn, used)
}

func rewriteTemplateReads(templates []*template.Template, names map[string]bool, fn string, used map[string]bool) {
	for _, tt := range templates {
		if tt.Tree == nil || tt.Tree.Root == nil {
			continue
		}
		walk(tt.Tree.Root, true, func(n parse.Node, _ bool) {
			cmd, ok := n.(*parse.CommandNode)
			if !ok {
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
					continue // not deferred, or a method called with arguments
				}
				used[idents[0]] = true
				pos := a.Position()
				call := []parse.Node{
					&parse.IdentifierNode{NodeType: parse.NodeIdentifier, Pos: pos, Ident: fn},
					&parse.VariableNode{NodeType: parse.NodeVariable, Pos: pos, Ident: []string{"$"}},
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

// lvDefer is dot's name: a deferred method's value, cached in the
// session, or else the field or method as the template reads it.
func (s *templateSet) lvDefer(root, dot any, name string) (any, error) {
	v := reflect.ValueOf(dot)
	if !v.IsValid() {
		return nil, fmt.Errorf("can't evaluate field %s of nil", name)
	}
	m, ok := methodOf(v, name)
	if !ok || !deferred(m) {
		return fieldOf(v, name)
	}
	recv := v
	if recv.Kind() != reflect.Pointer {
		recv = addressable(v)
	}
	f, err := frameOf(root)
	if err != nil {
		// Outside a render: no cache.
		return callDeferred(context.Background(), recv, name)
	}
	if f.r.ahead != nil {
		// What the page loaded already, never a load of its own.
		if val, ok := f.r.ahead.deferGet(f.key + "\x00" + name); ok && f.owns(dot) {
			return val, nil
		}
		return nil, errAhead
	}
	ctx := withSession(f.r.ctx, f.r.s)
	if f.r.s == nil || !f.owns(dot) {
		return callDeferred(ctx, recv, name)
	}
	key := f.key + "\x00" + name
	// What reads the request follows the address, not the fields, and is
	// often a query: it isn't run again to check.
	dev := f.r.s.e.cfg.Dev && !loaded(m)
	if val, ok := f.r.s.deferGet(key); ok {
		if dev {
			f.r.s.staleDeferred(ctx, recv, key, name, val)
		}
		return val, nil
	}
	at := loadsAt(ctx)
	val, err := callDeferred(ctx, recv, name)
	if err != nil {
		return nil, err // tried again on the next render
	}
	f.r.s.deferPut(key, val, at)
	if loaded(m) {
		f.r.s.deferMu.Lock()
		f.r.s.markLoaded(key)
		f.r.s.deferMu.Unlock()
	}
	if dev {
		f.r.s.deferMu.Lock()
		f.r.s.deferSeenPut(key, ownerState(recv))
		delete(f.r.s.deferWarned, key)
		f.r.s.deferMu.Unlock()
	}
	return val, nil
}

// staleDeferred warns, with Config.Dev, when a kept deferred value
// would now be another: a method that reads its owner's fields and takes
// a ctx only to look something up (a route) is a deferred value, kept
// until live.Reload names it, not a value read every render (#138). It
// calls the method again only when the owner's fields changed since the
// value was kept, and warns once per value.
func (s *Session) staleDeferred(ctx context.Context, recv reflect.Value, key, name string, kept any) {
	state := ownerState(recv)
	s.deferMu.Lock()
	seen, ok := s.deferSeen[key]
	if s.deferWarned[key] || seen == state {
		s.deferMu.Unlock()
		return
	}
	s.deferSeenPut(key, state)
	s.deferMu.Unlock()
	if !ok {
		return // loaded before the render (prefetch): its fields as now
	}
	now, err := callDeferred(ctx, recv, name)
	if err != nil || reflect.DeepEqual(now, kept) {
		return
	}
	s.deferMu.Lock()
	if s.deferWarned == nil {
		s.deferWarned = map[string]bool{}
	}
	s.deferWarned[key] = true
	s.deferMu.Unlock()
	t := typeLabel(recv.Type())
	slog.Warn(fmt.Sprintf("live: %s.%s takes a context.Context and returns an error, so it is a deferred value: loaded once and kept until live.Reload names it. Its fields changed and it now returns %#v, but the page shows the kept %#v. If it is read every render, drop the ctx; else call live.Reload(ctx, %q) in the handler that changes what it reads", t, name, now, kept, name))
}

// deferSeenPut keeps the owner's fields for key; deferMu is held.
func (s *Session) deferSeenPut(key, state string) {
	if s.deferSeen == nil || len(s.deferSeen) >= deferCap {
		s.deferSeen = map[string]string{}
	}
	s.deferSeen[key] = state
}

// ownerState is the owner's fields, to tell when they change.
func ownerState(recv reflect.Value) string {
	v := reflect.Indirect(recv)
	if !v.IsValid() || !v.CanInterface() {
		return ""
	}
	return fmt.Sprintf("%#v", v.Interface())
}

// owns reports whether dot is the instance the frame renders, whose
// deferred values the session keeps under f.key.
func (f *frame) owns(dot any) bool {
	return f.owner != nil && hashable(dot) && f.owner == dot
}

func methodOf(v reflect.Value, name string) (reflect.Method, bool) {
	t := v.Type()
	if t.Kind() != reflect.Pointer {
		t = reflect.PointerTo(t)
	}
	return t.MethodByName(name)
}

// addressable is a pointer to a copy of v, for a pointer method.
func addressable(v reflect.Value) reflect.Value {
	if v.CanAddr() {
		return v.Addr()
	}
	p := reflect.New(v.Type())
	p.Elem().Set(v)
	return p
}

func callDeferred(ctx context.Context, recv reflect.Value, name string) (val any, err error) {
	if recv.Kind() == reflect.Pointer && recv.IsNil() {
		return nil, fmt.Errorf("nil pointer evaluating %s.%s", recv.Type(), name)
	}
	defer func() {
		if r := recover(); r != nil {
			err = recovered("live: %s.%s panicked: %v", typeLabel(recv.Type()), name, r)
		}
	}()
	m := recv.MethodByName(name)
	arg := reflect.ValueOf(&ctx).Elem()
	if m.Type().In(0) != ctxType {
		req := ctx.Value(requestfield.Key{})
		if req == nil {
			return nil, fmt.Errorf("%s.%s takes a *web.Request, which only a page served with livelaravel has; take a context.Context", typeLabel(recv.Type()), name)
		}
		arg = reflect.ValueOf(req)
	}
	out := m.Call([]reflect.Value{arg})
	if e := out[1].Interface(); e != nil {
		return nil, fmt.Errorf("%s: %w", name, returnedBy(e.(error), recv, name))
	}
	return out[0].Interface(), nil
}

// fieldOf is v's field, method or map entry name, as the template's
// .name reads it.
func fieldOf(v reflect.Value, name string) (any, error) {
	if v.Kind() != reflect.Pointer && v.Kind() != reflect.Interface {
		if a := addressable(v); a.MethodByName(name).IsValid() {
			return callField(a, name)
		}
	}
	for v.Kind() == reflect.Pointer || v.Kind() == reflect.Interface {
		if v.Kind() == reflect.Pointer {
			if v.MethodByName(name).IsValid() {
				return callField(v, name)
			}
		}
		if v.IsNil() {
			return nil, fmt.Errorf("nil pointer evaluating %s.%s", v.Type(), name)
		}
		v = v.Elem()
	}
	if v.MethodByName(name).IsValid() {
		return callField(v, name)
	}
	switch v.Kind() {
	case reflect.Struct:
		if sf, ok := v.Type().FieldByName(name); ok && sf.IsExported() {
			fv, err := v.FieldByIndexErr(sf.Index)
			if err != nil {
				return nil, err
			}
			return fv.Interface(), nil
		}
	case reflect.Map:
		if v.Type().Key().Kind() == reflect.String {
			e := v.MapIndex(reflect.ValueOf(name).Convert(v.Type().Key()))
			if !e.IsValid() {
				return nil, nil
			}
			return e.Interface(), nil
		}
	}
	return nil, fmt.Errorf("can't evaluate field %s in type %s", name, v.Type())
}

// callField calls recv's method name, which takes no arguments.
func callField(recv reflect.Value, name string) (any, error) {
	m := recv.MethodByName(name)
	mt := m.Type()
	if mt.NumIn() != 0 {
		return nil, fmt.Errorf("%s takes %d arguments", name, mt.NumIn())
	}
	out := m.Call(nil)
	switch {
	case len(out) == 1:
		return out[0].Interface(), nil
	case len(out) == 2 && mt.Out(1) == errType:
		if e := out[1].Interface(); e != nil {
			return nil, returnedBy(e.(error), recv, name)
		}
		return out[0].Interface(), nil
	}
	return nil, fmt.Errorf("%s returns %d values", name, len(out))
}

// The session's deferred values, by owner key and name.

const deferCap = 512 // values kept per session before it starts over

func (s *Session) deferGet(key string) (any, bool) {
	s.deferMu.Lock()
	defer s.deferMu.Unlock()
	v, ok := s.deferred[key]
	return v, ok
}

func (s *Session) deferPut(key string, v any, at uint64) {
	s.deferMu.Lock()
	defer s.deferMu.Unlock()
	s.keepDeferred(key, v, at)
}

// keepDeferred keeps v, which has seen the changes up to at; deferMu is
// held.
func (s *Session) keepDeferred(key string, v any, at uint64) {
	if s.deferred == nil || len(s.deferred) >= deferCap {
		s.deferred, s.deferAt = map[string]any{}, nil
	}
	if s.deferAt == nil {
		s.deferAt = map[string]uint64{}
	}
	s.deferred[key], s.deferAt[key] = v, at
}

// prefetchRun is a prefetch going on: another one waits for it, and a
// navigate, which drops the session's deferred values, drops it.
type prefetchRun struct{ done chan struct{} }

// prefetch loads the page's deferred values its templates read, in
// parallel, before the render after the join; or, for a <Suspense
// eager>, from the first paint on. A prefetch already going on is
// waited for instead. It reports whether there were values to load.
func (s *Session) prefetch(ctx context.Context, page any) bool {
	s.deferMu.Lock()
	if run := s.prefetching; run != nil {
		s.deferMu.Unlock()
		select {
		case <-run.done:
		case <-ctx.Done():
		}
		return true
	}
	run := &prefetchRun{done: make(chan struct{})}
	s.prefetching = run
	pv := reflect.ValueOf(page)
	s.deferMu.Unlock()
	defer close(run.done)
	t, err := s.e.templates()
	if err != nil {
		return false
	}
	u, _ := deferUses.Load(t)
	used, _ := u.(map[string]bool)
	if len(used) == 0 || pv.Kind() != reflect.Pointer || pv.IsNil() {
		return false
	}
	var names []string
	for name := range used {
		if m, ok := pv.Type().MethodByName(name); ok && deferred(m) {
			if _, ok := s.deferGet("\x00" + name); !ok {
				names = append(names, name)
			}
		}
	}
	sort.Strings(names)
	ctx = withSession(ctx, s)
	var wg sync.WaitGroup
	for _, name := range names {
		wg.Add(1)
		go func() {
			defer wg.Done()
			at := loadsAt(ctx)
			if v, err := callDeferred(ctx, pv, name); err == nil {
				s.deferMu.Lock()
				if s.prefetching == run { // not a page navigated away from
					s.keepDeferred("\x00"+name, v, at)
					if m, _ := pv.Type().MethodByName(name); loaded(m) {
						s.markLoaded("\x00" + name)
					}
				}
				s.deferMu.Unlock()
			} // an error comes again from the render, to its error slot
		}()
	}
	wg.Wait()
	return len(names) > 0
}

// Reload drops the session's deferred values named (all of them with
// no names), so the next render, the one after the event handler that
// calls it, loads them again.
//
//	func (p *Dashboard) Refresh(ctx context.Context) error {
//		live.Reload(ctx, "Stats")
//		return nil
//	}
func Reload(ctx context.Context, names ...string) {
	s, _ := ctx.Value(sessionKey{}).(*Session)
	if s == nil {
		return
	}
	s.deferMu.Lock()
	defer s.deferMu.Unlock()
	if len(names) == 0 {
		s.deferred = nil
		return
	}
	for key := range s.deferred {
		i := strings.LastIndexByte(key, 0)
		for _, n := range names {
			if key[i+1:] == n {
				delete(s.deferred, key)
			}
		}
	}
}
