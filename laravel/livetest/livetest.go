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
//		page.Find("#level-3 button.delete").Click().AssertDontSee("Diploma")
//	}
//
// Every action and assertion returns the page, so calls chain. It is
// the root livetest package driven through webtest; that package tests
// plain net/http apps.
package livetest

import (
	"net/http"
	"net/url"
	"testing"
	"time"

	"go.laravel.com/webtest"

	"github.com/liveforge/laravel-go-liveview/livetest"
)

// Page is a live page a test drives.
type Page struct {
	p      *livetest.Page
	t      testing.TB
	client *webtest.Client

	// Response is the page's first load.
	Response *webtest.Response
}

// Wait is how long Visit waits for a page's Connected, and Receive for
// a message from the server.
var Wait = 5 * time.Second

// Visit loads the live page at path with client, as a browser would, and
// joins it; a page with Connected has run it when Visit returns.
func Visit(t testing.TB, client *webtest.Client, path string) *Page {
	t.Helper()
	livetest.Wait = Wait
	pg := &Page{client: client, t: t}
	first := true
	do := func(r *http.Request) (int, http.Header, string) {
		c := client
		if r.Method != http.MethodGet {
			c = client.WithoutRedirects() // the page follows its forms' itself
		}
		res := c.Do(r)
		if first {
			first = false
			pg.Response = res
		}
		return res.Status, res.Header, res.Body
	}
	pg.p = livetest.DriveHeaders(t, do, path)
	return pg
}

func (p *Page) wrap(q *livetest.Page) *Page {
	return &Page{p: q, t: p.t, client: p.client, Response: p.Response}
}

// State is the struct behind page: the page's, or the live component's
// when page is one from Component. Read it between actions.
func State[T any](page *Page) T {
	page.t.Helper()
	return livetest.State[T](page.p)
}

// Component is the live component with DOM id cid (its data-lv-c): the
// page's actions on it go to the component's handlers.
func (p *Page) Component(cid string) *Page {
	p.t.Helper()
	return p.wrap(p.p.Component(cid))
}

// Layout is the live layout around the page: what it finds, sees and
// calls is the layout's.
func (p *Page) Layout() *Page {
	p.t.Helper()
	return p.wrap(p.p.Layout())
}

// Confirm answers yes to the last action's live.Confirm, running its
// handler as the browser does once confirmed.
func (p *Page) Confirm() *Page {
	p.t.Helper()
	return p.wrap(p.p.Confirm())
}

// Call runs handler with args by position, as @click="Delete(.ID)" does.
func (p *Page) Call(handler string, args ...any) *Page {
	p.t.Helper()
	return p.wrap(p.p.Call(handler, args...))
}

// Submit runs handler with a form's fields, as @submit="Save" does.
func (p *Page) Submit(handler string, form url.Values) *Page {
	p.t.Helper()
	return p.wrap(p.p.Submit(handler, form))
}

// Set writes a bound field, as bind:value does when the user types.
func (p *Page) Set(field string, value any) *Page {
	p.t.Helper()
	return p.wrap(p.p.Set(field, value))
}

// SetRef sets a ref of the page's script as the browser does when its
// code changes it: the server's mirror takes it and draws what reads it.
// A browser handler (@click="open = true") can't run in a test; set what
// it sets instead.
func (p *Page) SetRef(name string, value any) *Page {
	p.t.Helper()
	return p.wrap(p.p.SetRef(name, value))
}

// Ref is a ref of the page's script as the browser holds it: its first
// value, then what SetRef and live.SetRef set. JSON numbers are float64.
func (p *Page) Ref(name string) any {
	p.t.Helper()
	return p.p.Ref(name)
}

// Upload sends files to a live.Upload field, as bind:file does when the
// user picks them: webtest.FakeImage("", "me.png", 10, 10).
func (p *Page) Upload(field string, files ...webtest.File) *Page {
	p.t.Helper()
	fs := make([]livetest.File, len(files))
	for i, f := range files {
		fs[i] = livetest.File{Name: f.Name, Content: f.Content}
	}
	return p.wrap(p.p.Upload(field, fs...))
}

// Follow goes where the last action moved the page's own address, as the
// browser does after live.PushPatch or a redirect to the same page.
func (p *Page) Follow() *Page {
	p.t.Helper()
	return p.wrap(p.p.Follow())
}

// Receive waits for what the server sends outside a reply, such as a
// message Publish delivered to the page, and applies it.
func (p *Page) Receive() *Page {
	p.t.Helper()
	livetest.Wait = Wait
	return p.wrap(p.p.Receive())
}

// HTML is the page's root as the browser would show it now.
func (p *Page) HTML() string { return p.p.HTML() }

// Find is the first element sel matches (tags, #id, .class,
// [attr=value], descendants); its actions use the element's wiring.
func (p *Page) Find(sel string) *Element {
	p.t.Helper()
	return &Element{e: p.p.Find(sel), p: p}
}

// Count is how many elements sel matches.
func (p *Page) Count(sel string) int { return p.p.Count(sel) }

// AssertSee fails unless the page shows text, literally or as
// html/template escapes it.
func (p *Page) AssertSee(text string) *Page {
	p.t.Helper()
	p.p.AssertSee(text)
	return p
}

// SubmitForm fills the form at sel with values, by its fields' names, and
// submits it as the browser would:
//
//	page.SubmitForm("#product", url.Values{"name": {"Mug"}}).AssertValid()
//
// A field it doesn't name keeps what the form shows; a name the form has no
// field for fails the test.
func (p *Page) SubmitForm(sel string, values url.Values) *Page {
	p.t.Helper()
	return p.wrap(p.p.SubmitForm(sel, values))
}

// AssertDontSee fails if the page shows text.
func (p *Page) AssertDontSee(text string) *Page {
	p.t.Helper()
	p.p.AssertDontSee(text)
	return p
}

// AssertOK fails if the last action failed.
func (p *Page) AssertOK() *Page {
	p.t.Helper()
	p.p.AssertOK()
	return p
}

// AssertError fails unless the last action failed with text in its
// message.
func (p *Page) AssertError(text string) *Page {
	p.t.Helper()
	p.p.AssertError(text)
	return p
}

// AssertStatus fails unless the last action failed with an error of
// status, such as 403 for a web.Abort(403).
func (p *Page) AssertStatus(status int) *Page {
	p.t.Helper()
	p.p.AssertStatus(status)
	return p
}

// ErrorPage loads the error page the last action's failure shows over
// the page, as the browser does: the framework's debug page for a
// server error in debug mode, the app's error view for a 403.
func (p *Page) ErrorPage() *webtest.Response {
	p.t.Helper()
	path := p.p.ErrorPagePath()
	if path == "" {
		p.t.Fatalf("livetest: the last action shows no error page (error %q, status %d)", p.p.LastError(), p.p.LastStatus())
	}
	return p.client.Get(path)
}

// AssertInvalid fails unless the last action's form failed on each of
// fields (any field, with none).
func (p *Page) AssertInvalid(fields ...string) *Page {
	p.t.Helper()
	p.p.AssertInvalid(fields...)
	return p
}

// AssertValid fails if the last action's form failed on any of fields
// (any field, with none), or the action failed.
func (p *Page) AssertValid(fields ...string) *Page {
	p.t.Helper()
	p.p.AssertValid(fields...)
	return p
}

// AssertRedirect fails unless the last action sent the browser to path,
// with PushNavigate, PushPatch or a redirect.
func (p *Page) AssertRedirect(path string) *Page {
	p.t.Helper()
	p.p.AssertRedirect(path)
	return p
}

// AssertFlash fails unless the route of the form submitted last
// flashed want under key (web.Back().With("status", want)).
func (p *Page) AssertFlash(key string, want any) *Page {
	p.t.Helper()
	return p.wrap(p.p.AssertFlash(key, want))
}

// AssertPushed fails unless the last action pushed a command op, such as
// "show", "focus" or one of the app's own.
func (p *Page) AssertPushed(op string) *Page {
	p.t.Helper()
	p.p.AssertPushed(op)
	return p
}

// AssertSent fails unless the last action sent want with live.Send: a
// message of want's type whose JSON is want's. A zero want matches any
// message of its type.
func (p *Page) AssertSent(want any) *Page {
	p.t.Helper()
	p.p.AssertSent(want)
	return p
}

// Element is an element of the page Find found.
type Element struct {
	e *livetest.Element
	p *Page
}

// Component is the page acting on the live component the element is in:
// page.Find("#users").Component().
func (e *Element) Component() *Page {
	e.p.t.Helper()
	return e.p.wrap(e.e.Component())
}

// Click clicks the element: its (or its nearest ancestor's) @click, or
// a submit button's form's @submit. It fails when nothing would happen.
func (e *Element) Click() *Page {
	e.p.t.Helper()
	return e.p.wrap(e.e.Click())
}

// Submit submits the element's form with its fields and what Fill typed.
func (e *Element) Submit() *Page {
	e.p.t.Helper()
	return e.p.wrap(e.e.Submit())
}

// Fill types value into a field: a bound field is written, an @input or
// @change runs, a plain field keeps it for Submit.
func (e *Element) Fill(value string) *Page {
	e.p.t.Helper()
	return e.p.wrap(e.e.Fill(value))
}

// Check ticks a checkbox or picks a radio button.
func (e *Element) Check() *Page {
	e.p.t.Helper()
	return e.p.wrap(e.e.Check())
}

// Uncheck clears a checkbox.
func (e *Element) Uncheck() *Page {
	e.p.t.Helper()
	return e.p.wrap(e.e.Uncheck())
}

// Text is the element's text.
func (e *Element) Text() string { return e.e.Text() }

// Attr is the element's attribute name, "" when it has none.
func (e *Element) Attr(name string) string { return e.e.Attr(name) }
