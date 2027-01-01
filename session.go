package live

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"unicode"

	"github.com/liveforge/laravel-go-liveview/internal/requestfield"
	"github.com/liveforge/laravel-go-liveview/internal/testhook"
)

// verifyTracking renders every tracked update again in full and checks
// the result: on in tests (LIVE_VERIFY=0 turns it off, to measure) and
// with LIVE_VERIFY=1.
var verifyTracking = testing.Testing() && os.Getenv("LIVE_VERIFY") != "0" || os.Getenv("LIVE_VERIFY") == "1"

// Session is one visitor's live page: its state, its event handlers and
// the HTML the browser holds.
type Session struct {
	posts    map[postSite]postBinding // current rendered POST forms, under mu
	lastPost *postResult              // most recent POST reply, under mu
	track    bool                     // this render may skip parts the browser holds (track.go)
	e        *Engine
	id       string
	page     any
	// flash is what the form whose redirect brought the page here
	// flashed (receipt.go), until the page moves again.
	flash map[string]any

	// states are the States the page and its live components own, by
	// their shared value (state.go).
	states map[any]stateRef

	// refs mirror the page script's refs (pagescripts.go): what the
	// browser last sent, for the page instance refsPage; refsOut are those
	// the server set since the last reply.
	refsMu   sync.Mutex
	refs     map[string]any
	refsPage any
	refsOut  map[string]any
	refsTag  string // the page script's module, for its refs' initial values

	// What the browser shows before the server does (ahead.go), by place:
	// drawn since the page loaded, the hash the browser has, and those not
	// sent yet.
	aheadDone map[string]bool
	aheadHash map[string]uint64
	aheadOut  map[string]string

	mu sync.Mutex
	sh *shadow // what the browser holds
	js []Command

	emits   []emitted
	asks    map[string]bool        // handlers live.Confirm asked about, under mu
	key     atomic.Pointer[string] // the loaded page that joined: see Engine.reclaim
	again   []Answer               // redirects to the page's own address, under mu
	streams map[*streamCore]bool   // streams the last render wrote
	// What its page and components Watch: the watchers by path, the
	// changes its running handler made, the last change the page's fields
	// have seen, and whether the browser knows, hides the page, or left it.
	watchers  map[string]*rowWatcher
	own       ownChanges
	fieldsAt  uint64
	toldWatch bool
	hidden    atomic.Bool
	left      atomic.Bool
	// shownFlash says flash is from the last event's web.Back(), and
	// flashRead which of its keys a template drew.
	shownFlash bool
	flashRead  map[string]bool
	comps      map[string]*liveEntry // live components by identity path
	byCID      map[string]string     // DOM id -> path
	nextC      int
	// layout is the live layout around the page (livelayout.go), nextL
	// numbers it and the components in it, and layoutWaits says its
	// Connected hasn't run.
	layout      heldLayout
	nextL       int
	layoutWaits atomic.Bool
	joined      bool // a browser has joined: Connected has run
	// born is when the page rendered; reached says a browser has sent
	// it a message since: MaxSessions evicts the oldest unreached first.
	born    time.Time
	reached atomic.Bool
	// limit is the browser's event allowance (EventRate).
	limit eventLimit
	// suspended says a render showed a <Suspense> fallback, which the
	// page renders again once a browser joins.
	suspended atomic.Bool
	// deferred are the deferred methods' values (defer.go).
	deferMu  sync.Mutex
	deferred map[string]any
	deferAt  map[string]uint64 // by key too: the last change each is sure to have seen
	// fromRequest are the keys of those that read the request.
	fromRequest map[string]bool
	// With Config.Dev, the owner's fields each value was kept with, and
	// the values found stale already (staleDeferred).
	deferSeen   map[string]string
	deferWarned map[string]bool
	// prefetching is the prefetch going on, or done, for the page
	// (defer.go); eager says a <Suspense eager> showed its fallback, so
	// the prefetch starts with the first paint.
	prefetching *prefetchRun
	eager       atomic.Bool
	// ready says a navigate's prefetch finished in time: its <Suspense>
	// shows the content at once.
	ready atomic.Bool

	v   int           // the version of the trees the browser holds after the last reply
	req *http.Request // the page's request, for patches
	tr  string        // the transport the page starts with

	hmu        sync.Mutex  // HTTP messages run one at a time
	lastRef    int         // the last HTTP message's ref
	lastReply  []serverMsg // and its reply, sent again for a retry
	joinedHTTP bool        // a join came over HTTP, or a message sent with it: see clientMsg.J

	// Forms (forms.go): failing fields by handler, and the last one sent.
	errs     map[string]*formFailure
	lastForm string

	// Server push (pubsub.go): messages waiting for their listeners.
	listening  atomic.Bool // a listener was ever registered
	inMu       sync.Mutex
	inbox      []inbound
	delivering bool

	// Failures (failure.go): the errors whose page the browser may load.
	failMu   sync.Mutex
	failures map[int]error
	failN    int
	// caught is the page of an error a render caught (a <Suspense>
	// showing its error slot), for the next patch to open; "" for none.
	caught       string
	caughtStatus int

	// Uploads (upload.go): the session's temporary files.
	upMu  sync.Mutex
	dir   directs // presigned uploads waiting to finish
	files map[string]*File

	// Background work (async.go): the Async runs going on, and whether
	// work started before the browser joined waits for it.
	asyncMu      sync.Mutex
	asyncs       map[*asyncRun]bool
	pendingStart atomic.Bool
	painted      bool // the first render is done; s.mu guards it
	// first is the first render, the HTML the browser shows, until the
	// browser joins: the join's trees come from it, and the browser
	// keeps its page as it is (RenderContext).
	first string

	// Connections (presence.go): how many are open, and what runs when
	// the last closes or one opens again.
	awayMu  sync.Mutex
	conns   int
	awayFns map[string]func(away bool)

	outMu  sync.Mutex
	out    []serverMsg   // messages for the browser outside a reply (SSE, poll)
	outSig chan struct{} // signalled when out grows
}

// Command is a client-side command a handler pushes with Push.
type Command struct {
	Op     string `json:"op"`
	Target string `json:"target,omitempty"`
	Arg    any    `json:"arg,omitempty"`
}

// navOps are the commands whose Arg is an address the browser goes to.
var navOps = map[string]bool{"navigate": true, "visit": true, "patch": true, "url": true}

// MarshalJSON sends c, but never an address with a scheme that runs
// script (javascript:, data:, …): a navigation there, which may carry
// a user's value, goes nowhere. Every command reaches the browser
// through here, whoever built it.
func (c Command) MarshalJSON() ([]byte, error) {
	type plain Command
	if u, ok := c.Arg.(string); ok && navOps[c.Op] && !safeURL(u) {
		log.Printf("live: refused to send the browser to %q: only relative, http(s), mailto and tel addresses are followed", u)
		c = Command{Op: "noop"}
	}
	return json.Marshal(plain(c))
}

// Patch is the answer to an event: the render trees that changed, as
// changes to the trees the browser holds.
type Patch struct {
	// Trees has an entry per live instance whose tree changed, parents
	// first; the page is "c0".
	Trees []TreeEntry `json:"trees,omitempty"`
	// JS are commands pushed while handling the event.
	JS []Command `json:"js,omitempty"`
	// Error is the visitor-safe text of a failed event, Status the HTTP
	// status its error stands for, and Page, when set, the address of
	// the error's page, shown over the live page instead.
	Error  string `json:"error,omitempty"`
	Status int    `json:"status,omitempty"`
	Page   string `json:"page,omitempty"`
	// V is the version of the trees after this patch, Base the version
	// it changes: a browser holding another version asks for a resync.
	// A full render has no Base.
	V    int `json:"v,omitempty"`
	Base int `json:"base,omitempty"`
	// URL is the page's new address after a patch.
	URL string `json:"url,omitempty"`
	// Listen tells a page on the HTTP transport to open the event stream:
	// it listens for messages the server publishes.
	Listen bool `json:"listen,omitempty"`
	// Errors are a form's failing fields after this event; Valid says
	// the form that had errors passed.
	Errors map[string][]string `json:"errors,omitempty"`
	// FailureID identifies this submission. ActiveFailures keeps the
	// browser's field markers in sync after sibling patches and resets.
	FailureID      string   `json:"failureID,omitempty"`
	ActiveFailures []string `json:"activeFailures,omitempty"`
	Valid          bool     `json:"valid,omitempty"`
	// Pending, on a join's reply, says the page's Connected runs: its
	// patch follows outside the reply.
	Pending bool `json:"pending,omitempty"`
	// Held, on a join's reply, says the page the browser shows is these
	// trees already: it takes them without touching the page.
	Held bool `json:"held,omitempty"`
	// Refs are the page script's refs the server set while handling the
	// event (live.SetRef, a component's set), for the browser's refs.
	Refs map[string]any `json:"refs,omitempty"`
	// Ahead are closed components as they look open, by their place, for
	// the browser to show at once (ahead.go).
	Ahead map[string]string `json:"ahead,omitempty"`
	// Layout is what changed around the page, in a live layout.
	Layout *layoutChange `json:"layout,omitempty"`
}

type sessionKey struct{}

func newSession(e *Engine, page any) (*Session, error) {
	if reflect.TypeOf(page).Kind() != reflect.Pointer {
		return nil, fmt.Errorf("page %T must be a pointer", page)
	}
	s := &Session{e: e, id: newID(), page: page, comps: map[string]*liveEntry{}, streams: map[*streamCore]bool{}, byCID: map[string]string{}, sh: newShadow(&e.statics), outSig: make(chan struct{}, 1)}
	if testhook.On.Load() {
		testhook.Put(s.id, s.state)
	}
	return s, nil
}

// state is the page's struct, or the live component's with DOM id cid,
// for livetest.State.
func (s *Session) state(cid string) (any, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if cid == "" {
		return s.page, true
	}
	if en := s.comps[s.byCID[cid]]; en != nil {
		return en.inst.Interface(), true
	}
	return nil, false
}

// ID is the session's id, written into the page's root element.
func (s *Session) ID() string { return s.id }

// Page is the session's page instance.
func (s *Session) Page() any { return s.page }

func (s *Session) renderRoot(ctx context.Context) (string, error) {
	html, _, err := s.renderInitial(ctx)
	return html, err
}

// Capture the title while the page still owns this operation's request.
func (s *Session) renderInitial(ctx context.Context) (string, string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	defer s.finishFields()
	out, err := s.e.renderPage(s.renderContext(ctx), s, s.page)
	if err != nil {
		return "", "", err
	}
	s.pendingStart.Store(s.pendingWork())
	s.painted = true
	s.first = out
	s.tr = s.e.transportFor(s)
	return s.wrap(stripMarkers(out)), titleOf(s.page), nil
}

// pageTrees are a page render's trees, in render order.
func pageTrees(out string) (map[string]*tframe, []string) {
	root, insts, order := parseTree(out)
	insts["c0"] = root
	return insts, append([]string{"c0"}, order...)
}

// componentTrees are a live component render's trees, in render order.
func componentTrees(out string) (map[string]*tframe, []string) {
	_, insts, order := parseTree(out)
	return insts, order
}

// html is the page's HTML, rendered again: the session keeps no HTML.
func (s *Session) html() string {
	out, err := s.e.renderPage(context.Background(), s, s.page)
	if err != nil {
		return "live: " + err.Error()
	}
	return stripMarkers(out)
}

// send is what changed for the browser in the trees of a render.
func (s *Session) send(insts map[string]*tframe, order []string) []TreeEntry {
	e := s.sh.entries(insts, order)
	s.sh.forget()
	return e
}

func (s *Session) wrap(html string) string {
	tr := ""
	if s.tr != "" {
		tr = ` data-lv-transport="` + s.tr + `"`
	}
	if s.e.cfg.Dev {
		tr += ` data-lv-dev` // the browser shows script errors over the page
	}
	if s.watching() {
		s.toldWatch = true
		tr += ` data-lv-watch` // the browser says when nobody looks
	}
	if s.e.cfg.Presign != nil {
		tr += ` data-lv-presign` // ask before each upload where it goes
	}
	return `<div data-lv-root data-lv-session="` + s.id + `"` + tr + `>` + html + `</div>`
}

// Push queues browser commands from inside an event handler; they run
// before the patch. Package js builds them: Push(ctx, js.Show("#m")).
func Push(ctx context.Context, cmds ...JS) {
	if s, ok := ctx.Value(sessionKey{}).(*Session); ok {
		for _, c := range cmds {
			s.js = append(s.js, c.JS()...)
		}
	}
}

// JS is what Push sends: a Command, or a js.Cmd from package js.
type JS interface{ JS() []Command }

// JS makes a Command a JS.
func (c Command) JS() []Command { return []Command{c} }

// Event runs the page's handler name with args, renders the page again
// and returns what changed. Calls run one at a time.
func (s *Session) Event(ctx context.Context, name string, args map[string]any) Patch {
	return s.ComponentEvent(ctx, "", name, args)
}

// ComponentEvent runs handler name of the live component whose DOM id is
// cid ("" for the page), renders that component again and returns what
// changed in it.
func (s *Session) ComponentEvent(ctx context.Context, cid, name string, args map[string]any) Patch {
	start := time.Now()
	owner := ""
	if s.e.cfg.Dev {
		owner = s.ownerName(cid) // before it runs: a form may close as it saves
	}
	p := s.within(ctx, s.address(), func(ctx context.Context) Patch {
		return s.componentEvent(ctx, cid, name, args)
	})
	s.observe(ctx, cid, owner, name, start, p)
	return p
}

func (s *Session) componentEvent(ctx context.Context, cid, name string, args map[string]any) Patch {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.componentEventLocked(ctx, cid, name, args)
}

// componentEventLocked is componentEvent with s.mu held.
func (s *Session) componentEventLocked(ctx context.Context, cid, name string, args map[string]any) Patch {
	defer s.finishFields()
	ctx = bindRequest(context.WithValue(ctx, sessionKey{}, s))
	s.injectAll(ctx)
	s.js, s.emits, s.again = nil, nil, nil
	s.own.start()
	defer s.endOwn()
	if !strings.HasPrefix(name, "$") && s.shownFlash {
		s.flash, s.shownFlash = nil, false // seen since the last event
	}
	target := s.page
	var entry *liveEntry
	path := ""
	if cid != "" {
		path = s.byCID[cid]
		entry = s.comps[path]
		if entry == nil {
			return s.fail(ctx, &PublicError{Msg: "live: that component is gone; reload the page"}, nil)
		}
		target = entry.inst.Interface()
		ctx = bindRequest(context.WithValue(ctx, componentKey{}, path))
		injectRequest(ctx, target)
	}
	var shown map[string][]string // a form's errors, for the browser
	valid := false
	before := s.stateVersions()
	run := func(ctx context.Context, ev Event) (err error) {
		target, name, args := ev.Target, ev.Name, ev.Args
		switch name {
		case SetEvent:
			field, _ := args["field"].(string)
			if ref, ok := strings.CutPrefix(field, refField); ok && target == s.page {
				// A ref passed to a component's State prop.
				err = s.browserRefs(map[string]any{ref: args["value"]}, true)
				break
			}
			err = setField(target, field, args["value"])
		case refsEvent:
			if target != s.page {
				err = &PublicError{Msg: "live: refs belong to the page"}
				break
			}
			err = s.browserRefs(args, false)
		case uploadEvent:
			err = s.applyUpload(ctx, target)
		case dismissErrorsEvent:
			id, _ := args["id"].(string)
			s.dismissErrors(id)
		case refreshEvent:
			s.refreshStale()
		case ValidateEvent:
			shown, err = s.validateField(ctx, target, args)
			valid = err == nil && len(shown) == 0
		case RecoverEvent:
			err = s.recoverForm(ctx, target, args)
		case loadEvent:
			if en := s.entryOf(target); en != nil && en.component().load.failed != "" {
				s.loadMount(ctx, s.byCID[en.cid], en, en.loadHook)
			}
		case ActionEvent:
			shown, err = s.actionDone(ctx, target, args)
			valid = err == nil && len(shown) == 0
		default:
			if s.e.receiptOnly(name) {
				// A form's lv-success or lv-error: run by its receipt.
				err = &NoHandlerError{Name: name, Page: fmt.Sprintf("%T", target)}
				break
			}
			if err = s.e.browserMayCall(target, name); err != nil {
				break
			}
			err = s.call(ctx, target, name, args)
			if fe := s.e.fieldErrors(err); fe != nil {
				s.setErrors(name, fe)
				s.keepInput(name, target, args)
				shown, err = fe, nil
			} else if err == nil && s.errs[name] != nil {
				s.setErrors(name, nil)
				valid = true
			}
			if en := s.entryOf(target); err == nil && shown == nil && en != nil && en.ct.forms[name] != nil {
				s.closeAround(en)
			}
		}
		return err
	}
	if entry != nil && entry.held(name) {
		return s.fail(ctx, errLoading, s.js)
	}
	h := run
	if mw := s.e.cfg.Middleware; len(mw) > 0 {
		h = func(ctx context.Context, ev Event) (err error) {
			defer func() {
				if r := recover(); r != nil {
					err = recovered("live: middleware panicked on %s: %v", ev.Name, r)
				}
			}()
			return chain(run, mw)(ctx, ev)
		}
	}
	err := h(ctx, Event{Page: s.page, Target: target, Name: name, Args: args})
	if err != nil {
		return s.fail(ctx, err, s.js)
	}
	// Emitted events run their parents' handlers; the render then starts
	// at the outermost component whose state may have changed.
	for n := 0; len(s.emits) > 0; n++ {
		if n == 64 {
			return s.fail(ctx, errors.New("live: emitted events keep emitting"), s.js)
		}
		em := s.emits[0]
		s.emits = s.emits[1:]
		from := s.comps[em.from]
		if from == nil {
			continue
		}
		h, ok := from.on[em.name]
		if !ok {
			continue // nobody listens
		}
		var parent any = s.page
		pctx := context.WithValue(ctx, componentKey{}, "")
		if from.parent != "" {
			pe := s.comps[from.parent]
			if pe == nil {
				continue
			}
			parent = pe.inst.Interface()
			pctx = context.WithValue(ctx, componentKey{}, from.parent)
		}
		if err := s.call(pctx, parent, h, map[string]any{"$args": em.args}); err != nil {
			return s.fail(ctx, err, s.js)
		}
		if len(from.parent) < len(path) {
			path = from.parent
		}
	}
	if len(s.again) > 0 {
		s.takeAgain(ctx)
		if err := s.refresh(ctx); err != nil {
			return s.fail(ctx, err, s.js)
		}
		path = ""
	}
	if path, err = s.reloadOwn(ctx, path); err != nil {
		return s.fail(ctx, err, s.js)
	}
	// A State the event changed draws its owner again; one given a ref
	// writes the ref.
	s.refStates(before)
	path = s.statePath(path, before)
	if path == "" {
		entry = nil
	} else {
		entry = s.comps[path]
	}
	trees, err := s.update(ctx, path, entry)
	if err != nil {
		return s.fail(ctx, err, s.js)
	}
	s.shown(ctx)
	s.sayStatus(ctx)
	var failureID string
	if len(shown) > 0 {
		if f := s.errs[s.lastForm]; f != nil {
			failureID = f.id
		}
	}
	return s.stamp(Patch{Trees: trees, JS: s.js, Listen: s.upgrade(), FailureID: failureID, Errors: shown, Valid: valid, Refs: s.takeRefsOut()})
}

// upgrade moves a page on the HTTP transport that started listening to
// the event stream, which carries what the server publishes; s.mu is held.
func (s *Session) upgrade() bool {
	if s.tr != transportHTTP || !(s.listening.Load() && hub.count(s) > 0 || s.running()) {
		return false
	}
	s.tr = transportSSE
	return true
}

// stamp versions a patch of changes; s.mu is held.
func (s *Session) stamp(p Patch) Patch {
	p.ActiveFailures = s.activeFailures()
	p.Layout = s.takeLayout()
	p.Ahead = s.takeAhead()
	s.first = ""
	s.failMu.Lock()
	if s.caught != "" && p.Page == "" {
		p.Page, p.Status = s.caught, s.caughtStatus
	}
	s.caught, s.caughtStatus = "", 0
	s.failMu.Unlock()
	if len(p.Trees) > 0 {
		p.Base = s.v
		s.v++
		p.V = s.v
	}
	return p
}

// connected runs the page's Connected hook the first time a browser
// joins, and returns what it changed; false when there is nothing to send.
func (s *Session) connected(ctx context.Context) (Patch, bool) {
	s.mu.Lock()
	if s.joined || !s.waits() {
		if !s.joined {
			s.joined = true
			s.watch(ctx)
		}
		s.mu.Unlock()
		return Patch{}, false
	}
	s.mu.Unlock()
	sent := false
	p := s.within(ctx, s.address(), func(ctx context.Context) Patch {
		p, ok := s.connectedIn(ctx)
		sent = ok
		return p
	})
	return p, sent || p.JS != nil
}

func (s *Session) connectedIn(ctx context.Context) (Patch, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.joined {
		return Patch{}, false
	}
	defer s.finishFields()
	ctx = bindRequest(context.WithValue(ctx, sessionKey{}, s))
	s.injectAll(ctx)
	s.joined = true
	pv := reflect.ValueOf(s.page)
	hook := pv.MethodByName("Connected").IsValid()
	if !hook && !s.layoutWaits.Load() && !s.suspended.Load() && !s.pendingStart.Load() {
		s.watch(ctx)
		return Patch{}, false
	}
	s.js, s.emits = nil, nil
	if hook {
		if err := connectedHook(pv, ctx); err != nil {
			return s.fail(ctx, err, s.js), true
		}
	}
	if err := s.connectLayout(ctx); err != nil {
		return s.fail(ctx, err, s.js), true
	}
	if s.suspended.Load() {
		s.prefetch(ctx, s.page)
	}
	if s.pendingStart.Swap(false) {
		s.layout.stale = true // the layout may have started some
		s.startPendingWork(ctx)
	}
	trees, err := s.update(ctx, "", nil)
	if err != nil {
		return s.fail(ctx, err, s.js), true
	}
	return s.stamp(Patch{Trees: trees, JS: s.js}), true
}

// waits reports whether the page renders again once a browser joins:
// it or its live layout has a Connected hook, it showed a <Suspense>
// fallback, or either started an Async's work before the join.
func (s *Session) waits() bool {
	return s.suspended.Load() || s.pendingStart.Load() || s.layoutWaits.Load() || reflect.ValueOf(s.page).MethodByName("Connected").IsValid()
}

// connectedHook runs Connected, which runs outside a request's handler,
// so a panic is its error instead of the process's end.
func connectedHook(pv reflect.Value, ctx context.Context) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = recovered("live: Connected panicked: %v", r)
		}
	}()
	return callHook(pv, "Connected", ctx, nil)
}

// update renders what an event at path changed: the live component there
// (the page for a nil entry), whose changes it returns, or the live
// layout around the page, whose go out with the next patch (stamp). A new
// address may be read anywhere: everything is drawn.
func (s *Session) update(ctx context.Context, path string, entry *liveEntry) ([]TreeEntry, error) {
	trees, err := s.updateIn(ctx, path, entry)
	if err == nil {
		s.watch(ctx)
	}
	return trees, err
}

func (s *Session) updateIn(ctx context.Context, path string, entry *liveEntry) ([]TreeEntry, error) {
	around := inLayout(path)
	moved := s.syncURL()
	// The layout first: a failed draw then leaves the page's trees as the
	// browser has them.
	if around || moved || s.layout.stale {
		if err := s.drawLayout(ctx); err != nil {
			return nil, err
		}
	}
	if around && !moved {
		return nil, nil
	}
	if moved || around {
		path, entry = "", nil
	}
	return s.updatePage(ctx, path, entry)
}

// updatePage renders the live component at path (the page for a nil
// entry) again and returns what changed. Parts whose values the browser already
// holds are skipped; if the diff finds a skipped part out of place, the
// render runs again in full.
func (s *Session) updatePage(ctx context.Context, path string, entry *liveEntry) ([]TreeEntry, error) {
	ctx = s.renderContext(ctx)
	// What a component's Slot[T] draws is its caller's template, read
	// against the caller: they are drawn together.
	for entry != nil && len(entry.ct.argSlots) > 0 {
		path = entry.parent
		entry = s.comps[path]
	}
	// Reconcile the complete set of rendered POST actions, including
	// removed forms and forms in slots, before accepting another POST.
	if s.pagePosts() {
		path, entry = "", nil
	}
	// A held fragment is not evidence that a form was removed.
	checkForms := s.checkFormsIn(path)
	draw := func() (string, error) {
		if entry != nil {
			return s.renderComponent(ctx, path, entry)
		}
		return s.e.renderPage(ctx, s, s.page)
	}
	render := func(track bool) (map[string]*tframe, []string, error) {
		clear(s.sh.pending)
		s.track = track
		defer func() { s.track = false }()
		out, err := draw()
		if err == nil && checkForms && s.reconcileForms(path, out) {
			// A different record may now occupy the same place in the page.
			clear(s.sh.pending)
			out, err = draw()
		}
		if err != nil {
			return nil, nil, err
		}
		if entry != nil {
			insts, order := componentTrees(out)
			return insts, order, nil
		}
		insts, order := pageTrees(out)
		return insts, order, nil
	}
	track := !s.e.cfg.NoTracking && !checkForms && !s.pagePosts()
	clear(s.streams)
	snap := s.sh.snapshot()
	insts, order, err := render(track)
	if err != nil {
		return nil, err
	}
	trees := s.send(insts, order)
	if s.sh.stale {
		s.sh.restore(snap)
		if insts, order, err = render(false); err != nil {
			return nil, err
		}
		trees = s.send(insts, order)
	}
	if track && verifyTracking {
		// Render in full and check the browser holds the same.
		full, order, err := render(false)
		if err != nil {
			return nil, err
		}
		if id := s.sh.differs(full, order); id != "" {
			err := fmt.Errorf("live: change tracking skipped a part of %s that changed. If a component of it embeds live.Pure, a method of that reads more than its fields and arguments; otherwise set Config.NoTracking and report it", id)
			log.Print(err)
			return nil, err
		}
	}
	s.streamsSent()
	return trees, nil
}

// streamsSent drops the stream items the browser now holds.
func (s *Session) streamsSent() {
	for c := range s.streams {
		c.sent()
	}
	clear(s.streams)
}

// renderComponent renders one live component again.
func (s *Session) renderComponent(ctx context.Context, path string, en *liveEntry) (string, error) {
	t, err := s.e.templates()
	if err != nil {
		return "", err
	}
	r := &renderPass{ctx: ctx, s: s, seen: map[string]bool{path: true}, count: map[string]int{}}
	out, err := s.e.execute(t, r, "x-"+en.ct.tag, en.inst.Interface(), path, en.cid)
	if err != nil {
		return "", err
	}
	if r.posts != nil {
		s.setPosts(r.posts, false)
	}
	s.drop(path, r.seen)
	return out, nil
}

type componentKey struct{}

type emitted struct {
	from string // the emitting component's path
	name string
	args []any
}

// Emit raises event name on the live component whose handler is
// running: the parent's @name="Handler" on its tag gets args. An event
// the parent doesn't handle is ignored. Emit works only in a live
// component's event handler.
func Emit(ctx context.Context, name string, args ...any) error {
	s, _ := ctx.Value(sessionKey{}).(*Session)
	path, _ := ctx.Value(componentKey{}).(string)
	if s == nil || path == "" {
		return errors.New("live: Emit outside a live component's event handler")
	}
	if args == nil {
		args = []any{}
	}
	s.emits = append(s.emits, emitted{from: path, name: name, args: args})
	return nil
}

// drop forgets the live components under path that the last render of
// path didn't reach.
func (s *Session) drop(path string, seen map[string]bool) {
	for p, en := range s.comps {
		if strings.HasPrefix(p, path+"/") && !seen[p] {
			delete(s.comps, p)
			delete(s.byCID, en.cid)
		}
	}
	if s.listening.Load() {
		hub.drop(s, func(p string) bool { return p == "" || s.comps[p] != nil })
	}
	s.stopAsync(func(p string) bool { return p == "" || s.comps[p] != nil })
}

// Render returns every instance's whole tree, for a browser that joins
// (or joins again): what it was sent before is forgotten. The page is
// rendered again, since the session keeps no rendered trees.
func (s *Session) Render() Patch { return s.RenderContext(context.Background()) }

// RenderContext is Render with the request's context, which the
// templates' Config.ContextFuncs get.
func (s *Session) RenderContext(ctx context.Context) Patch {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.renderLocked(ctx)
}

func (s *Session) renderLocked(ctx context.Context) Patch {
	drawn := s.sh.pending // by the page's first render
	s.sh = newShadow(&s.e.statics)
	first := s.first
	s.first = ""
	if first != "" && s.v == 0 {
		// The join of a page nothing changed since its first render: the
		// trees are that render's, and the browser, which shows it, keeps
		// its page.
		s.sh.pending = drawn
		insts, order := pageTrees(first)
		trees := s.sh.entries(insts, order)
		s.streamsSent()
		s.v++
		return Patch{Trees: trees, V: s.v, Held: true, Ahead: s.takeAhead()}
	}
	clear(s.streams)
	defer s.finishFields()
	ctx = context.WithValue(s.renderContext(ctx), sessionKey{}, s)
	out, err := s.e.renderPage(ctx, s, s.page)
	if err == nil && s.reconcileForms("", out) {
		out, err = s.e.renderPage(ctx, s, s.page)
	}
	if err != nil {
		return s.fail(ctx, err, nil)
	}
	insts, order := pageTrees(out)
	trees := s.sh.entries(insts, order)
	s.streamsSent()
	s.v++
	// The layout too, whole.
	s.layout.key, s.layout.was = "", "" // what the browser shows isn't known
	if err := s.drawLayout(ctx); err != nil {
		return s.fail(ctx, err, nil)
	}
	return Patch{Trees: trees, V: s.v, ActiveFailures: s.activeFailures(), Layout: s.takeLayout(), Ahead: s.takeAhead()}
}

var (
	ctxType = reflect.TypeOf((*context.Context)(nil)).Elem()
	errType = reflect.TypeOf((*error)(nil)).Elem()
)

// call runs a handler. A handler is an exported method taking a
// context.Context or a *web.Request and at most one more argument, and returning nothing,
// an error or a *web.Response. A struct argument binds args by field name (or `live`
// tag); any other argument takes the only value in args.
func (s *Session) call(ctx context.Context, target any, name string, args map[string]any) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = recovered("live: %s panicked: %v", name, r)
		}
	}()
	if name == "" || !unicode.IsUpper(rune(name[0])) || reservedMethods[name] {
		return &NoHandlerError{Name: name, Page: fmt.Sprintf("%T", target)}
	}
	m := reflect.ValueOf(target).MethodByName(name)
	if !m.IsValid() {
		return &NoHandlerError{Name: name, Page: fmt.Sprintf("%T", target)}
	}
	mt := m.Type()
	n := lead(mt, 0)
	if !eventShape(mt) || n == 0 && !s.asked(target, name) && !s.names(target, name) {
		return &NoHandlerError{Name: name, Page: fmt.Sprintf("%T", target)}
	}
	ctx = bindRequest(ctx)
	injectRequest(ctx, target)
	in := make([]reflect.Value, n, mt.NumIn())
	for i := range in {
		if mt.In(i) == ctxType {
			in[i] = reflect.ValueOf(ctx)
			continue
		}
		req := ctx.Value(requestfield.Key{})
		if req == nil {
			return fmt.Errorf("live: %T.%s takes a *web.Request, which only a page served with livelaravel has; take a context.Context", target, name)
		}
		in[i] = reflect.ValueOf(req)
	}
	if res, ok := args["$response"].(Response); ok {
		// A form's lv-success or lv-error: the route's answer, or nothing.
		switch {
		case mt.NumIn() == n+1 && mt.In(n) == responseType:
			in = append(in, reflect.ValueOf(res))
		case mt.NumIn() != n:
			return fmt.Errorf("live: %T.%s takes a live.Response or nothing, as a form's lv-success or lv-error", target, name)
		}
	} else if pos, ok := args["$args"].([]any); ok {
		// @click="Move(.ID, 1)": arguments by position.
		if len(pos) != mt.NumIn()-n {
			return &PublicError{Msg: fmt.Sprintf("live: %s takes %d arguments, got %d", name, mt.NumIn()-n, len(pos))}
		}
		for i, raw := range pos {
			v, err := convert(mt.In(i+n), raw)
			if err != nil {
				return publicErr(fmt.Sprintf("live: %s argument %d", name, i+1), err)
			}
			in = append(in, v)
		}
	} else if mt.NumIn() > n+1 {
		return &PublicError{Msg: fmt.Sprintf("live: %s takes %d arguments; pass them as @event=\"%s(…)\"", name, mt.NumIn()-n, name)}
	} else if mt.NumIn() == n+1 && s.e.validates(mt.In(n)) {
		v, err := s.bindForm(ctx, mt.In(n), args)
		if err != nil {
			return err
		}
		in = append(in, v)
	} else if mt.NumIn() == n+1 {
		v, err := bindArg(mt.In(n), args)
		if err != nil {
			return publicErr("live: "+name, err)
		}
		in = append(in, v)
	}
	if _, sent := args["$response"]; !sent && args["$args"] == nil && mt.NumIn() == n {
		if en, fields := s.ownForm(target, name); fields != nil {
			filled, err := s.checkOwn(ctx, en, fields, args)
			if err != nil {
				return err
			}
			en.keepOwn(filled, fields)
		}
	}
	out := m.Call(in)
	if len(out) == 1 && !out[0].IsNil() {
		err, _ := out[0].Interface().(error)
		if answerOf(mt) {
			err = s.answer(ctx, out[0].Interface())
		}
		if err != nil {
			return returnedBy(err, reflect.ValueOf(target), name)
		}
	}
	return nil
}

// SetEvent is the event an island sends to write a bound prop's field:
// args "field" and "value".
const SetEvent = "$set"

// isHandler reports whether a method type is an event handler: a
// context.Context or a *web.Request, any arguments, and nothing, an error
// or a *web.Response back. The first argument is what opens a method to the browser.
func isHandler(mt reflect.Type) bool { return handlerAt(mt, 0) }

// handlerAt is isHandler for a type whose arguments start at first (1 to
// skip a receiver).
func handlerAt(mt reflect.Type, first int) bool {
	return lead(mt, first) > 0 && eventShape(mt)
}

var reservedMethods = map[string]bool{"Mount": true, "Update": true, "Init": true, "Template": true, "Title": true, "Connected": true, "HandleParams": true, "Recover": true}

// NoHandlerError is an event naming no handler of the page.
type NoHandlerError struct{ Name, Page string }

func (e *NoHandlerError) Error() string {
	return fmt.Sprintf("live: %s has no event handler %q (an exported method its template names, or one taking a context.Context or a *web.Request)", e.Page, e.Name)
}

func bindArg(t reflect.Type, args map[string]any) (reflect.Value, error) {
	base := t
	if base.Kind() == reflect.Pointer {
		base = base.Elem()
	}
	if base.Kind() == reflect.Struct {
		v, bad := bindStruct(t, args, false)
		for key, msgs := range bad {
			return reflect.Value{}, fmt.Errorf("field %s: %s", key, msgs[0])
		}
		return v, nil
	}
	if len(args) > 1 {
		return reflect.Value{}, errors.New("several values for one argument")
	}
	for _, raw := range args {
		return convert(t, raw)
	}
	return reflect.Zero(t), nil
}

// bindStruct binds args into a new struct of type t (or a pointer to
// one) by field name, `live` tag or `json` name; the fields whose value
// doesn't convert come back by key. A form (lenient) takes "" as no
// value, for its rules to judge.
func bindStruct(t reflect.Type, args map[string]any, lenient bool) (reflect.Value, map[string][]string) {
	base := t
	if base.Kind() == reflect.Pointer {
		base = base.Elem()
	}
	v := reflect.New(base).Elem()
	var bad map[string][]string
	args = expandKeys(args)
	for i := 0; i < base.NumField(); i++ {
		f := base.Field(i)
		if !f.IsExported() || keptFromBrowser(f.Tag) {
			continue // the browser never sets it
		}
		key := f.Tag.Get("live")
		raw, ok := lookup(args, key)
		if key == "" {
			if j, _, _ := strings.Cut(f.Tag.Get("json"), ","); j != "" && j != "-" {
				key = j
				raw, ok = lookup(args, j)
			}
		}
		if !ok {
			key = cmpStr(key, f.Name)
			raw, ok = lookup(args, f.Name)
		}
		if !ok {
			continue
		}
		if str, isStr := raw.(string); lenient && isStr && strings.TrimSpace(str) == "" && f.Type.Kind() != reflect.String {
			continue
		}
		if nestable(f.Type) {
			if fv, ok := bindNested(f.Type, raw, key, lenient, &bad); ok {
				v.Field(i).Set(fv)
				continue
			}
		}
		fv, err := convert(f.Type, raw)
		if err != nil {
			if bad == nil {
				bad = map[string][]string{}
			}
			bad[key] = []string{err.Error()}
			continue
		}
		v.Field(i).Set(fv)
	}
	if t.Kind() == reflect.Pointer {
		return v.Addr(), bad
	}
	return v, bad
}

func cmpStr(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

func lookup(args map[string]any, key string) (any, bool) {
	if key == "" {
		return nil, false
	}
	if v, ok := args[key]; ok {
		return v, true
	}
	for k, v := range args {
		if strings.EqualFold(strings.ReplaceAll(k, "-", ""), key) {
			return v, true
		}
	}
	return nil, false
}

// convert turns a JSON value (attributes and form fields arrive as
// strings) into a value of type t. A type that lists its values (see
// optionsOf) takes only those.
func convert(t reflect.Type, raw any) (reflect.Value, error) {
	v, err := convertValue(t, raw)
	if err != nil {
		return v, err
	}
	if err := checkOption(v); err != nil {
		return reflect.Value{}, err
	}
	return v, nil
}

func convertValue(t reflect.Type, raw any) (reflect.Value, error) {
	if str, ok := raw.(string); ok && t.Kind() == reflect.Pointer && !reflect.PointerTo(t.Elem()).Implements(reflect.TypeFor[json.Unmarshaler]()) {
		switch t.Elem().Kind() {
		case reflect.String, reflect.Bool, reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
			reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Float32, reflect.Float64:
			// A pointer to one: what the text says, nil for none.
			if strings.TrimSpace(str) == "" {
				return reflect.Zero(t), nil
			}
			v, err := convertValue(t.Elem(), str)
			if err != nil {
				return v, err
			}
			p := reflect.New(t.Elem())
			p.Elem().Set(v)
			return p, nil
		}
	}
	if str, ok := raw.(string); ok {
		switch t.Kind() {
		case reflect.String:
			return reflect.ValueOf(str).Convert(t), nil
		case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
			n, err := strconv.ParseInt(strings.TrimSpace(str), 10, t.Bits())
			if err != nil {
				return reflect.Value{}, fmt.Errorf("%q is not a whole number", str)
			}
			return reflect.ValueOf(n).Convert(t), nil
		case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
			n, err := strconv.ParseUint(strings.TrimSpace(str), 10, t.Bits())
			if err != nil {
				return reflect.Value{}, fmt.Errorf("%q is not a positive whole number", str)
			}
			return reflect.ValueOf(n).Convert(t), nil
		case reflect.Float32, reflect.Float64:
			n, err := strconv.ParseFloat(strings.TrimSpace(str), t.Bits())
			if err != nil {
				return reflect.Value{}, fmt.Errorf("%q is not a number", str)
			}
			return reflect.ValueOf(n).Convert(t), nil
		case reflect.Bool:
			switch strings.ToLower(str) {
			case "", "false", "off", "0":
				return reflect.ValueOf(false).Convert(t), nil
			}
			return reflect.ValueOf(true).Convert(t), nil
		}
	}
	if t.Kind() == reflect.String && raw != nil {
		// A number or a bool is its text, as {{ }} writes it.
		switch reflect.TypeOf(raw).Kind() {
		case reflect.Bool, reflect.Float32, reflect.Float64,
			reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
			reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
			return reflect.ValueOf(fmt.Sprint(raw)).Convert(t), nil
		}
	}
	b, err := json.Marshal(raw)
	if err != nil {
		return reflect.Value{}, &convertError{err: err}
	}
	v := reflect.New(t)
	if err := json.Unmarshal(b, v.Interface()); err != nil {
		return reflect.Value{}, &convertError{err: err}
	}
	return v.Elem(), nil
}

// convertError is a value the JSON decoder refused. Its text is plain,
// for a visitor ("must be a number"); the decoder's, which names Go
// types, shows only in Config.Dev (see publicErr).
type convertError struct{ err error }

func (e *convertError) Error() string {
	var te *json.UnmarshalTypeError
	if !errors.As(e.err, &te) || te.Type == nil {
		return "is not a valid value"
	}
	t := te.Type
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	switch t.Kind() {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64,
		reflect.Float32, reflect.Float64:
		return "must be a number"
	case reflect.Bool:
		return "must be true or false"
	case reflect.String:
		return "must be text"
	case reflect.Slice, reflect.Array:
		return "must be a list"
	}
	return "is not a valid value"
}

func (e *convertError) Unwrap() error { return e.err }
