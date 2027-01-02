package live

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"reflect"
	"slices"
	"strings"
	"time"
)

// Transports carry the same messages a websocket does: a session diffs
// its renders against what it sent last whichever way they travel, and
// versions (Patch.V, Patch.Base) let the browser spot a reply it missed.
//
//	POST Prefix/s/{id}          one clientMsg; the reply is a JSON array of serverMsg
//	GET  Prefix/s/{id}/events   server-sent events: messages outside a reply
//	GET  Prefix/s/{id}/poll     the same, for a proxy that buffers events
const (
	transportWebsocket = "websocket"
	transportSSE       = "sse"
	transportHTTP      = "http"
)

// transportFor is the transport a page starts with: Config.Transport, or
// by use. Live components keep their state between events, so they get
// the websocket; a page that loads in Connected needs a way to be told,
// so SSE; any other page only answers events, so HTTP.
func (e *Engine) transportFor(s *Session) string {
	switch e.cfg.Transport {
	case transportWebsocket, transportSSE, transportHTTP:
		return e.cfg.Transport
	}
	if len(s.comps) > 0 {
		return transportWebsocket
	}
	if s.waits() || s.watching() {
		return transportSSE
	}
	return transportHTTP
}

// borrow is the pending session id for an HTTP message from r: the
// page's owner, before it expires. Unlike take, it leaves the session
// pending, with a new expiry, so the next message finds it; a websocket
// that joins takes it over.
func (e *Engine) borrow(id string, r *http.Request) *Session {
	for {
		v, ok := e.pending.Load(id)
		if !ok {
			return nil
		}
		p := v.(*pendingSession)
		if p.owner != e.owner(r) || time.Now().After(p.expires) {
			return nil
		}
		next := &pendingSession{s: p.s, owner: p.owner, expires: time.Now().Add(e.cfg.SessionTTL)}
		if e.pending.CompareAndSwap(id, v, next) {
			p.s.reached.Store(true)
			return p.s
		}
	}
}

// revoke ends pending session id, s, whose owner is gone.
func (e *Engine) revoke(id string, s *Session) {
	if v, ok := e.pending.Load(id); ok && v.(*pendingSession).s == s && e.pending.CompareAndDelete(id, v) {
		e.release(s)
	}
}

// reload tells the browser that session id is gone for r, naming the
// check that failed.
func (e *Engine) reload(id string, r *http.Request, ref int) serverMsg {
	return serverMsg{T: "reload", Ref: ref, Why: e.whyGone(id, r)}
}

// whyGone names the check a session lookup for r failed: see
// serverMsg.Why.
func (e *Engine) whyGone(id string, r *http.Request) string {
	if v, ok := e.sockets.Load(id); ok {
		if v.(*pendingSession).owner != e.owner(r) {
			return "owner"
		}
		return "taken"
	}
	v, ok := e.pending.Load(id)
	if !ok {
		return "unknown"
	}
	p := v.(*pendingSession)
	if p.owner != e.owner(r) {
		return "owner"
	}
	if time.Now().After(p.expires) {
		return "expired"
	}
	return "unknown"
}

// sameOrigin refuses a request another site's page made: a browser sends
// Origin on POST and on cross-origin GETs. Its scheme must be the
// request's too, where that is known (see requestScheme).
func sameOrigin(r *http.Request) bool {
	o := r.Header.Get("Origin")
	if o == "" {
		return r.Header.Get("Sec-Fetch-Site") != "cross-site"
	}
	u, err := url.Parse(o)
	if err != nil || u.Host != r.Host {
		return false
	}
	scheme := requestScheme(r)
	return scheme == "" || strings.EqualFold(u.Scheme, scheme)
}

// requestScheme is "https" for a TLS connection, else what a proxy that
// ended TLS says in X-Forwarded-Proto, else "" (not known). A page on
// another site can't set that header (a fetch would need a preflight,
// a websocket can't), so it only ever narrows what sameOrigin takes.
func requestScheme(r *http.Request) string {
	if r.TLS != nil {
		return "https"
	}
	p, _, _ := strings.Cut(r.Header.Get("X-Forwarded-Proto"), ",")
	return strings.ToLower(strings.TrimSpace(p))
}

func (e *Engine) servePost(w http.ResponseWriter, r *http.Request) {
	if !sameOrigin(r) || !strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
		http.Error(w, "live: forbidden", http.StatusForbidden)
		return
	}
	var m clientMsg
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, e.maxMessage())).Decode(&m); err != nil {
		http.Error(w, "live: bad message", http.StatusBadRequest)
		return
	}
	e.reclaim(r.PathValue("id"), m.K, r)
	s := e.borrow(r.PathValue("id"), r)
	if s == nil {
		e.writeMsgs(w, r, []serverMsg{e.reload(r.PathValue("id"), r, m.Ref)})
		return
	}
	if (m.T == "join" || m.J) && m.K != "" {
		s.key.Store(&m.K)
	}
	s.hmu.Lock()
	defer s.hmu.Unlock()
	if m.Ref != 0 && m.Ref == s.lastRef {
		e.writeMsgs(w, r, s.lastReply) // a retry: the handler ran already
		return
	}
	if m.T != "join" {
		ok, flood := s.allow()
		if flood {
			http.Error(w, "live: too many events", http.StatusTooManyRequests)
			return
		}
		if !ok {
			e.writeMsgs(w, r, []serverMsg{s.tooMany(m.Ref)})
			return
		}
	}
	ctx, cancel := context.WithTimeout(withBase(r.Context(), w, r), 30*time.Second)
	defer cancel()
	var msgs []serverMsg
	if m.J && !s.joinedHTTP {
		msgs = s.handle(ctx, clientMsg{T: "join"})
	}
	s.joinedHTTP = s.joinedHTTP || m.J || m.T == "join"
	msgs = append(msgs, s.handle(ctx, m)...)
	if m.Ref != 0 { // a join runs again safely, and may come after what was sent with it
		s.lastRef, s.lastReply = m.Ref, msgs
	}
	e.writeMsgs(w, r, msgs)
}

// handle answers one message from the browser, on any transport but the
// websocket's join.
func (s *Session) handle(ctx context.Context, m clientMsg) []serverMsg {
	switch m.T {
	case "join":
		msgs := []serverMsg{{T: "render", Ref: m.Ref, Patch: s.RenderContext(ctx)}}
		if s.waits() {
			msgs[0].Pending = true
			// What the page loads once the browser is there arrives on
			// the event stream, so the join answers at once.
			bctx := context.WithoutCancel(ctx)
			if b, ok := ctx.Value(baseKey{}).(base); ok {
				bctx = withBase(bctx, nil, b.r) // the reply is written by then
			}
			s.e.background(bctx, func(ctx context.Context) {
				cctx, cancel := context.WithTimeout(ctx, 30*time.Second)
				defer cancel()
				if p, ok := s.connected(cctx); ok {
					s.enqueue(serverMsg{T: "ok", Patch: p})
				}
			})
		} else {
			s.connected(ctx) // starts what it watches; it sends nothing
		}
		return msgs
	case "resync":
		return []serverMsg{{T: "render", Ref: m.Ref, Patch: s.RenderContext(ctx)}}
	case "seen":
		hidden, _ := m.Args["hidden"].(bool)
		s.setHidden(hidden)
	case "event":
		p := s.ComponentEvent(ctx, m.C, m.Name, m.Args)
		to := s.takeMove(m.At, &p)
		msgs := []serverMsg{{T: "ok", Ref: m.Ref, Patch: p}}
		if to != "" {
			msgs = append(msgs, serverMsg{T: "ok", Patch: s.patchTo(ctx, to)})
		}
		return msgs
	case "patch":
		return []serverMsg{{T: "ok", Ref: m.Ref, Patch: s.patchTo(ctx, m.URL)}}
	}
	return []serverMsg{{T: "ok", Ref: m.Ref}}
}

func (e *Engine) writeMsgs(w http.ResponseWriter, r *http.Request, msgs []serverMsg) {
	nosniff(w)
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	e.writeJSON(w, r, msgs)
}

// maxQueued bounds the messages waiting for a browser that isn't reading.
const maxQueued = 256

// enqueue queues a message for the event stream.
func (s *Session) enqueue(m serverMsg) {
	s.outMu.Lock()
	if len(s.out) >= maxQueued {
		// Nobody reads them: the browser resyncs from the next one.
		s.out = s.out[len(s.out)-maxQueued/2:]
	}
	s.out = append(s.out, m)
	s.outMu.Unlock()
	select {
	case s.outSig <- struct{}{}:
	default:
	}
}

func (s *Session) drain() []serverMsg {
	s.outMu.Lock()
	defer s.outMu.Unlock()
	out := s.out
	s.out = nil
	return out
}

// serveEvents streams the messages a session sends outside a reply, as
// server-sent events.
func (e *Engine) serveEvents(w http.ResponseWriter, r *http.Request) {
	if !sameOrigin(r) {
		http.Error(w, "live: forbidden", http.StatusForbidden)
		return
	}
	id := r.PathValue("id")
	s := e.borrow(id, r)
	if s == nil && e.whyGone(id, r) == "taken" {
		w.WriteHeader(http.StatusNoContent) // a websocket carries it: the stream isn't needed
		return
	}
	fl, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "live: streaming unsupported", http.StatusInternalServerError)
		return
	}
	h := w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-store")
	h.Set("X-Accel-Buffering", "no")
	if s == nil {
		writeEvent(w, e.reload(id, r, 0))
		fl.Flush()
		return
	}
	_, _ = fmt.Fprint(w, ": open\n\n")
	fl.Flush()
	s.connection(1)
	defer s.connection(-1)
	owner, checked := e.owner(r), time.Now()
	beat := time.NewTicker(15 * time.Second)
	defer beat.Stop()
	for {
		for _, m := range s.drain() {
			writeEvent(w, m)
		}
		fl.Flush()
		select {
		case <-r.Context().Done():
			return
		case <-s.outSig:
		case <-beat.C:
			if e.cfg.OwnerValid != nil && time.Since(checked) >= ownerCheckEvery {
				checked = time.Now()
				if !e.ownerValid(r, owner) {
					e.revoke(id, s)
					writeEvent(w, serverMsg{T: "reload", Why: "owner"})
					fl.Flush()
					return
				}
			}
			if e.borrow(id, r) == nil {
				return // taken by a websocket, or expired
			}
			_, _ = fmt.Fprint(w, ": beat\n\n")
		}
	}
}

func writeEvent(w http.ResponseWriter, m serverMsg) {
	b, _ := json.Marshal(m)
	_, _ = fmt.Fprintf(w, "data: %s\n\n", b)
}

// servePoll answers with the messages queued outside a reply, waiting
// up to 25 seconds for one.
func (e *Engine) servePoll(w http.ResponseWriter, r *http.Request) {
	if !sameOrigin(r) {
		http.Error(w, "live: forbidden", http.StatusForbidden)
		return
	}
	s := e.borrow(r.PathValue("id"), r)
	if s == nil && e.whyGone(r.PathValue("id"), r) == "taken" {
		select { // a websocket carries it
		case <-r.Context().Done():
		case <-time.After(2 * time.Second):
		}
		e.writeMsgs(w, r, []serverMsg{})
		return
	}
	if s == nil {
		e.writeMsgs(w, r, []serverMsg{e.reload(r.PathValue("id"), r, 0)})
		return
	}
	s.setLeft(false)
	t := time.NewTimer(25 * time.Second)
	defer t.Stop()
	for {
		if msgs := s.drain(); len(msgs) > 0 {
			e.writeMsgs(w, r, msgs)
			return
		}
		select {
		case <-r.Context().Done():
			return
		case <-t.C:
			e.writeMsgs(w, r, []serverMsg{})
			return
		case <-s.outSig:
		}
	}
}

// takeMove takes out of an event's patch the command that moves the page
// to another address of its own, and returns the address: the server then
// sends the page there at once, where the browser would ask for it in a
// second round trip. It returns "" when the browser has to go itself: it
// isn't at the page's own path (at), the address is another page's or has
// a hash, or the handler sends it elsewhere too.
func (s *Session) takeMove(at string, p *Patch) string {
	if at == "" || p.Error != "" || p.Page != "" {
		return ""
	}
	move := -1
	for i, c := range p.JS {
		if !navOps[c.Op] {
			continue
		}
		if move >= 0 || c.Op != "patch" || c.Target != "" {
			return ""
		}
		move = i
	}
	if move < 0 {
		return ""
	}
	to, _ := p.JS[move].Arg.(string)
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.req == nil || s.req.URL.EscapedPath() != at {
		return ""
	}
	u, err := url.Parse(to)
	if err != nil || u.Scheme != "" || u.Host != "" || u.Fragment != "" || s.req.URL.ResolveReference(u).EscapedPath() != at {
		return ""
	}
	p.JS = slices.Delete(slices.Clone(p.JS), move, move+1)
	return to
}

// patchTo moves the page to u, an address of the same route: the page
// stays, its HandleParams runs and what changed goes back. An address
// of another route, or a page without HandleParams, answers with a
// command to navigate there instead.
func (s *Session) patchTo(ctx context.Context, raw string) Patch {
	s.mu.Lock()
	if s.req == nil {
		s.mu.Unlock()
		return s.fail(ctx, errors.New("live: this session has no page request to patch"), nil)
	}
	u, err := s.req.URL.Parse(raw)
	ok := err == nil && (u.Host == "" || u.Host == s.req.Host) && s.e.sameRoute(s.req.URL, u) &&
		(reflect.ValueOf(s.page).MethodByName("HandleParams").IsValid() || s.hasURLFields() || s.loads())
	s.mu.Unlock()
	if !ok {
		// Another route, or a page that takes no new address (Mount may
		// need what the route's middleware loads): load it anew.
		return Patch{JS: []Command{{Op: "visit", Arg: raw}}}
	}
	u.Scheme, u.Host = "", ""
	return s.within(ctx, u.RequestURI(), func(ctx context.Context) Patch { return s.patchIn(ctx, u) })
}

// patchIn moves the page to u, a page of its route.
func (s *Session) patchIn(ctx context.Context, u *url.URL) Patch {
	s.mu.Lock()
	defer s.mu.Unlock()
	defer s.finishFields()
	ctx = bindRequest(context.WithValue(ctx, sessionKey{}, s))
	s.injectAll(ctx)
	s.js, s.emits = nil, nil
	req := s.req.Clone(ctx)
	req.URL = u
	req.RequestURI = u.RequestURI()
	pv := reflect.ValueOf(s.page)
	previous := s.req
	rollback := s.fillAllURL(u.Query())
	accepted := false
	defer func() {
		if !accepted {
			s.dropLoaded()
			s.req = previous
			rollback()
		}
	}()
	s.refreshFields(ctx, u)
	s.dropLoaded()
	s.fieldsAt = loadsAt(ctx)
	if err := callHook(pv, "HandleParams", ctx, req); err != nil {
		return s.fail(ctx, err, s.js)
	}
	s.req = pageRequest(req)
	s.layout.stale = true // it may show the address
	trees, err := s.update(ctx, "", nil)
	if err != nil {
		return s.fail(ctx, err, s.js)
	}
	p := s.stamp(Patch{Trees: trees, JS: s.js})
	accepted = true
	p.URL = s.req.URL.RequestURI()
	return p
}

func (e *Engine) sameRoute(a, b *url.URL) bool {
	if e.cfg.SameRoute != nil {
		return e.cfg.SameRoute(a, b)
	}
	return a.Path == b.Path
}

// PushPatch moves the page whose event handler is running to u, an
// address of the same route: the browser's address changes and the
// page's HandleParams runs, without a new page load. An address of
// another route, or a page without HandleParams, is a PushNavigate.
func PushPatch(ctx context.Context, u string) {
	Push(ctx, Command{Op: "patch", Arg: u})
}

// PushNavigate goes to u: in place, keeping the browser's scripts and
// styles, when u is another live page with the same ones; else as a
// full page load. Command{Op: "navigate"} stays a full load.
func PushNavigate(ctx context.Context, u string) {
	Push(ctx, Command{Op: "visit", Arg: u})
}
