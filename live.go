// Package live serves LiveView-style pages from any Go web program.
//
// A page is a Go struct rendered by an html/template: its exported
// fields are state and its exported methods are events. The first
// request renders plain HTML; the browser then joins over a websocket,
// and every event re-renders the page on the server and sends the
// browser only what changed.
//
//	type Counter struct{ Count int }
//
//	func (c *Counter) Add(ctx context.Context, n int) error { c.Count += n; return nil }
//
//	lv, _ := live.New(live.Config{Templates: os.DirFS("views")})
//	mux.Handle("/counter", lv.Page(func() any { return &Counter{} }))
//	mux.Handle("/_live/", lv.Runtime())
package live

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"hash/fnv"
	"html/template"
	"io/fs"
	"log"
	"log/slog"
	"net/http"
	"net/url"
	"reflect"
	"runtime"
	"runtime/debug"
	"slices"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/liveforge/laravel-go-liveview/internal/testhook"
)

// Mounter is implemented by a page that loads its state from the
// request before the first render. Mount may leave out the context, the
// request or the error: see hooks.
type Mounter interface {
	Mount(ctx context.Context, r *http.Request) error
}

// Templater names the template a page renders. Without it, a page of
// type *Counter renders the template named "counter".
type Templater interface {
	Template() string
}

// Config configures an Engine.
type Config struct {
	// Templates holds the pages' templates; every *.html file is parsed.
	Templates fs.FS

	// Funcs are added to the templates' function map. A part of a page
	// that calls one runs on every render (see PureFuncs).
	Funcs template.FuncMap

	// PureFuncs are added like Funcs, for functions whose result depends
	// on their arguments only, such as formatting: a part that calls
	// them is still skipped while its values don't change.
	PureFuncs template.FuncMap

	// ContextFuncs makes functions that need the render's context, such
	// as a CSRF token or the signed-in user: a render calls them as
	// ContextFuncs(ctx) returns them, with the page request's context on
	// the first render and the socket's on events. Where a template
	// can't tell its render (a {{template}} called with another dot than
	// the page's or component's), they get context.Background(). Funcs
	// win over PureFuncs and ContextFuncs of the same name.
	ContextFuncs func(ctx context.Context) template.FuncMap

	// Choices are the strings a template function's argument takes, for
	// the editor: "icon" names its first argument's, "badge:2" its
	// second's. With Dev the engine writes them to .live/choices.json at
	// the module's root, where live lsp completes them inside the
	// string: {{ icon("del…") }}.
	Choices map[string]func() []string

	// Layout names the component that wraps a page on its first render,
	// like "AppLayout": one embedding live.Layout. Empty uses the one
	// component that does, else a minimal built-in document. The page is
	// its Children, the page's Title() its Title (if it has one), and the
	// page's scripts go in its <head>, before its own (after an import
	// map). Its own scripts stay where they are. Empty uses the component Layout if there
	// is one, else a minimal built-in document.
	Layout string

	// Prefix is where Runtime is mounted; "/_live" when empty.
	Prefix string

	// SessionTTL is how long a rendered page waits for its browser to
	// join before its state is dropped; 1 minute when zero.
	SessionTTL time.Duration

	// MaxSessions caps the sessions a process holds, rendered pages
	// waiting for their browser and joined ones alike; 10000 when zero,
	// no cap when negative. When full, the oldest pages no browser has
	// reached yet go first; when none can, a new page answers 503.
	MaxSessions int

	// DrawingMemory is how many bytes of markup the server keeps to use
	// again: a table's rows drawn for one visitor are there for the next,
	// when everything they were drawn from is the same. 32 MiB when zero;
	// nothing is kept when negative.
	DrawingMemory int

	// EventRate is how many messages a second a session's browser may
	// send (events, patches), with bursts of EventBurst; 20 and 60 when
	// zero, no limit when EventRate is negative. A message over it fails
	// with "Too many events." instead of running; a browser that keeps
	// on is disconnected (HTTP: 429).
	EventRate  float64
	EventBurst int

	// MaxMessage is the largest message, in bytes, the browser may send
	// over the websocket or an HTTP POST; 1 MiB when zero. Uploads have
	// their own limit (the field's max).
	MaxMessage int64

	// MaxUpload is the browser's per-file limit in bytes for multipart
	// route forms and the server limit for component POST uploads. The
	// latter defaults to 10 MiB. Zero leaves route limits to the route. Enforce
	// upload limits on the server too.
	MaxUpload int64

	// ErrorText decides the text a visitor sees for a failed event.
	// Nil shows PublicError messages and a generic text for the rest.
	ErrorText func(error) string

	// Failure decides how a failed callback (an event, a patch,
	// Connected, a push) shows in the browser, and reports the error:
	// see Failure. ctx is the callback's. Nil logs the error, shows
	// ErrorText's text, and in development the error's page.
	Failure func(ctx context.Context, err error) Failure

	// Answer reads the framework response a handler returned (a
	// redirect, a failure). livelaravel sets it.
	Answer func(ctx context.Context, res any) (Answer, error)

	// PageError answers a page whose first render failed (Mount,
	// HandleParams, the render) instead of the error's text: livelaravel
	// renders the framework's error page. It may write nothing when the
	// host answers the request itself.
	PageError func(w http.ResponseWriter, r *http.Request, err error)

	// Dev re-parses templates on every render.
	Dev bool

	// StrictHandlers lets the browser call only the handlers a template,
	// a page script or a component's script names (@click="Save",
	// await Save(), push("Save")), plus Handlers. Any other exported
	// handler method, one only Go calls, can't be reached by a crafted
	// message. Off, such a call still runs, and in Dev it is logged.
	StrictHandlers bool

	// Handlers are handler names the browser may call that no template
	// names: ones called from hand-written JS, or named by data
	// (@click="{{.Action}}"). Read with StrictHandlers.
	Handlers []string

	// FormKey signs the receipts of live forms' background posts (see
	// Engine.Forms). Nil: a key made when the process starts, which
	// serves while one process answers both the post and the page; set
	// it when several do. livelaravel derives it from the app's key.
	FormKey []byte

	// NoTracking renders every part of a page on each event. By default
	// a part whose values haven't changed since the browser got it is
	// skipped (see docs/reference.md).
	NoTracking bool

	// ReportUntracked logs Untracked() at load and whenever it changes,
	// to find the parts change tracking can't skip. Off by default.
	ReportUntracked bool

	// Vite says the app's Vite build includes the laravel-go-liveview
	// plugin, which builds component scripts: they may then use
	// TypeScript, npm packages and imported islands, and the engine
	// doesn't serve them itself.
	Vite bool

	// IslandAssets are the files an island loads, for the
	// <link rel="modulepreload"> written before it: the browser then
	// fetches its code with the page, not once the app's script runs.
	// livelaravel reads them from the Vite manifest.
	IslandAssets func(name string) []string

	// Validate checks a form, the argument of a handler that has a Rules
	// or Authorize method, before the handler runs: it returns the
	// failing fields' messages by name. data is what the browser sent.
	// livelaravel validates with the framework's rules. Nil: forms aren't
	// validated.
	Validate func(ctx context.Context, form any, data map[string]any) (map[string][]string, error)

	// FieldErrors finds a form's failing fields in an error a handler
	// returns (livelaravel: a validation error of the framework's).
	FieldErrors func(err error) map[string][]string

	// Public is the app's public directory, embedded (//go:embed all:*
	// in public/), for a binary deployed without it: livelaravel reads
	// the Vite manifest from it when public/ has no build or dev server.
	// Nil uses the one registered with Public, which live:dev and
	// live:build do for an embed.FS variable in public/.
	Public fs.FS

	// Owner names who a request comes from, such as a session id plus a
	// user id. A page's session takes a websocket, an event or an upload
	// only from a request with the same owner as the request that
	// rendered it. Nil ties each browser to a random cookie the engine
	// sets on its first page (Prefix's path plus "_owner": _live_owner),
	// HttpOnly and SameSite=Lax, Secure over TLS. livelaravel names the
	// framework's session and its user.
	Owner func(r *http.Request) string

	// NoOwnerCookie lets a session take requests from anyone who knows
	// its id, as before the owner cookie, when Owner is nil: for a client
	// that keeps no cookies. Leave it off otherwise.
	NoOwnerCookie bool

	// OwnerValid reports whether owner, who opened r, a websocket or an
	// event stream that stays open, still is who r comes from: the
	// request is fixed, so Owner can't tell. It runs before each
	// websocket message and every minute; on false the browser is told
	// to reload and the session ends. r's context lasts while the stream
	// does. Nil: an open stream keeps the owner it opened with.
	// livelaravel checks the session is still in its store, with the same
	// user.
	OwnerValid func(r *http.Request, owner string) bool

	// NoCompression sends pages and replies as they are. Otherwise they go
	// out gzipped to a browser that takes it, unless the host encodes the
	// response itself.
	NoCompression bool

	// NoSecurityHeaders leaves out the headers a page's response gets
	// when neither its handler nor the host set them:
	// X-Frame-Options: SAMEORIGIN, X-Content-Type-Options: nosniff and
	// Referrer-Policy: strict-origin-when-cross-origin. Set it for pages
	// another site frames, or when the host's middleware sets its own
	// after the page answers (livelaravel's does). Scripts, stylesheets
	// and JSON replies keep nosniff.
	NoSecurityHeaders bool

	// Nonce is the Content-Security-Policy nonce of r's response, which
	// the host makes per request and names in its policy's script-src
	// and style-src. The engine adds nonce="…" to each <script>,
	// <style> and stylesheet <link> it writes, and live.js to the
	// <style> elements it adds and the scripts a navigate brings. Nil
	// writes none. The engine sets no policy itself.
	Nonce func(r *http.Request) string

	// Transport pins how browsers reach their sessions: "websocket",
	// "sse" (server-sent events plus HTTP POST) or "http" (POST only).
	// Empty picks by use: a page with live components uses the
	// websocket, one with a Connected hook SSE, any other HTTP; a
	// websocket that can't open falls back to SSE. Diffs are the same on
	// every transport.
	Transport string

	// SameRoute reports whether two URLs are the same route, so going
	// from one to the other keeps the page (a patch, see HandleParams).
	// Nil compares paths only: /users?page=2 patches /users, /users/8
	// is a navigate from /users/7.
	SameRoute func(a, b *url.URL) bool

	// Within runs each callback after the first render (an event, a
	// patch, Connected) inside a request to the page's address, as the
	// host builds one: its middleware, its services, its signed-in user.
	// base is the transport's request (the POST, or the websocket's
	// upgrade), w its response (nil on a websocket), u the page's
	// address. Within calls run with that request's context; when the
	// request answers before reaching the page (a redirect to sign in, a
	// 403), it doesn't, and returns where the browser goes instead. Nil
	// runs callbacks on the transport's own context.
	Within func(w http.ResponseWriter, base *http.Request, u string, run func(ctx context.Context)) (visit string)

	// LoadingDelay is how long the browser waits before it shows what a
	// component on an async tag has under :if="Loading", such as a
	// skeleton: a load that ends sooner shows none. Zero is 200ms, and
	// less than zero no wait. A tag's own is delay="500", in milliseconds.
	LoadingDelay time.Duration

	// WatchReads is given the context of a load that a Watch asked for,
	// not a visitor's event, and returns the one it runs with. since is
	// the change the load must have seen. livelaravel has pages that ask
	// the database the same thing for the same change share one answer;
	// return ctx as it is to turn that off.
	WatchReads func(ctx context.Context, since uint64) context.Context

	// Go runs work the engine starts in the background, such as
	// Connected after a page shows; nil starts a goroutine.
	Go func(ctx context.Context, work func(ctx context.Context))

	// Inject fills a page's or component's dependencies from ctx: before
	// Mount and Init, and again at the start of every callback.
	Inject func(ctx context.Context, v any)

	// Guard decides whether a page or component may load: it runs before
	// its Mount, Update and HandleParams, when it has them, and an error
	// is as theirs. livelaravel asks for its Permission.
	Guard func(ctx context.Context, target any) error

	// Bus carries Publish between the app's processes, so a page on one
	// server hears what another publishes. Nil: this process only.
	Bus Bus

	// Middleware wraps every event's handler, the first outermost, as
	// net/http middleware does: audit, time, authorize. Returning an
	// error fails the event as the handler's would.
	//
	//	func audit(next live.HandlerFunc) live.HandlerFunc {
	//		return func(ctx context.Context, e live.Event) error {
	//			slog.Info("event", "name", e.Name)
	//			return next(ctx, e)
	//		}
	//	}
	Middleware []func(HandlerFunc) HandlerFunc

	// Presign signs a URL the browser uploads a file to, straight to
	// storage such as S3, for a live.Upload field tagged
	// upload:"direct". The field's accept and max rules are checked
	// first, against what the browser says of the file; sign f.Type
	// and f.Size (or a size range up to f.Max) into the URL so storage
	// takes no other file, and build the key from f.ID, not f.Name.
	Presign func(ctx context.Context, f FileInfo) (Presigned, error)

	// StatUpload reports what storage holds at a direct upload's key
	// once the browser says it's there. A file whose size or type isn't
	// what Presign signed, or that breaks the field's rules, is refused
	// and handed to DeleteUpload. Nil: the field trusts what the browser
	// said of the file.
	StatUpload func(ctx context.Context, key string) (Stored, error)

	// DeleteUpload removes a direct upload StatUpload refused.
	DeleteUpload func(ctx context.Context, key string) error

	// Observer hears every event (handler, time, bytes), for metrics.
	// Each event also logs through slog at Debug.
	Observer Observer
}

// LayoutData is what the layout template receives.
type LayoutData struct {
	Title   string
	Content template.HTML
	Script  template.HTML
}

// Failure is how a failed callback shows in the browser.
type Failure struct {
	// Message is the text the visitor sees, in a toast.
	Message string
	// Status is the HTTP status the error stands for: 4xx the visitor's
	// doing, 5xx the server's.
	Status int
	// Page shows the error's own page over the live page instead of a
	// toast, loaded from Prefix/s/{id}/error/{n}; the host serves that
	// address from Engine.Failed (livelaravel: the framework's error
	// page, its debug page in debug mode).
	Page bool
	// Visit sends the browser there instead, as a redirect does.
	Visit string
}

// PublicError is an error whose message is safe to show a visitor.
type PublicError struct {
	Msg    string
	detail string // Msg with the cause's own text, shown in Config.Dev
}

// publicErr is a PublicError of prefix and err: a value that didn't
// convert shows plainly, its decoder's text only in Config.Dev.
func publicErr(prefix string, err error) *PublicError {
	pe := &PublicError{Msg: prefix + ": " + err.Error()}
	var ce *convertError
	if errors.As(err, &ce) {
		pe.detail = prefix + ": " + ce.err.Error()
	}
	return pe
}

func (e *PublicError) Error() string { return e.Msg }

// Errorf returns a PublicError.
func Errorf(format string, a ...any) error { return &PublicError{Msg: fmt.Sprintf(format, a...)} }

// Engine renders live pages and runs their sessions.
type Engine struct {
	cfg   Config
	reuse *reuse // drawings used again; nil when off

	mu         sync.RWMutex
	tmpl       *template.Template
	clientOnce sync.Once
	clientJS   *clientScript
	// untracked are the parts change tracking can't skip (Untracked).
	untrackedMu sync.Mutex
	untracked   []string
	// deferNames are the pages' deferred methods (defer.go), which
	// the templates read with the context.
	deferMu    sync.Mutex
	deferNames map[string]bool
	// stateNames are the pages' State fields (state.go), which the
	// templates read as their values; under deferMu.
	stateNames map[string]bool

	handoff sync.RWMutex // holds pending/socket transfers together for form requests
	pending sync.Map     // session id -> *pendingSession

	// live counts the sessions held, pending or on a websocket
	// (MaxSessions); evictMu runs one eviction at a time, full says the
	// cap refused a page since it last admitted one.
	live    atomic.Int64
	evictMu sync.Mutex
	full    atomic.Bool

	layouts layoutCache // recent layouts, for navigates (navigate.go)
	sockets sync.Map    // session id -> *pendingSession, while a websocket holds it

	handlers map[string][]handlerUse // file -> the @event handlers it names

	// named are the handlers any template or script names, as the
	// templates parsed last have them: what the browser may call under
	// StrictHandlers.
	opened     atomic.Pointer[opened]
	compiled   atomic.Pointer[map[string]string] // in Dev: see placed
	named      atomic.Pointer[map[string]bool]
	unnamedLog sync.Map // handler name -> logged, in Dev

	statics staticTable // every frame's statics, once per process

	scriptsMu sync.Mutex
	// In development the templates parsed last, kept until a template
	// file changes (devSum) or a page adds names they read (devStale).
	devMu     sync.Mutex
	devTmpl   *template.Template
	devSum    uint64
	devStale  bool
	layout    *componentType // nil: the built-in document
	layoutErr error          // several layouts, none named: each page names its own
	brokenMu  sync.Mutex
	documents map[string]documentSelection
	broken    map[string]error // pages that did not load, by name
	scripts   *scriptBundle    // the component scripts, served under Prefix
	colocated bool             // templates sit beside their structs (live.Files)
	recent    recentEvents     // the last events, for Debug

	formKey []byte   // signs form receipts (receipt.go)
	nonces  nonceSet // receipts used
	// forms are the live forms the templates hold, by key: their
	// lv-success and lv-error handlers and the route they name.
	forms      atomic.Pointer[map[string]formInfo]
	formRoutes atomic.Pointer[formRouteTable]
}

type pendingSession struct {
	s       *Session
	owner   string
	expires time.Time
	// The socket that holds the session: drop closes it, and gone is
	// closed once it gave the session back.
	drop func()
	gone chan struct{}
}

// New parses the templates and returns an Engine.
func New(cfg Config) (*Engine, error) {
	if cfg.Templates == nil && !appColocated(colocatedPackages()) {
		return nil, errors.New("live: Config.Templates is nil, and no package has co-located templates (live.Files)")
	}
	if cfg.Prefix == "" {
		cfg.Prefix = "/_live"
	}
	cfg.Prefix = strings.TrimSuffix(cfg.Prefix, "/")
	if cfg.SessionTTL == 0 {
		cfg.SessionTTL = time.Minute
	}
	if cfg.Bus != nil {
		setBus(cfg.Bus)
	}
	e := &Engine{cfg: cfg, reuse: newReuse(cfg.DrawingMemory), colocated: appColocated(colocatedPackages()), formKey: formKeyOf(cfg)}
	// The registered types' names, which the first parse takes in: a page
	// among them doesn't make it parse again (addDeferred, addStates).
	comps := registered()
	e.deferNames, e.stateNames = deferredNames(comps), stateNamesOf(comps)
	t, err := e.parse()
	if err != nil {
		if !cfg.Dev {
			return nil, err
		}
		// In development a broken template doesn't stop the app: each
		// render parses again and fails with it (the host's error page
		// shows it) until the file is fixed.
		slog.Error(err.Error())
		err = nil
	}
	e.layout, e.layoutErr = layoutOf("Config.Layout", cfg.Layout, func(tag string) bool {
		if t == nil {
			return registered()[tag] != nil // the templates failed: go by the registered components
		}
		return t.Lookup("x-"+tag) != nil
	})
	if e.layoutErr != nil && (cfg.Layout != "" || !errors.Is(e.layoutErr, errLayouts)) {
		return nil, e.layoutErr
	}
	registry.Lock()
	for _, ct := range registry.byTag {
		if err == nil {
			err = e.checkDirect(ct.typ)
		}
	}
	registry.Unlock()
	if err != nil {
		return nil, err
	}
	e.tmpl = t
	if cfg.Dev && len(cfg.Choices) > 0 {
		writeChoices(cfg.Choices)
	}
	if cfg.Dev && cfg.Presign != nil && cfg.StatUpload == nil {
		slog.Warn("live: Config.Presign is set without Config.StatUpload, so a direct upload's size and type are only what the browser says; set StatUpload to check the stored file")
	}
	go e.sweep()
	return e, nil
}

// Untracked lists the template parts that change tracking can't skip,
// so they draw again on every render, each as "file:line:col: why", such
// as "calls icon, which isn't pure (Config.PureFuncs)" or "draws
// <RowMenu>, which has an Init hook". With Config.ReportUntracked the
// engine logs the list whenever it changes.
func (e *Engine) Untracked() []string {
	e.untrackedMu.Lock()
	defer e.untrackedMu.Unlock()
	return append([]string(nil), e.untracked...)
}

func (e *Engine) reportUntracked(list []string) {
	// Sorted, as the parse finds them in no set order (and once each): Dev
	// parses on every render, and an unsorted list would look new each time.
	slices.Sort(list)
	list = slices.Compact(list)
	e.untrackedMu.Lock()
	defer e.untrackedMu.Unlock()
	if slices.Equal(list, e.untracked) {
		return
	}
	e.untracked = list
	if e.cfg.ReportUntracked && len(list) > 0 {
		log.Printf("live: %d template parts draw again on every render (change tracking can't skip them):\n  %s", len(list), strings.Join(list, "\n  "))
	}
}

func (e *Engine) parse() (*template.Template, error) {
	fsys, pkgs := templateFS(e.cfg.Templates, e.cfg.Dev)
	styles := map[string]string{}
	var untracked []string
	documents := map[string]documentSelection{}
	open := opened{}
	var compiled map[string]string
	if e.cfg.Dev {
		compiled = map[string]string{}
	}
	t, handlers, scripts, broken, err := loadTemplates(fsys, !e.cfg.NoTracking, e.cfg.Vite, funcOptions{documents: documents, funcs: e.cfg.Funcs, pure: e.cfg.PureFuncs, context: withFormFuncs(e.cfg.ContextFuncs), dev: e.cfg.Dev, pkgs: pkgs, deferNames: e.pageDeferNames(), stateNames: e.pageStateNames(), islandAssets: e.cfg.IslandAssets, styles: styles, untracked: &untracked, opened: open, compiled: compiled})
	if err != nil {
		return nil, err
	}
	if routes := e.formRoutes.Load(); routes != nil {
		if err := e.indexFormRoutes(handlers, routes.paths); err != nil {
			return nil, err
		}
	}
	e.reportUntracked(untracked)
	e.brokenMu.Lock()
	e.broken = broken
	e.documents = documents
	e.brokenMu.Unlock()
	if e.handlers == nil {
		e.handlers = handlers
	}
	e.named.Store(namedHandlers(handlers))
	e.opened.Store(&open)
	if compiled != nil {
		e.compiled.Store(&compiled)
	}
	e.forms.Store(formsOf(handlers))
	if e.cfg.Vite {
		// The Vite plugin builds the components'; the pages' are served
		// here.
		var pages []*componentScript
		for _, cs := range scripts {
			if cs.pageModule != "" {
				pages = append(pages, cs)
			}
		}
		scripts = pages
	}
	b, err := bundleScripts(e.cfg.Prefix, fsys, scripts)
	if err != nil {
		return nil, fmt.Errorf("live: %w", err)
	}
	if len(styles) > 0 {
		b.css = joinStyles(styles)
		sum := sha256.Sum256([]byte(b.css))
		b.cssHash = hex.EncodeToString(sum[:6])
	}
	e.scriptsMu.Lock()
	e.scripts = b
	e.scriptsMu.Unlock()
	return t, nil
}

// bundle is the component scripts as the templates last loaded them.
func (e *Engine) bundle() *scriptBundle {
	e.scriptsMu.Lock()
	defer e.scriptsMu.Unlock()
	return e.scripts
}

var builtinFuncs = template.FuncMap{
	"json":     func(v any) (template.JS, error) { return jsonJS(v) },
	"island":   island,
	"lvIsland": islandOpen,
	"lvProps":  setupProps,
	"bind":     func(field string, v any) Bound { return Bound{Field: field, Value: v} },
	"list":     func(v ...any) []any { return v },
	"dict":     dict,
	"event":    func(name string) Handler { return Handler{Name: name} },
	"stream":   streamItems,
	"lvStream": lvStream,
	"lvBroken": func(msg string) (string, error) { return "", errors.New(msg) },
	"lvBind":   lvBind,
	"lvClass":  lvClass,
	"lvSpread": lvSpread,

	"lvFormMethod":  lvFormMethod,
	"lvMethodField": lvMethodField,
}

// dict makes a map of names and values, to pass several to a
// {{template}}: (dict "Post" . "Compact" true).
func dict(pairs ...any) (map[string]any, error) {
	if len(pairs)%2 != 0 {
		return nil, fmt.Errorf("dict takes names and values in pairs, but has %d arguments", len(pairs))
	}
	m := make(map[string]any, len(pairs)/2)
	for i := 0; i < len(pairs); i += 2 {
		name, ok := pairs[i].(string)
		if !ok {
			return nil, fmt.Errorf("dict's argument %d is a name, so it must be a string, not %T", i+1, pairs[i])
		}
		m[name] = pairs[i+1]
	}
	return m, nil
}

func (e *Engine) templates() (*template.Template, error) {
	if e.cfg.Dev {
		return e.devTemplates()
	}
	e.mu.RLock()
	defer e.mu.RUnlock()
	return e.tmpl, nil
}

// devTemplates are the templates as their files are now: parsed again
// only when a file changed since the last parse, so a page view in
// development doesn't pay for compiling every template.
func (e *Engine) devTemplates() (*template.Template, error) {
	fsys, _ := templateFS(e.cfg.Templates, true)
	sum := filesSum(fsys)
	e.devMu.Lock()
	defer e.devMu.Unlock()
	if e.devTmpl != nil && !e.devStale && sum == e.devSum {
		return e.devTmpl, nil
	}
	t, err := e.parse()
	if err != nil {
		e.devTmpl = nil // a broken template fails each render until it is fixed
		return nil, err
	}
	e.devTmpl, e.devSum, e.devStale = t, sum, false
	return t, nil
}

// devChanged makes the next render in development parse again.
func (e *Engine) devChanged() {
	e.devMu.Lock()
	e.devStale = true
	e.devMu.Unlock()
}

// filesSum is a fingerprint of fsys's files: each one's name, size and
// modification time.
func filesSum(fsys fs.FS) uint64 {
	h := fnv.New64a()
	fs.WalkDir(fsys, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return nil
		}
		fmt.Fprintf(h, "%s\x00%d\x00%d\n", p, info.Size(), info.ModTime().UnixNano())
		return nil
	})
	return h.Sum64()
}

// templateOf is the template a page renders: templateName, or for a
// struct like OrderShow without an ordershow.html, order_show.html.
func (e *Engine) templateOf(t *template.Template, page any) string {
	n := templateName(page)
	if _, ok := page.(Templater); ok || t == nil {
		return n
	}
	e.brokenMu.Lock()
	_, broken := e.broken[n]
	e.brokenMu.Unlock()
	if broken || t.Lookup(n) != nil {
		return n
	}
	rt := reflect.TypeOf(page)
	for rt.Kind() == reflect.Pointer {
		rt = rt.Elem()
	}
	snake := strings.ReplaceAll(kebab(rt.Name()), "-", "_")
	e.brokenMu.Lock()
	_, broken = e.broken[snake]
	e.brokenMu.Unlock()
	if broken || t.Lookup(snake) != nil {
		return snake
	}
	return n
}

// templateName is the template a page renders.
func templateName(page any) string {
	if t, ok := page.(Templater); ok {
		return t.Template()
	}
	rt := reflect.TypeOf(page)
	for rt.Kind() == reflect.Pointer {
		rt = rt.Elem()
	}
	return strings.ToLower(rt.Name())
}

// render renders a page outside any session, as plain HTML.
func (e *Engine) render(page any) (string, error) {
	out, err := e.renderPage(context.Background(), nil, page)
	return stripMarkers(out), err
}

// renderPage renders page; with a session, its live components keep
// their instances, and the ones not rendered any more are dropped.
func (e *Engine) renderPage(ctx context.Context, s *Session, page any) (string, error) {
	t, err := e.templates()
	if err != nil {
		return "", err
	}
	if name := e.templateOf(t, page); t.Lookup(name) == nil {
		return "", fmt.Errorf("live: %s: no template %s.html is registered. The live command registers the ones beside their Go files: run tests with live test ./..., and the app with live dev or laravel live:dev", typeLabel(reflect.TypeOf(page)), name)
	}
	r := &renderPass{ctx: ctx, s: s, seen: map[string]bool{}, count: map[string]int{}}
	html, err := e.execute(t, r, e.templateOf(t, page), page, "", "")
	if err != nil {
		return "", err
	}
	if s != nil {
		if s.req != nil {
			if err := e.checkRelativeForms(s.req.URL, html); err != nil {
				return "", err
			}
		}
		s.setPosts(r.posts, false)
		s.drop("", r.seen)
	}
	return html, nil
}

// Page returns the handler of a live page. newPage makes a fresh
// instance for each visitor.
//
// Page panics when the page's template names an @event handler the page
// doesn't have, or calls one with the wrong number of arguments.
func (e *Engine) Page(newPage func() any) http.Handler {
	pt := reflect.TypeOf(newPage())
	if err := checkHooks(pt, true); err != nil {
		panic(err)
	}
	prototype := newPage()
	if err := e.checkHandlers(prototype); err != nil {
		panic(err)
	}
	stateless := statelessPage(pt)
	if stateless {
		// Preserve existing event forms and page scripts that use the
		// connection, even on a page declared with Component.
		t, _ := e.templates()
		name := e.templateOf(t, prototype)
		for _, u := range e.handlers[name+".html"] {
			if u.nargs != formUse {
				stateless = false
				break
			}
		}
		if scripts, ok := pageScripts.Load(t); ok && scripts.(map[string]*pageScript)[name] != nil {
			stateless = false
		}
		if len(watchesOf(reflect.TypeOf(prototype))) > 0 {
			stateless = false
		}
	}
	initialLayout, err := e.layoutFor(prototype)
	if err != nil {
		panic(err)
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		loadedAt := history.now()
		page := ownAddress(newPage())
		e.securePage(w)
		layout := initialLayout
		if e.cfg.Dev {
			current, err := e.layoutFor(page)
			if err != nil {
				e.pageError(w, r, err)
				return
			}
			layout = current
		}
		r = e.withNonce(r)
		r = r.WithContext(context.WithValue(e.injecting(r.Context()), addressKey{}, r.URL))
		e.inject(r.Context(), page)
		injectFields(r.Context(), reflect.ValueOf(page), r.URL)
		fillURL(reflect.ValueOf(page), r.URL.Query())
		if err := callHook(reflect.ValueOf(page), "Mount", r.Context(), r); err != nil {
			e.pageError(w, r, err)
			return
		}
		injectFields(r.Context(), reflect.ValueOf(page), r.URL)
		if err := callHook(reflect.ValueOf(page), "HandleParams", r.Context(), r); err != nil {
			e.pageError(w, r, err)
			return
		}
		// A page in a live layout has a session, for the layout's events.
		stateless := stateless && !layout.live()
		flash := e.pageFlash(r) // what the form that came here flashed
		if !stateless && r.Header.Get("X-Live-Navigate") != "" {
			if held := e.heldSession(r.Header.Get("X-Live-Session"), r); held != nil {
				if p, title, moved, ok := held.navigate(r.Context(), page, r, layout, flash, loadedAt); ok {
					e.serveNavigate(w, r, layout, title, moved, held, p)
					return
				}
			}
		}
		if !stateless && !e.admit() {
			w.Header().Set("Retry-After", "5")
			http.Error(w, "live: too many sessions", http.StatusServiceUnavailable)
			return
		}
		admitted := !stateless
		defer func() {
			if admitted {
				e.live.Add(-1)
			}
		}()
		s, err := newSession(e, page)
		if err != nil {
			http.Error(w, "live: "+err.Error(), http.StatusInternalServerError)
			return
		}
		s.born, s.fieldsAt = time.Now(), loadedAt
		s.req = pageRequest(r)
		s.flash = flash
		if err := s.useLayout(r.Context(), layout); err != nil {
			e.pageError(w, r, err)
			return
		}
		html, title, err := s.renderInitial(r.Context())
		if err != nil {
			e.pageError(w, r, err)
			return
		}
		// A Component page has no connection of its own. Keep a session
		// only if the render brought live children or deferred work.
		if stateless {
			if len(s.comps) == 0 && !s.waits() {
				testhook.Drop(s.id)
				html = stripMarkers(s.first)
			} else {
				if !e.admit() {
					w.Header().Set("Retry-After", "5")
					http.Error(w, "live: too many sessions", http.StatusServiceUnavailable)
					return
				}
				admitted = true
			}
		}
		title = layout.pageTitle(title)
		var doc string
		if layout.live() {
			doc, err = s.firstLayout(r.Context(), title, html)
		} else {
			doc, err = e.document(r.Context(), nil, layout, title, html)
		}
		if err == nil && layout.layout != nil {
			err = e.checkRelativeForms(r.URL, doc)
		}
		if err != nil {
			e.pageError(w, r, err)
			return
		}
		if !admitted {
			e.serveDocument(w, r, title, doc, html)
			return
		}
		e.pending.Store(s.id, &pendingSession{s: s, owner: e.pageOwner(w, r), expires: time.Now().Add(e.cfg.SessionTTL)})
		admitted = false // the pending session now owns the slot
		if key := e.serveDocument(w, r, title, doc, html); layout.live() {
			s.holdsLayout(key, doc, html, nonceOf(r.Context()))
		}
		if s.eager.Load() {
			// <Suspense eager>: the deferred values load while the
			// browser loads the page.
			ctx := context.WithoutCancel(r.Context())
			e.background(ctx, func(ctx context.Context) { s.prefetch(withSession(ctx, s), page) })
		}
	})
}

// layoutFor resolves the page's document before falling back to the engine default.
func (e *Engine) layoutFor(page any) (documentSelection, error) {
	t, err := e.templates()
	if err != nil && !e.cfg.Dev {
		return documentSelection{}, err
	}
	name := e.templateOf(t, page)
	e.brokenMu.Lock()
	selected := e.documents[name]
	e.brokenMu.Unlock()
	l, ok := page.(interface{ Layout() string })
	if selected.layout != nil {
		if ok && l.Layout() != selected.layout.typ.Name() {
			return documentSelection{}, fmt.Errorf("live: %s: template layout %s conflicts with Layout() %q", name, selected.layout.typ.Name(), l.Layout())
		}
		return selected, nil
	}
	if !ok {
		if e.layoutErr != nil {
			return documentSelection{}, fmt.Errorf("live: page %s: %s, or give the page a Layout() string method", typeLabel(reflect.TypeOf(page)), strings.TrimPrefix(e.layoutErr.Error(), "live: "))
		}
		return documentSelection{layout: e.layout}, nil
	}
	ct, err := layoutOf(typeLabel(reflect.TypeOf(page))+".Layout()", l.Layout(), func(tag string) bool {
		if t == nil {
			return registered()[tag] != nil
		}
		return t.Lookup("x-"+tag) != nil
	})
	return documentSelection{layout: ct}, err
}

// document is the page's first render inside its layout; ctx is the
// request's, for the layout's Init and its components. In s, a live
// layout is s's instance, with s.mu held; s is nil for any other.
func (e *Engine) document(ctx context.Context, s *Session, selection documentSelection, title, content string) (string, error) {
	ct := selection.layout
	nonce := nonceAttr(nonceOf(ctx))
	data := LayoutData{
		Title:   title,
		Content: template.HTML(content),
		// live.js is asked for first: it is what the page waits for, and
		// the first request has the page's own connection.
		Script: template.HTML(`<script defer src="`+template.HTMLEscapeString(e.cfg.Prefix)+`/live.js?v=`+e.client().hash+`"`+nonce+`></script>`) +
			e.bundle().scriptTag(e.cfg.Prefix, nonce) + e.bundle().preloads(e.cfg.Prefix, nonce, content),
	}
	// A fallback or a wrapper in the first paint is styled before live.js
	// runs, which styles the later ones.
	style := func(html string) template.HTML {
		css := ""
		if strings.Contains(html, wrapperOpen) {
			css += wrapperStyle
		}
		if strings.Contains(html, fallbackOpen) {
			css += fallbackStyle
		}
		if css == "" {
			return ""
		}
		return template.HTML(`<style` + nonce + `>` + css + `</style>`)
	}
	if ct == nil {
		data.Script = style(content) + data.Script
		var b strings.Builder
		err := defaultLayout.Execute(&b, data)
		return b.String(), err
	}
	t, err := e.templates()
	if err != nil {
		return "", err
	}
	if !selection.live() {
		s = nil // drawn anew each time, outside the session
	}
	var v reflect.Value
	path, cid := "", ""
	if s != nil {
		en := s.comps[s.layout.path]
		if en == nil {
			return "", errNoLayout
		}
		v, path, cid = en.inst, s.layout.path, en.cid
	} else if v, err = ct.newInstance(ctx); err != nil {
		return "", err
	}
	sv := v.Elem()
	if i, ok := ct.slots[""]; ok {
		sv.Field(i).SetString(content)
	}
	if f := sv.FieldByName("Title"); f.IsValid() && f.Kind() == reflect.String && (data.Title != "" || selection.title != nil) {
		f.SetString(data.Title)
	}
	r := &renderPass{document: data, ctx: ctx, s: s, seen: map[string]bool{}, count: map[string]int{}}
	out, err := e.execute(t, r, "x-"+ct.tag, v.Interface(), path, cid)
	if err != nil {
		return "", err
	}
	out = stripMarkers(out)
	if s != nil {
		s.setPosts(r.posts, true)
		s.drop(path, r.seen)
		at := bodyTag.FindStringIndex(out)
		if at == nil {
			return "", errNoBody
		}
		// Events around the page go to the layout (client/live.js).
		out = out[:at[1]] + ` data-lv-layout="` + cid + `"` + out[at[1]:]
	}
	data.Script = style(out) + data.Script
	return withScripts(out, string(data.Script)), nil
}

// withScripts puts the page's scripts in a layout's <head>: before its
// first script that is no import map, so Live is there for it, else at
// the end.
func withScripts(doc, scripts string) string {
	lower := strings.ToLower(doc)
	end := strings.Index(lower, "</head>")
	if end < 0 {
		return scripts + doc
	}
	for i := strings.Index(lower, "<head"); i >= 0 && i < end; {
		k := strings.Index(lower[i+1:end], "<script")
		if k < 0 {
			break
		}
		i += 1 + k
		tagEnd := strings.IndexByte(lower[i:], '>')
		if tagEnd < 0 {
			break
		}
		if !strings.Contains(lower[i:i+tagEnd], "importmap") {
			return doc[:i] + scripts + doc[i:]
		}
	}
	return doc[:end] + scripts + doc[end:]
}

// errLayouts is several layouts and no name: pages name theirs.
// byName is the component named name, the app's own before a kit's.
func byName(comps map[string]*componentType, name string) *componentType {
	var kit *componentType
	for _, c := range comps {
		if c.typ.Name() != name {
			continue
		}
		if kitPrefix(c.typ.PkgPath()) == "" {
			return c
		}
		kit = c
	}
	return kit
}

var errLayouts = errors.New("name the one pages use in Config.Layout")

// layoutOf is the layout component name picks; "" is the one component
// embedding Layout whose template these templates have, if any, not
// counting a layout another one embeds.
func layoutOf(what, name string, has func(tag string) bool) (*componentType, error) {
	comps := registered()
	var layouts, names []string
	wrapped := map[string]bool{} // layouts another layout embeds
	for _, c := range comps {
		if c.base != nil {
			wrapped[c.base.tag] = true
		}
	}
	for _, c := range comps {
		names = append(names, c.typ.Name())
		if c.layout && has(c.tag) && !wrapped[c.tag] {
			layouts = append(layouts, c.typ.Name())
		}
	}
	sort.Strings(names)
	sort.Strings(layouts)
	if name == "" {
		switch len(layouts) {
		case 0:
			return nil, nil
		case 1:
			return byName(comps, layouts[0]), nil
		}
		return nil, fmt.Errorf("live: %s all embed live.Layout: %w", strings.Join(layouts, ", "), errLayouts)
	}
	ct := byName(comps, name)
	if ct == nil {
		return nil, fmt.Errorf("live: %s %q: no component %s%s; a layout embeds live.Layout: type %s struct { live.Layout; Title string; Children live.Node }",
			what, name, name, didYouMean(name, names), pascal(name))
	}
	if !ct.layout {
		return nil, fmt.Errorf("live: %s %q: %s is a component, not a layout; embed live.Layout instead", what, name, name)
	}
	if !has(ct.tag) {
		return nil, fmt.Errorf("live: the layout %s has no template: add %s.html", name, ct.fileName())
	}
	return ct, nil
}

var defaultLayout = template.Must(template.New("layout").Parse(`<!doctype html>
<html><head><meta charset="utf-8"><title>{{.Title}}</title>{{.Script}}</head>
<body>{{.Content}}</body></html>`))

func titleOf(page any) string {
	if t, ok := page.(interface{ Title() string }); ok {
		return t.Title()
	}
	return ""
}

// reclaimWait is how long a request waits for a socket to give its
// session back: for the handler it runs to end.
const reclaimWait = 10 * time.Second

// reclaim takes session id back from the socket that holds it, when r
// comes from its owner and key is that of the page the socket served,
// whose connection dropped without the server hearing of it. Another copy
// of the page (a tab shown from the browser's cache) has another key, and
// takes nothing. What the socket is running ends first.
func (e *Engine) reclaim(id, key string, r *http.Request) {
	v, ok := e.sockets.Load(id)
	if !ok {
		return
	}
	p := v.(*pendingSession)
	if k := p.s.key.Load(); p.drop == nil || p.owner != e.owner(r) || key == "" || k == nil || *k != key {
		return
	}
	p.drop()
	t := time.NewTimer(reclaimWait)
	defer t.Stop()
	select {
	case <-p.gone:
	case <-r.Context().Done():
	case <-t.C:
	}
}

// take hands a rendered page's session to the socket of r, when r comes
// from the page's owner; drop closes that socket, and gone is closed when
// it has given the session back.
func (e *Engine) take(id, key string, r *http.Request, drop func(), gone chan struct{}) *Session {
	e.reclaim(id, key, r)
	e.handoff.Lock()
	defer e.handoff.Unlock()
	v, ok := e.pending.Load(id)
	if !ok {
		return nil
	}
	p := v.(*pendingSession)
	if p.owner != e.owner(r) {
		return nil
	}
	if !e.pending.CompareAndDelete(id, v) {
		return nil
	}
	if time.Now().After(p.expires) {
		e.release(p.s)
		return nil
	}
	p.s.reached.Store(true)
	p.s.key.Store(&key)
	e.sockets.Store(id, &pendingSession{s: p.s, owner: p.owner, expires: p.expires, drop: drop, gone: gone})
	return p.s
}

// Proto returns a constructor that copies page, a pointer to a struct,
// for each visitor: Page(Proto(&Counter{Step: 1})).
func Proto(page any) func() any {
	v := reflect.ValueOf(page)
	if v.Kind() != reflect.Pointer || v.Elem().Kind() != reflect.Struct {
		panic(fmt.Sprintf("live: Proto(%T): want a pointer to a struct", page))
	}
	return func() any {
		c := reflect.New(v.Elem().Type())
		c.Elem().Set(v.Elem())
		return c.Interface()
	}
}

func (e *Engine) sweep() {
	for range time.Tick(e.cfg.SessionTTL) {
		now := time.Now()
		e.reuse.sweep(now.Add(-reuseIdle))
		e.pending.Range(func(k, v any) bool {
			if p := v.(*pendingSession); now.After(p.expires) && e.pending.CompareAndDelete(k, v) {
				e.release(p.s)
			}
			return true
		})
	}
}

// pageError answers a page whose first render failed.
func (e *Engine) pageError(w http.ResponseWriter, r *http.Request, err error) {
	err = e.placed(err)
	if e.cfg.PageError != nil {
		e.cfg.PageError(w, r, err)
		return
	}
	http.Error(w, e.errorText(err), statusOf(err))
}

func (e *Engine) errorText(err error) string {
	e.report(err)
	if e.cfg.ErrorText != nil {
		return e.cfg.ErrorText(err)
	}
	var pe *PublicError
	if errors.As(err, &pe) {
		if e.cfg.Dev && pe.detail != "" {
			return pe.detail
		}
		return pe.Msg
	}
	if e.cfg.Dev {
		return err.Error()
	}
	return "Something went wrong."
}

// report logs a failure the visitor can't fix, a PublicError aside, so
// it shows on the terminal or in the app's log; in development with the
// stack of a panic.
func (e *Engine) report(err error) {
	var pe *PublicError
	var inv *InvalidError
	if err == nil || errors.As(err, &pe) || errors.As(err, &inv) {
		return
	}
	var p *panicError
	if e.cfg.Dev && errors.As(err, &p) {
		slog.Error(err.Error(), "stack", string(p.stack))
		return
	}
	slog.Error(err.Error())
}

// panicError is a recovered panic, with the stack where it happened.
type panicError struct {
	err   error
	stack []byte
	pcs   []uintptr // from the frame that panicked
}

func (p *panicError) Error() string { return p.err.Error() }
func (p *panicError) Unwrap() error { return p.err }

// PanicStack is the stack where the panic happened, for a host's error
// page (livelaravel's debug page shows it).
func (p *panicError) PanicStack() []byte { return p.stack }

// Callers is the stack from the frame that panicked, as
// runtime.Callers fills it.
func (p *panicError) Callers() []uintptr { return p.pcs }

func recovered(format string, a ...any) error {
	return &panicError{err: fmt.Errorf(format, a...), stack: panicStack(debug.Stack()), pcs: panicCallers()}
}

// panicCallers is the stack of a deferred call that recovers, from
// past the deepest runtime.gopanic: the runtime's frames for a fault,
// such as runtime.sigpanic, then the frame that panicked.
func panicCallers() []uintptr {
	pcs := make([]uintptr, 64)
	pcs = pcs[:runtime.Callers(3, pcs)] // past Callers, panicCallers, recovered
	at := -1
	for i, pc := range pcs {
		if f := runtime.FuncForPC(pc - 1); f != nil && f.Name() == "runtime.gopanic" {
			at = i + 1
		}
	}
	if at < 0 {
		return nil
	}
	return pcs[at:]
}

// panicStack is stack from the frame that panicked: the goroutine line,
// then the frames after the deepest panic and the runtime's own.
func panicStack(stack []byte) []byte {
	lines := bytes.SplitAfter(stack, []byte("\n"))
	at := 0
	for i := 1; i+1 < len(lines); i += 2 {
		if bytes.HasPrefix(lines[i], []byte("panic(")) {
			at = i + 2
		}
	}
	if at == 0 {
		return stack
	}
	for at+1 < len(lines) && bytes.HasPrefix(lines[at], []byte("runtime.")) {
		at += 2
	}
	return bytes.Join(append(lines[:1:1], lines[at:]...), nil)
}

func statusOf(err error) int {
	var pe *PublicError
	if errors.As(err, &pe) {
		return http.StatusBadRequest
	}
	return http.StatusInternalServerError
}

func newID() string {
	var b [18]byte
	_, _ = rand.Read(b[:])
	return base64.RawURLEncoding.EncodeToString(b[:])
}

// checkHandlers checks the @event handlers a page's template file names
// against the page's methods.
func (e *Engine) checkHandlers(page any) error {
	if err := e.addDeferred(page); err != nil {
		return err
	}
	if err := e.addStates(page); err != nil {
		return err
	}
	t, err := e.templates()
	if err != nil {
		if e.cfg.Dev {
			return nil // its render fails with the error, until it is fixed
		}
		return err
	}
	if e.colocated {
		if err := colocatedPage(page); err != nil {
			return err
		}
	}
	name := e.templateOf(t, page)
	e.brokenMu.Lock()
	err = e.broken[name]
	e.brokenMu.Unlock()
	if err != nil {
		if e.cfg.Dev {
			return nil // its render fails with the error, until it is fixed
		}
		return err
	}
	if err := checkUses(reflect.TypeOf(page), e.handlers[name+".html"]); err != nil {
		return err
	}
	if err := e.checkDirect(reflect.TypeOf(page)); err != nil {
		return err
	}
	if err := checkRecover(reflect.TypeOf(page)); err != nil {
		return err
	}
	if err := checkPageScript(t, name, reflect.TypeOf(page)); err != nil {
		return err
	}
	if err := fieldProblem(checkSlotTypes(t, name+".html", reflect.TypeOf(page)), e.cfg.Dev); err != nil {
		return err
	}
	if tt := t.Lookup(name); tt != nil && tt.Tree != nil {
		return fieldProblem(checkFields(tt.Tree, reflect.TypeOf(page)), e.cfg.Dev)
	}
	return nil
}

// Only an explicit Component marker opts a page out of a connection.
// Legacy page structs without either marker still handle events.
func statelessPage(pt reflect.Type) bool {
	if pt.Kind() != reflect.Pointer || pt.Elem().Kind() != reflect.Struct {
		return false
	}
	f, ok := pt.Elem().FieldByName("Component")
	return ok && f.Anonymous && f.Type == componentT && len(f.Index) == 1
}

// checkUses checks a template's handler and bind uses against pt, a
// pointer to the struct that handles them.
func checkUses(pt reflect.Type, uses []handlerUse) error {
	if len(uses) == 0 {
		return nil
	}
	page := typeLabel(pt)
	var methods []string
	for i := 0; i < pt.NumMethod(); i++ {
		if m := pt.Method(i); handlerAt(m.Type, 1) && !reservedMethods[m.Name] {
			methods = append(methods, m.Name)
		}
	}
	for _, u := range uses {
		if u.nargs == receiptUse && statelessPage(pt) {
			return fmt.Errorf("live: %s:%d: lv-success and lv-error need a live page; %s embeds live.Component", u.file, u.line, page)
		}
		if u.nargs == formUse {
			continue
		}
		if u.nargs == bindPathUse {
			if err := checkBindPath(pt.Elem(), u.name); err != nil {
				return fmt.Errorf("live: %s:%d: bind %q: %v", u.file, u.line, u.name, err)
			}
			continue
		}
		if u.nargs == bindUse || u.nargs == bindFileUse {
			f, ok := pt.Elem().FieldByName(u.name)
			if !ok || len(f.Index) != 1 {
				var fields []string
				for i := 0; i < pt.Elem().NumField(); i++ {
					fields = append(fields, pt.Elem().Field(i).Name)
				}
				return fmt.Errorf("live: %s:%d: bind: %s has no field %s%s", u.file, u.line, page, u.name, didYouMean(u.name, fields))
			}
			if u.nargs == bindFileUse {
				if f.Type != uploadType {
					return fmt.Errorf("live: %s:%d: bind:file: %s.%s is a %s; make it a live.Upload", u.file, u.line, page, u.name, f.Type)
				}
				if _, err := rulesOf(f); err != nil {
					return fmt.Errorf("live: %s:%d: bind:file: %w", u.file, u.line, err)
				}
				continue
			}
			if !hasTagOption(f.Tag.Get("live"), "client") && !isState(f.Type) {
				return fmt.Errorf("live: %s:%d: bind: %s.%s is not writable from the browser; tag it `live:\"client\"`, or make it a live.State", u.file, u.line, page, u.name)
			}
			continue
		}
		m, ok := pt.MethodByName(u.name)
		if !ok || reservedMethods[u.name] {
			return fmt.Errorf("live: %s:%d: %s has no method %s%s", u.file, u.line, page, u.name, didYouMean(u.name, methods))
		}
		mt := m.Type // receiver first
		if !eventShape(mt) {
			return fmt.Errorf("live: %s:%d: %s.%s is not an event handler: it returns nothing, an error or a *web.Response", u.file, u.line, page, u.name)
		}
		n := 1 + lead(mt, 1) // the receiver, and what the engine passes
		if u.nargs == receiptUse && (mt.NumIn() > n+1 || mt.NumIn() == n+1 && mt.In(n) != responseType) {
			return fmt.Errorf("live: %s:%d: %s.%s takes a live.Response or nothing, as a form's lv-success or lv-error", u.file, u.line, page, u.name)
		}
		if u.nargs >= 0 && u.nargs != mt.NumIn()-n {
			return fmt.Errorf("live: %s:%d: %s takes %d arguments, the template passes %d", u.file, u.line, u.name, mt.NumIn()-n, u.nargs)
		}
	}
	return nil
}

func typeLabel(pt reflect.Type) string {
	if pt.Kind() == reflect.Pointer {
		return "*" + pt.Elem().String()
	}
	return pt.String()
}

func init() {
	testhook.Render = func(engine, comp any) (string, error) {
		e, ok := engine.(*Engine)
		if !ok || e == nil {
			return "", fmt.Errorf("livetest: Render takes the app's *live.Engine")
		}
		return e.renderComponent(comp)
	}
}

// renderComponent renders one component's template with v as it is,
// for livetest.Render.
func (e *Engine) renderComponent(v any) (string, error) {
	t := reflect.TypeOf(v)
	if t == nil || t.Kind() != reflect.Pointer {
		return "", fmt.Errorf("livetest: Render(%T): pass a pointer to a component, like &Card{}", v)
	}
	ct, err := describe(t.Elem())
	if err != nil {
		return "", err
	}
	tm, err := e.templates()
	if err != nil {
		return "", err
	}
	if tm.Lookup("x-"+ct.tag) == nil {
		return "", fmt.Errorf("livetest: Render: no template for %s (%s.html)", typeName(t.Elem()), ct.fileName())
	}
	r := &renderPass{ctx: context.Background(), seen: map[string]bool{}, count: map[string]int{}}
	out, err := e.execute(tm, r, "x-"+ct.tag, v, "", "")
	return stripMarkers(out), err
}
