package live

import (
	"context"
	"fmt"
	"log/slog"
	"reflect"
	"sync"
	"time"
)

// Updates pushed from the server. A page (or live component) listens on
// a topic, from Connected or an event handler:
//
//	func (p *OrderShow) Connected(ctx context.Context) error {
//		live.Listen(ctx, "orders."+p.ID, func(ctx context.Context, e OrderShipped) error {
//			p.Status = e.Status
//			return nil
//		})
//		return nil
//	}
//
// and anything on the server publishes to it:
//
//	live.Publish(ctx, "orders.42", OrderShipped{Status: "shipped"})
//
// A listener runs as an event handler does, one at a time with the
// session's events, and what it changed reaches the browser as a patch.
// Topics are the server's: a browser can't listen on one, so they need no
// authorization. Listeners go with their page (a navigate away), their
// live component (removed from the page) or their session (expired).

// listener is one Listen call.
type listener struct {
	s     *Session
	path  string // the live component's identity path, "" for the page
	topic string
	typ   reflect.Type
	fn    func(ctx context.Context, msg any) error
	base  *base       // the request the listener was registered in, for Within
	watch *rowWatcher // a Watch's, which decides itself: see nudgeLocal
	// gone runs once the listener is removed (its page, component or
	// session went), outside the hub's lock.
	gone func()
	// direct, on the process's own listeners (s nil), takes messages
	// from the bus at once instead of a session's handler.
	direct func(msg any)
}

type pubsub struct {
	mu        sync.RWMutex
	topics    map[string]map[*listener]bool
	bySession map[*Session]map[*listener]bool
}

var hub = &pubsub{topics: map[string]map[*listener]bool{}, bySession: map[*Session]map[*listener]bool{}}

// Listen calls fn with each message published on topic whose type is E,
// for as long as the calling page or live component is shown. Call it
// from Connected or an event handler; calling it again for the same
// topic and type replaces fn.
func Listen[E any](ctx context.Context, topic string, fn func(ctx context.Context, msg E) error) {
	s, ok := ctx.Value(sessionKey{}).(*Session)
	if !ok {
		slog.Warn(fmt.Sprintf("live: Listen(%q) outside a live session: call it in Connected or an event handler", topic))
		return
	}
	path, _ := ctx.Value(componentKey{}).(string)
	l := &listener{s: s, path: path, topic: topic, typ: reflect.TypeFor[E](), fn: func(ctx context.Context, msg any) error {
		return fn(ctx, msg.(E))
	}}
	if b, ok := ctx.Value(baseKey{}).(base); ok {
		l.base = &base{r: b.r}
	}
	hub.add(l)
	s.listening.Store(true)
}

// Publish sends msg to the listeners on topic whose message type is
// msg's. It returns at once: each session runs its listeners in the
// background. Calls to a session arrive in order. With a Config.Bus,
// it reaches the app's other processes too, as JSON.
func Publish(ctx context.Context, topic string, msg any) {
	if msg == nil {
		return
	}
	publishLocal(ctx, topic, msg)
	if b := currentBus(); b != nil {
		toBus(ctx, b, topic, msg)
	}
}

// publishLocal delivers msg to this process's session listeners only.
func publishLocal(ctx context.Context, topic string, msg any) {
	t := reflect.TypeOf(msg)
	hub.mu.RLock()
	var to []*listener
	mismatch := false
	for l := range hub.topics[topic] {
		if l.direct != nil {
			continue
		}
		if t == l.typ || l.typ.Kind() == reflect.Interface && t.Implements(l.typ) {
			to = append(to, l)
		} else {
			mismatch = true
		}
	}
	hub.mu.RUnlock()
	if mismatch && len(to) == 0 {
		slog.Debug(fmt.Sprintf("live: Publish(%q, %T): no listener takes a %T", topic, msg, msg))
	}
	for _, l := range to {
		l.s.deliver(ctx, l, msg)
	}
}

func (h *pubsub) add(l *listener) {
	var gone []func()
	defer func() { runGone(gone) }()
	h.mu.Lock()
	defer h.mu.Unlock()
	for old := range h.bySession[l.s] {
		if old.path == l.path && old.topic == l.topic && old.typ == l.typ {
			gone = append(gone, h.removeLocked(old)...)
		}
	}
	if h.topics[l.topic] == nil {
		h.topics[l.topic] = map[*listener]bool{}
		subscribe(l.topic)
	}
	h.topics[l.topic][l] = true
	if h.bySession[l.s] == nil {
		h.bySession[l.s] = map[*listener]bool{}
	}
	h.bySession[l.s][l] = true
}

// removeLocked removes l, returning its gone to run once h.mu is
// released.
func (h *pubsub) removeLocked(l *listener) []func() {
	delete(h.topics[l.topic], l)
	if len(h.topics[l.topic]) == 0 {
		delete(h.topics, l.topic)
		unsubscribe(l.topic)
	}
	delete(h.bySession[l.s], l)
	if len(h.bySession[l.s]) == 0 {
		delete(h.bySession, l.s)
	}
	if l.gone != nil {
		return []func(){l.gone}
	}
	return nil
}

func runGone(fns []func()) {
	for _, fn := range fns {
		fn()
	}
}

// drop removes the session's listeners that keep(path) rejects; nil
// keep removes them all.
func (h *pubsub) drop(s *Session, keep func(path string) bool) {
	var gone []func()
	defer func() { runGone(gone) }()
	h.mu.Lock()
	defer h.mu.Unlock()
	for l := range h.bySession[s] {
		if keep == nil || !keep(l.path) {
			gone = append(gone, h.removeLocked(l)...)
		}
	}
}

func (h *pubsub) count(s *Session) int {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return len(h.bySession[s])
}

// inbound is a message waiting for its listener.
type inbound struct {
	l   *listener
	msg any
}

// deliver queues msg for l and starts the session's delivery unless it
// runs already.
func (s *Session) deliver(ctx context.Context, l *listener, msg any) {
	s.inMu.Lock()
	s.inbox = append(s.inbox, inbound{l, msg})
	start := !s.delivering
	s.delivering = true
	s.inMu.Unlock()
	if !start {
		return
	}
	dctx := context.WithoutCancel(ctx)
	if l.base != nil {
		dctx = withBase(dctx, nil, l.base.r)
	}
	s.e.background(dctx, s.runInbox)
}

// runInbox runs the queued messages' listeners, a burst together, and
// sends what they changed as one patch per burst.
func (s *Session) runInbox(ctx context.Context) {
	for {
		s.inMu.Lock()
		batch := s.inbox
		s.inbox = nil
		if len(batch) == 0 {
			s.delivering = false
			s.inMu.Unlock()
			return
		}
		s.inMu.Unlock()
		cctx, cancel := context.WithTimeout(ctx, 30*time.Second)
		p := s.within(cctx, s.address(), func(ctx context.Context) Patch {
			return s.received(ctx, batch)
		})
		cancel()
		if len(p.Trees) > 0 || p.JS != nil || p.Error != "" || p.Layout != nil {
			s.enqueue(serverMsg{T: "ok", Patch: p})
		}
	}
}

// received runs a batch's listeners and renders what they changed.
func (s *Session) received(ctx context.Context, batch []inbound) Patch {
	s.mu.Lock()
	defer s.mu.Unlock()
	defer s.finishFields()
	ctx = bindRequest(context.WithValue(ctx, sessionKey{}, s))
	s.injectAll(ctx)
	s.js, s.emits = nil, nil
	path, first, around := "", true, false
	s.own.start()
	defer s.endOwn()
	ctx = s.forWatches(ctx, batch)
	for _, in := range batch {
		l := in.l
		if l.path != "" && s.comps[l.path] == nil {
			continue // its component is gone
		}
		lctx := bindRequest(context.WithValue(ctx, componentKey{}, l.path))
		if en := s.comps[l.path]; en != nil {
			injectRequest(lctx, en.inst.Interface())
		}
		if l.watch != nil {
			if s.watchers[l.path] != l.watch {
				continue // its page was navigated away from
			}
			if err := s.reloadWatch(ctx, l.path); err != nil {
				return s.fail(ctx, err, s.js)
			}
		} else if err := runListener(lctx, l, in.msg); err != nil {
			return s.fail(ctx, err, s.js)
		}
		if inLayout(l.path) {
			around, s.layout.stale = true, true // drawn beside the page
			continue
		}
		path, first = common(path, l.path, first), false
	}
	for w := range s.own.take() {
		if err := s.reloadWatch(ctx, w.path); err != nil {
			return s.fail(ctx, err, s.js)
		}
		if inLayout(w.path) {
			around, s.layout.stale = true, true
			continue
		}
		path, first = common(path, w.path, first), false
	}
	if first && !around {
		return Patch{}
	}
	if first {
		path = s.layout.path
	}
	var entry *liveEntry
	if path != "" {
		entry = s.comps[path]
		if entry == nil {
			path = ""
		}
	}
	trees, err := s.update(ctx, path, entry)
	if err != nil {
		return s.fail(ctx, err, s.js)
	}
	return s.stamp(Patch{Trees: trees, JS: s.js})
}

func runListener(ctx context.Context, l *listener, msg any) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = recovered("live: a listener on %q panicked: %v", l.topic, r)
		}
	}()
	return l.fn(ctx, msg)
}

// within reports whether path is p or inside it.
func within(path, p string) bool {
	return path == p || len(path) > len(p) && path[:len(p)] == p && path[len(p)] == '/'
}

// common is the innermost component holding both paths; the page when
// they share none. first: a has no path yet.
func common(a, b string, first bool) string {
	if first {
		return b
	}
	for a != "" && !within(b, a) {
		i := len(a) - 1
		for i > 0 && a[i] != '/' {
			i--
		}
		a = a[:i]
	}
	return a
}
