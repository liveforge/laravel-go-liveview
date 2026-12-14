// Package livetest tests live pages the way webtest tests routes: in
// memory, through the app's own handler, with its middleware, sessions
// and validation. A test visits a page, acts as the browser would, and
// asserts on the page the browser would show:
//
//	func TestLevels(t *testing.T) {
//		client := webtest.New(t, app).ActingAs(admin)
//
//		page := livetest.Visit(t, client, "/admin/levels")
//		page.AssertSee("Academic levels")
//		page.Submit("Save", url.Values{"name": {""}}).AssertInvalid("name")
//		page.Submit("Save", url.Values{"name": {"PhD"}}).AssertValid().AssertSee("PhD")
//		page.Call("Delete", 3).AssertDontSee("Diploma")
//	}
//
// Every action and assertion returns the page, so calls chain.
package livetest

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"net/url"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"go.laravel.com/webtest"

	live "github.com/paulmanoni/laravel-go-liveview"
	"github.com/paulmanoni/laravel-go-liveview/internal/treeclient"
)

// Page is a live page a test drives.
type Page struct {
	*state
	c string // the live component actions go to, "" for the page
}

type state struct {
	t      testing.TB
	client *webtest.Client
	sid    string
	prefix string
	b      *treeclient.Browser
	ref    int

	// Response is the page's first load.
	Response *webtest.Response
	// last is the reply to the last action.
	last msg
}

// msg is a message from the server.
type msg struct {
	T       string              `json:"t"`
	Ref     int                 `json:"ref"`
	Trees   json.RawMessage     `json:"trees,omitempty"`
	JS      []live.Command      `json:"js,omitempty"`
	Error   string              `json:"error,omitempty"`
	Status  int                 `json:"status,omitempty"`
	Page    string              `json:"page,omitempty"`
	URL     string              `json:"url,omitempty"`
	Errors  map[string][]string `json:"errors,omitempty"`
	Valid   bool                `json:"valid,omitempty"`
	Pending bool                `json:"pending,omitempty"`
}

var (
	sessionAttr = regexp.MustCompile(`data-lv-session="([^"]+)"`)
	scriptSrc   = regexp.MustCompile(`src="([^"]*)/live\.js`)
)

// Wait is how long Visit waits for a page's Connected, and Receive for
// a message from the server.
var Wait = 5 * time.Second

// Visit loads the live page at path with client, as a browser would, and
// joins it; a page with Connected has run it when Visit returns.
func Visit(t testing.TB, client *webtest.Client, path string) *Page {
	t.Helper()
	res := client.Get(path).AssertOK()
	m := sessionAttr.FindStringSubmatch(res.Body)
	if m == nil {
		t.Fatalf("livetest: %s is not a live page (no data-lv-session)", path)
	}
	prefix := "/_live"
	if s := scriptSrc.FindStringSubmatch(res.Body); s != nil {
		if u, err := url.Parse(s[1]); err == nil {
			prefix = u.Path
		}
	}
	p := &Page{state: &state{t: t, client: client, sid: m[1], prefix: prefix, b: treeclient.New(), Response: res}}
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
	a := map[string]any{}
	for k, vs := range form {
		if len(vs) == 1 {
			a[k] = vs[0]
		} else {
			a[k] = vs
		}
	}
	return p.event(handler, a)
}

// Set writes a bound field, as bind:value does when the user types.
func (p *Page) Set(field string, value any) *Page {
	p.t.Helper()
	return p.event("$set", map[string]any{"field": field, "value": value})
}

// Upload sends files to a live.Upload field, as bind:file does when the
// user picks them: webtest.FakeImage("", "me.png", 10, 10).
func (p *Page) Upload(field string, files ...webtest.File) *Page {
	p.t.Helper()
	for _, f := range files {
		q := url.Values{"field": {field}, "c": {p.c}, "name": {f.Name}}
		res := p.client.PostBody(p.prefix+"/s/"+url.PathEscape(p.sid)+"/upload?"+q.Encode(), "application/octet-stream", f.Content)
		p.apply(p.decode(res.Body))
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

// HTML is the page's root as the browser would show it now.
func (p *Page) HTML() string { return p.b.HTML("c0") }

func (p *Page) event(name string, args map[string]any) *Page {
	p.t.Helper()
	p.send(map[string]any{"t": "event", "c": p.c, "name": name, "args": args})
	return p
}

func (p *Page) send(m map[string]any) []msg {
	p.t.Helper()
	p.ref++
	m["ref"] = p.ref
	res := p.client.WithHeader("Accept", "application/json").
		PostBody(p.prefix+"/s/"+url.PathEscape(p.sid), "application/json", mustJSON(p.t, m))
	if res.Status != 200 {
		p.t.Fatalf("livetest: %v: status %d: %s", m["name"], res.Status, res.Body)
	}
	msgs := p.decode(res.Body)
	p.apply(msgs)
	return msgs
}

// receive polls once for messages outside a reply.
func (p *Page) receive(must bool) {
	p.t.Helper()
	var cancel context.CancelFunc
	c := p.client.WithContext(func(ctx context.Context) context.Context {
		ctx, cancel = context.WithTimeout(ctx, Wait)
		return ctx
	})
	req := httptest.NewRequest("GET", p.prefix+"/s/"+url.PathEscape(p.sid)+"/poll", nil)
	res := c.Do(req)
	if cancel != nil {
		cancel()
	}
	msgs := p.decode(res.Body)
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
		p.t.Fatalf("livetest: a reply that isn't the engine's: %v: %s", err, body)
	}
	return msgs
}

func (p *Page) apply(msgs []msg) {
	p.t.Helper()
	for _, m := range msgs {
		if m.T == "reload" {
			p.t.Fatalf("livetest: the session is gone (the server asked for a reload)")
		}
		if len(m.Trees) > 0 {
			if err := p.b.Apply(m.Trees); err != nil {
				p.t.Fatalf("livetest: applying a reply: %v", err)
			}
		}
		if m.T == "render" && m.Ref != 0 {
			continue // the join's: not an action's
		}
		p.last = m
	}
}

func mustJSON(t testing.TB, v any) []byte {
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("livetest: %v", err)
	}
	return b
}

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
// status, such as 403 for a web.Abort(403).
func (p *Page) AssertStatus(status int) *Page {
	p.t.Helper()
	if p.last.Status != status {
		p.fail("want the action to fail with status %d, got %d (%q)", status, p.last.Status, p.last.Error)
	}
	return p
}

// ErrorPage loads the error page the last action's failure shows over
// the page, as the browser does: the framework's debug page for a
// server error in debug mode, the app's error view for a 403.
func (p *Page) ErrorPage() *webtest.Response {
	p.t.Helper()
	if p.last.Page == "" {
		p.t.Fatalf("livetest: the last action shows no error page (error %q, status %d)", p.last.Error, p.last.Status)
	}
	return p.client.Get(p.last.Page)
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
	h := p.HTML()
	if len(h) > 2000 {
		h = h[:2000] + "…"
	}
	p.t.Errorf("livetest: "+format+"\n\npage:\n%s", append(args, h)...)
}

func keys(m map[string][]string) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}
