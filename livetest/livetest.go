// Package livetest tests live pages in memory, through the app's own
// handler, as a browser would use them:
//
//	func TestOrders(t *testing.T) {
//		page := livetest.New(t, app).Visit("/orders")
//		page.AssertSee("No orders yet")
//		page.Find("#new").Click().AssertSee("New order")
//		page.Find("form input[name=title]").Fill("Pens")
//		page.Find("form").Submit().AssertValid()
//		if livetest.State[*Orders](page).Count != 1 {
//			t.Fatal("not saved")
//		}
//	}
//
// Every action and assertion returns the page, so calls chain. In a
// go.laravel.com app, laravel/livetest drives the same pages through
// webtest, with its sessions and middleware.
package livetest

import (
	"context"
	"encoding/json"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	xhtml "golang.org/x/net/html"

	live "github.com/liveforge/laravel-go-liveview"
	"github.com/liveforge/laravel-go-liveview/internal/testhook"
	"github.com/liveforge/laravel-go-liveview/internal/treeclient"
)

func init() { testhook.On.Store(true) }

// Doer sends a request through the app and returns the response's
// status and body, keeping cookies between requests as a browser does:
// a session takes requests only from the browser its page went to. New
// makes one from an http.Handler; a framework's test client makes one
// from its own (laravel/livetest does).
type Doer func(r *http.Request) (status int, body string)

// HeaderDoer is a Doer that returns the response's headers too: a live
// form's answer carries its receipt in one (live.ReceiptHeader), so a
// test that submits forms drives its page with DriveHeaders.
type HeaderDoer func(r *http.Request) (status int, header http.Header, body string)

// Client visits live pages of one handler, keeping cookies between
// requests as a browser does.
type Client struct {
	t  testing.TB
	do HeaderDoer
}

// New is a client of h: a plain net/http handler, such as the mux that
// mounts the pages and the engine's Runtime.
func New(t testing.TB, h http.Handler) *Client {
	jar, _ := cookiejar.New(nil)
	base, _ := url.Parse("http://example.com/")
	return &Client{t: t, do: func(r *http.Request) (int, http.Header, string) {
		for _, c := range jar.Cookies(base) {
			r.AddCookie(c)
		}
		if r.Header.Get("Origin") == "" && r.Method != http.MethodGet {
			r.Header.Set("Origin", "http://"+r.Host)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		res := w.Result()
		jar.SetCookies(base, res.Cookies())
		b, _ := io.ReadAll(res.Body)
		return res.StatusCode, res.Header, string(b)
	}}
}

// Visit loads the live page at path and joins it, as a browser does; a
// page with Connected has run it when Visit returns.
func (c *Client) Visit(path string) *Page {
	c.t.Helper()
	return DriveHeaders(c.t, c.do, path)
}

// Page is a live page a test drives.
type Page struct {
	*state
	c string // the live component actions go to, "" for the page
}

type state struct {
	t        testing.TB
	do       Doer
	sid      string
	path     string
	document string     // current HTML for a page without a live root
	doH      HeaderDoer // do, with the headers; nil when Drive got a Doer
	prefix   string
	b        *treeclient.Browser
	ref      int
	v        int              // the version of the trees it holds
	filled   map[*node]string // values Fill typed into plain inputs, by element
	refs     map[string]any   // the page script's refs, as the browser holds them
	dom      *node            // the parsed page, until the next change

	// Body is the page's first load.
	Body string
	// last is the reply to the last action.
	last msg
	// layout is the live layout around the page as the browser holds it,
	// the page cut out; nil in any other.
	layout *layout
	// answer is what the route of the form submitted last answered.
	answer *formAnswer
}

// msg is a message from the server.
type msg struct {
	T       string              `json:"t"`
	Ref     int                 `json:"ref"`
	Why     string              `json:"why,omitempty"`
	Trees   json.RawMessage     `json:"trees,omitempty"`
	JS      []live.Command      `json:"js,omitempty"`
	Error   string              `json:"error,omitempty"`
	Status  int                 `json:"status,omitempty"`
	Page    string              `json:"page,omitempty"`
	URL     string              `json:"url,omitempty"`
	Errors  map[string][]string `json:"errors,omitempty"`
	Valid   bool                `json:"valid,omitempty"`
	Pending bool                `json:"pending,omitempty"`
	Refs    map[string]any      `json:"refs,omitempty"`
	V       int                 `json:"v,omitempty"`
	Base    int                 `json:"base,omitempty"`
	Layout  *layoutChange       `json:"layout,omitempty"`
}

// layoutChange is what changed around the page, in a live layout.
type layoutChange struct {
	Base string          `json:"base,omitempty"`
	Key  string          `json:"key"`
	Ops  json.RawMessage `json:"ops,omitempty"`
	Text string          `json:"text,omitempty"`
}

type layout struct {
	key, text string
	dom       *node
}

var layoutAttr = regexp.MustCompile(`<body data-lv-layout="([^"]+)"`)

// layoutOf is the live layout a document shows; nil for none.
func layoutOf(doc string) *layout {
	if !layoutAttr.MatchString(doc) {
		return nil
	}
	return &layout{text: cutRoot(doc)}
}

// cutRoot is a first load's document without the page's root, as the
// server cuts every later one.
func cutRoot(doc string) string {
	z := xhtml.NewTokenizer(strings.NewReader(doc))
	at, from, depth := 0, -1, 0
	for {
		typ := z.Next()
		if typ == xhtml.ErrorToken {
			return doc
		}
		start := at
		at += len(z.Raw())
		name, more := z.TagName()
		if string(name) != "div" {
			continue
		}
		switch typ {
		case xhtml.StartTagToken:
			for from < 0 && more {
				var k []byte
				if k, _, more = z.TagAttr(); string(k) == "data-lv-root" {
					from = start
				}
			}
			if from >= 0 {
				depth++
			}
		case xhtml.EndTagToken:
			if from < 0 {
				continue
			}
			if depth--; depth == 0 {
				return doc[:from] + "\x00" + doc[at:]
			}
		}
	}
}

// change applies a layout's new text, or its steps from the old one.
func (p *Page) change(key, base, text string, ops json.RawMessage) {
	p.t.Helper()
	switch {
	case text != "":
	case p.layout == nil || base != p.layout.key:
		p.t.Fatalf("livetest: the server changed a layout this browser doesn't hold")
	case len(ops) == 0:
		return
	default:
		var err error
		if text, err = treeclient.ApplyText(p.layout.text, ops); err != nil {
			p.t.Fatalf("livetest: applying a layout's change: %v", err)
		}
	}
	if p.layout = layoutOf(text); p.layout != nil {
		p.layout.key = key
	}
}

// Layout is the live layout around the page (a document component that
// embeds live.LiveComponent): what it finds, sees and calls is the
// layout's, not the page's. It fails the test in any other layout.
//
//	page.Layout().Find("#menu").Click().AssertSee("open")
func (p *Page) Layout() *Page {
	p.t.Helper()
	if p.layout == nil {
		p.t.Fatalf("livetest: %s is in no live layout", p.path)
	}
	return &Page{state: p.state, c: layoutAttr.FindStringSubmatch(p.layout.text)[1]}
}

// around reports whether p acts on the layout, or a component in it.
func (p *Page) around() bool { return p.layout != nil && strings.HasPrefix(p.c, "l") }

var (
	sessionAttr = regexp.MustCompile(`data-lv-session="([^"]+)"`)
	scriptSrc   = regexp.MustCompile(`src="([^"]*)/live\.js`)
)

// Wait is how long Visit waits for a page's Connected, and Receive for
// a message from the server.
var Wait = 5 * time.Second

// Drive loads the live page at path through do and joins it.
func Drive(t testing.TB, do Doer, path string) *Page {
	t.Helper()
	return drive(t, do, nil, path)
}

// DriveHeaders is Drive with a doer that returns the response's
// headers, as a page whose forms a test submits needs.
func DriveHeaders(t testing.TB, do HeaderDoer, path string) *Page {
	t.Helper()
	return drive(t, func(r *http.Request) (int, string) {
		status, _, body := do(r)
		return status, body
	}, do, path)
}

func drive(t testing.TB, do Doer, doH HeaderDoer, path string) *Page {
	t.Helper()
	status, body := do(httptest.NewRequest("GET", path, nil))
	if status != http.StatusOK {
		t.Fatalf("livetest: GET %s: status %d: %s", path, status, clip(body))
	}
	return loadPage(t, do, doH, path, body)
}

func loadPage(t testing.TB, do Doer, doH HeaderDoer, path, body string) *Page {
	t.Helper()
	m := sessionAttr.FindStringSubmatch(body)
	if m == nil && scriptSrc.MatchString(body) {
		return &Page{state: &state{t: t, do: do, doH: doH, path: path, Body: body, document: body}}
	}
	if m == nil {
		t.Fatalf("livetest: %s is not a live page (no data-lv-session)", path)
	}
	prefix := "/_live"
	if s := scriptSrc.FindStringSubmatch(body); s != nil {
		if u, err := url.Parse(s[1]); err == nil {
			prefix = u.Path
		}
	}
	p := &Page{state: &state{t: t, do: do, doH: doH, sid: m[1], path: path, prefix: prefix, b: treeclient.New(), Body: body, layout: layoutOf(body)}}
	join := p.send(map[string]any{"t": "join", "s": p.sid})
	if len(join) == 0 || join[0].T != "render" {
		t.Fatalf("livetest: joining %s: %+v", path, join)
	}
	if join[0].Pending {
		p.receive(true)
	}
	return p
}

// Component is the live component with DOM id cid (its data-lv-c): the
// page's actions on it go to the component's handlers.
func (p *Page) Component(cid string) *Page {
	p.t.Helper()
	if !strings.Contains(p.HTML(), `data-lv-c="`+cid+`"`) {
		p.t.Fatalf("livetest: no live component %q on the page", cid)
	}
	return &Page{state: p.state, c: cid}
}

// State is the struct behind page: the page's, or the live
// component's when page is one from Component. Read it between actions.
//
//	if livetest.State[*Counter](page).Count != 3 { … }
func State[T any](page *Page) T {
	page.t.Helper()
	v, ok := testhook.State(page.sid, page.c)
	if !ok {
		page.t.Fatalf("livetest: State: the session or component %q is gone", page.c)
	}
	t, ok := v.(T)
	if !ok {
		var want T
		page.t.Fatalf("livetest: State[%T]: the struct is a %T", want, v)
	}
	return t
}

// Confirm answers yes to the question the last action asked with
// live.Confirm, sending its handler as the browser does once confirmed.
// It fails the test when the last action asked nothing.
func (p *Page) Confirm() *Page {
	p.t.Helper()
	for _, c := range p.last.JS {
		if c.Op != "confirm" {
			continue
		}
		a, _ := c.Arg.(map[string]any)
		cid, _ := a["c"].(string)
		name, _ := a["name"].(string)
		args, _ := a["args"].([]any)
		q := &Page{state: p.state, c: cid}
		return q.event(name, map[string]any{"$args": args})
	}
	p.t.Fatalf("livetest: the last action asked nothing to confirm")
	return p
}

// Call runs handler with args by position, as @click="Delete(.ID)" does.
func (p *Page) Call(handler string, args ...any) *Page {
	p.t.Helper()
	a := map[string]any{}
	if len(args) > 0 {
		a["$args"] = args
	}
	return p.event(handler, a)
}

// Submit runs handler with a form's fields, as @submit="Save" does.
func (p *Page) Submit(handler string, form url.Values) *Page {
	p.t.Helper()
	return p.event(handler, formMap(form))
}

func formMap(form url.Values) map[string]any {
	a := map[string]any{}
	for k, vs := range form {
		if len(vs) == 1 {
			a[k] = vs[0]
		} else {
			a[k] = vs
		}
	}
	return a
}

// Set writes a bound field, as bind:value does when the user types.
func (p *Page) Set(field string, value any) *Page {
	p.t.Helper()
	return p.event("$set", map[string]any{"field": field, "value": value})
}

// SetRef sets a ref of the page's script as the browser does when its
// code changes it (open.value = true): the server's mirror takes it and
// draws what reads it (a component's :open, a :for). A click on a
// browser handler (@click="open = true", @submit="save") can't run in
// a test; set what it sets instead.
func (p *Page) SetRef(name string, value any) *Page {
	p.t.Helper()
	p.Ref("")
	p.refs[name] = value
	q := &Page{state: p.state}
	return q.event("$refs", map[string]any{name: value})
}

// Ref is a ref of the page's script as the browser holds it: its first
// value, then what SetRef and the server's live.SetRef set. JSON
// numbers are float64. nil for a name the script doesn't have.
func (p *Page) Ref(name string) any {
	p.t.Helper()
	if p.refs == nil {
		p.refs = map[string]any{}
		if m := refsAttr.FindStringSubmatch(p.Body); m != nil {
			if err := json.Unmarshal([]byte(html.UnescapeString(m[1])), &p.refs); err != nil {
				p.t.Fatalf("livetest: the page's refs: %v", err)
			}
		}
	}
	return p.refs[name]
}

var refsAttr = regexp.MustCompile(`data-lv-refs="([^"]*)"`)

// File is a file Upload sends.
type File struct {
	Name    string
	Content []byte
}

// Upload sends files to a live.Upload field, as bind:file does when the
// user picks them.
func (p *Page) Upload(field string, files ...File) *Page {
	p.t.Helper()
	for _, f := range files {
		q := url.Values{"field": {field}, "c": {p.c}, "name": {f.Name}}
		r := httptest.NewRequest("POST", p.prefix+"/s/"+url.PathEscape(p.sid)+"/upload?"+q.Encode(), strings.NewReader(string(f.Content)))
		r.Header.Set("Content-Type", "application/octet-stream")
		_, body := p.do(r)
		p.apply(p.decode(body))
	}
	return p
}

// Receive waits for what the server sends outside a reply, such as a
// message Publish delivered to the page, and applies it.
func (p *Page) Receive() *Page {
	p.t.Helper()
	p.receive(true)
	return p
}

// HTML is the page's root as the browser would show it now, or for
// Layout what is around it.
func (p *Page) HTML() string {
	if p.sid == "" {
		return p.document
	}
	if p.around() {
		return p.layout.text
	}
	return p.b.HTML("c0")
}

func (p *Page) event(name string, args map[string]any) *Page {
	p.t.Helper()
	p.send(map[string]any{"t": "event", "c": p.c, "name": name, "args": args})
	return p
}

// Follow goes where the last action moved the page's own address, as the
// browser does after live.PushPatch or a redirect to the same page. It
// fails the test when the last action moved it nowhere, or to another
// page, which Visit opens.
//
//	page.Find("#next").Click().Follow().AssertSee("Row 11")
func (p *Page) Follow() *Page {
	p.t.Helper()
	for _, c := range p.last.JS {
		if c.Op != "patch" {
			continue
		}
		at, err := url.Parse(p.path)
		if err == nil {
			at, err = at.Parse(fmt.Sprint(c.Arg))
		}
		if err != nil {
			p.t.Fatalf("livetest: following %v: %v", c.Arg, err)
		}
		p.send(map[string]any{"t": "patch", "url": at.RequestURI()})
		for _, c := range p.last.JS {
			if c.Op == "visit" {
				p.t.Fatalf("livetest: %s is another page: open it with Visit", at.RequestURI())
			}
		}
		p.path = at.RequestURI()
		return p
	}
	p.fail("want the page's address moved, to follow it")
	return p
}

func (p *Page) send(m map[string]any) []msg {
	p.t.Helper()
	p.ref++
	m["ref"] = p.ref
	r := httptest.NewRequest("POST", p.prefix+"/s/"+url.PathEscape(p.sid), strings.NewReader(string(mustJSON(p.t, m))))
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Accept", "application/json")
	status, body := p.do(r)
	if status != http.StatusOK {
		p.t.Fatalf("livetest: %v: status %d: %s", m["name"], status, clip(body))
	}
	msgs := p.decode(body)
	p.apply(msgs)
	return msgs
}

// receive polls once for messages outside a reply.
func (p *Page) receive(must bool) {
	p.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), Wait)
	defer cancel()
	r := httptest.NewRequest("GET", p.prefix+"/s/"+url.PathEscape(p.sid)+"/poll", nil).WithContext(ctx)
	_, body := p.do(r)
	msgs := p.decode(body)
	if len(msgs) == 0 && must {
		p.t.Fatalf("livetest: the server sent nothing within %s", Wait)
	}
	p.apply(msgs)
}

func (p *Page) decode(body string) []msg {
	p.t.Helper()
	var msgs []msg
	if strings.TrimSpace(body) == "" {
		return nil
	}
	if err := json.Unmarshal([]byte(body), &msgs); err != nil {
		p.t.Fatalf("livetest: a reply that isn't the engine's: %v: %s", err, clip(body))
	}
	return msgs
}

func (p *Page) apply(msgs []msg) {
	p.t.Helper()
	for _, m := range msgs {
		if m.T == "reload" {
			p.t.Fatalf("livetest: the session is gone (the server asked for a reload): %s", whyGone(m.Why))
		}
		switch {
		case m.V == 0:
		case m.T != "render" && m.V <= p.v:
			m.Trees = nil // an older one, which a resync's trees had already
		case m.Base != 0 && m.Base != p.v:
			// One the server sent on its own (what the page published
			// itself, say) is still on its way: ask for every tree, as
			// the browser does.
			m.Trees = nil
			p.send(map[string]any{"t": "resync"})
		default:
			p.v = m.V
		}
		if len(m.Trees) > 0 {
			if err := p.b.Apply(m.Trees); err != nil {
				p.t.Fatalf("livetest: applying a reply: %v", err)
			}
			p.dom, p.filled = nil, nil // what the user typed goes with the elements
		}
		if c := m.Layout; c != nil {
			p.change(c.Key, c.Base, c.Text, c.Ops)
		}
		if len(m.Refs) > 0 {
			p.Ref("") // the page's own first
			for k, v := range m.Refs {
				p.refs[k] = v // live.SetRef: the browser's ref follows
			}
		}
		if m.T == "render" && m.Ref != 0 {
			continue // the join's: not an action's
		}
		p.last = m
	}
}

// whyGone explains serverMsg.Why.
func whyGone(why string) string {
	switch why {
	case "owner":
		return "the owner check failed: Config.Owner names someone else than the page's request (a login, logout or new session cookie in between?), or the request lacks the owner cookie the page set (a Doer must keep cookies)"
	case "expired":
		return "the session expired (SessionTTL)"
	case "taken":
		return "a websocket holds the session"
	case "unknown":
		return "no session has that id (never rendered, swept, or on another server)"
	}
	return "no reason given"
}

func mustJSON(t testing.TB, v any) []byte {
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("livetest: %v", err)
	}
	return b
}

var pageTitle = regexp.MustCompile(`(?is)<title>(.*?)</title>`)

func clip(s string) string {
	// An error page in full hides what it says: its title is the error.
	if m := pageTitle.FindStringSubmatch(s); m != nil && strings.HasPrefix(strings.TrimSpace(s), "<") {
		return strings.TrimSpace(html.UnescapeString(m[1]))
	}
	if len(s) > 2000 {
		return s[:2000] + "…"
	}
	return s
}

// LastError is the last action's error text, "" when it succeeded.
func (p *Page) LastError() string { return p.last.Error }

// LastStatus is the HTTP status of the last action's error, such as 403.
func (p *Page) LastStatus() int { return p.last.Status }

// ErrorPagePath is the path of the page the last action's failure shows
// over the page, "" when it shows none.
func (p *Page) ErrorPagePath() string { return p.last.Page }

// AssertSee fails unless the page shows text, literally or as
// html/template escapes it.
func (p *Page) AssertSee(text string) *Page {
	p.t.Helper()
	if !p.contains(text) {
		p.fail("the page doesn't show %q", text)
	}
	return p
}

// AssertDontSee fails if the page shows text.
func (p *Page) AssertDontSee(text string) *Page {
	p.t.Helper()
	if p.contains(text) {
		p.fail("the page shows %q", text)
	}
	return p
}

// AssertOK fails if the last action failed.
func (p *Page) AssertOK() *Page {
	p.t.Helper()
	if p.last.Error != "" {
		p.fail("the action failed: %s", p.last.Error)
	}
	return p
}

// AssertError fails unless the last action failed with text in its
// message.
func (p *Page) AssertError(text string) *Page {
	p.t.Helper()
	if p.last.Error == "" || !strings.Contains(p.last.Error, text) {
		p.fail("want the action to fail with %q, got %q", text, p.last.Error)
	}
	return p
}

// AssertStatus fails unless the last action failed with an error of
// status, such as 403.
func (p *Page) AssertStatus(status int) *Page {
	p.t.Helper()
	if p.last.Status != status {
		p.fail("want the action to fail with status %d, got %d (%q)", status, p.last.Status, p.last.Error)
	}
	return p
}

// AssertInvalid fails unless the last action's form failed on each of
// fields (any field, with none).
func (p *Page) AssertInvalid(fields ...string) *Page {
	p.t.Helper()
	if len(p.last.Errors) == 0 {
		p.fail("want the form to fail on %v; it passed", fields)
		return p
	}
	for _, f := range fields {
		if len(p.last.Errors[f]) == 0 {
			p.fail("want the form to fail on %q; it failed on %v", f, keys(p.last.Errors))
		}
	}
	return p
}

// AssertValid fails if the last action's form failed on any of fields
// (any field, with none), or the action failed.
func (p *Page) AssertValid(fields ...string) *Page {
	p.t.Helper()
	p.AssertOK()
	if len(fields) == 0 && len(p.last.Errors) > 0 {
		p.fail("want the form to pass; it failed: %v", p.last.Errors)
	}
	for _, f := range fields {
		if len(p.last.Errors[f]) > 0 {
			p.fail("want %q to pass; it failed: %v", f, p.last.Errors[f])
		}
	}
	return p
}

// AssertRedirect fails unless the last action sent the browser to path,
// with PushNavigate, PushPatch or a redirect.
func (p *Page) AssertRedirect(path string) *Page {
	p.t.Helper()
	var went []string
	for _, c := range p.last.JS {
		if c.Op == "visit" || c.Op == "navigate" || c.Op == "patch" || c.Op == "redirect" {
			if fmt.Sprint(c.Arg) == path {
				return p
			}
			went = append(went, fmt.Sprint(c.Arg))
		}
	}
	if p.last.URL == path {
		return p
	}
	if a := p.answer; a != nil && a.Redirect != "" {
		if u, err := url.Parse(a.Redirect); err == nil && (a.Redirect == path || u.RequestURI() == path || u.Path == path) {
			return p
		}
		went = append(went, a.Redirect)
	}
	p.fail("want a redirect to %s; got %v", path, went)
	return p
}

// AssertPushed fails unless the last action pushed a command op, such as
// "show", "focus" or one of the app's own.
func (p *Page) AssertPushed(op string) *Page {
	p.t.Helper()
	var ops []string
	for _, c := range p.last.JS {
		if c.Op == op {
			return p
		}
		ops = append(ops, c.Op)
	}
	p.fail("want the command %q pushed; got %v", op, ops)
	return p
}

// AssertSent fails unless the last action sent want with live.Send: a
// message of want's type whose JSON is want's. A zero want matches any
// message of its type.
func (p *Page) AssertSent(want any) *Page {
	p.t.Helper()
	name := reflect.TypeOf(want)
	for name != nil && name.Kind() == reflect.Pointer {
		name = name.Elem()
	}
	if name == nil || name.Name() == "" {
		p.t.Fatalf("livetest: AssertSent(%T): want a value of a named type, as live.Send sends", want)
	}
	wantJSON := mustJSON(p.t, want)
	anyData := reflect.ValueOf(want).IsZero()
	var got []string
	for _, c := range p.last.JS {
		if c.Op != "event" {
			continue
		}
		var ev struct {
			Name string          `json:"name"`
			Data json.RawMessage `json:"data"`
		}
		_ = json.Unmarshal(mustJSON(p.t, c.Arg), &ev)
		if ev.Name == name.Name() && (anyData || jsonEqual(ev.Data, wantJSON)) {
			return p
		}
		got = append(got, ev.Name+" "+string(ev.Data))
	}
	p.fail("want %s %s sent; got %v", name.Name(), wantJSON, got)
	return p
}

func jsonEqual(a, b []byte) bool {
	var x, y any
	return json.Unmarshal(a, &x) == nil && json.Unmarshal(b, &y) == nil && reflect.DeepEqual(x, y)
}

func (p *Page) contains(text string) bool {
	h := p.HTML()
	return strings.Contains(h, text) || strings.Contains(h, htmlEscape(text))
}

func htmlEscape(s string) string {
	return strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&#34;", "'", "&#39;").Replace(s)
}

func (p *Page) fail(format string, args ...any) {
	p.t.Helper()
	p.t.Errorf("livetest: "+format+"\n\npage:\n%s", append(args, clip(p.HTML()))...)
}

func keys(m map[string][]string) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}
