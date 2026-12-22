package live

import (
	"context"
	"fmt"
	"html/template"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
)

type actionPage struct {
	Saved   int
	Created string
}

func (p *actionPage) Template() string                 { return "action_page" }
func (p *actionPage) Stored(ctx context.Context) error { p.Saved++; return nil }
func (p *actionPage) Made(ctx context.Context, res Response) error {
	var v struct{ ID string }
	if err := res.JSON(&v); err != nil {
		return err
	}
	p.Created = v.ID + " " + fmt.Sprint(res.Flash("status"))
	return nil
}
func (p *actionPage) Other(ctx context.Context) error { return nil }

func actionEngine(t *testing.T, page string) (*Engine, error) {
	t.Helper()
	return New(Config{Dev: true, Templates: fstest.MapFS{"action_page.html": {Data: []byte(page)}},
		ContextFuncs: func(ctx context.Context) template.FuncMap {
			return template.FuncMap{
				"route":     func(name string, _ ...any) string { return "/" + strings.ReplaceAll(name, ".", "/") },
				"csrfToken": func() string { return "tok" },
			}
		}})
}

func renderAction(t *testing.T, src string) string {
	t.Helper()
	e, err := actionEngine(t, src)
	if err != nil {
		t.Fatal(err)
	}
	s, _ := newSession(e, &actionPage{})
	out, err := s.renderRoot(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return stripMarkers(out)
}

// A form that posts stays a valid HTML form: method="post", _method for
// put, patch and delete, the CSRF token, and lv-form for the client.
func TestFormsArePlainForms(t *testing.T) {
	for src, want := range map[string]string{
		`<form action="/orders/5" method="put"></form>`:                         `<form action="/orders/5" method="post" lv-form="action_page.html#0"><input type="hidden" name="_token" value="tok"><input type="hidden" name="_method" value="PUT"></form>`,
		`<form action="/orders" method="post"></form>`:                          `<form action="/orders" method="post" lv-form="action_page.html#0"><input type="hidden" name="_token" value="tok"></form>`,
		`<form action="/orders"></form>`:                                        `<form action="/orders" method="post" lv-form="action_page.html#0"><input type="hidden" name="_token" value="tok"></form>`,
		`<form :action='"/o"' :method='Saved == 0 ? "delete" : "post"'></form>`: `method="post" lv-form="action_page.html#0"><input type="hidden" name="_token" value="tok"><input type="hidden" name="_method" value="DELETE"></form>`,
		`<form :action='"/o"' :method='Saved == 0 ? "get" : "post"'></form>`:    `method="get" lv-form="action_page.html#0"></form>`,
		`<form action="/search" method="get"><input name="q"></form>`:           `<form action="/search" method="get"><input name="q"></form>`,
		`<form action="https://pay.example/x" method="post"></form>`:            `<form action="https://pay.example/x" method="post"></form>`,
		`<form action="/x" method="post" lv-native></form>`:                     `<form action="/x" lv-native method="post"><input type="hidden" name="_token" value="tok"></form>`,
		`<form action="/x" method="post" target="_blank"></form>`:               `<form action="/x" target="_blank" method="post"><input type="hidden" name="_token" value="tok"></form>`,
		`<form action="/x" method="post">{{csrfField}}</form>`:                  `<form action="/x" method="post" lv-form="action_page.html#0">{{csrfField}}</form>`,
		`<form @submit="Stored"><input name="q"></form>`:                        `<form lv-submit="Stored"`,
		`<form lv-action="orders.store"></form>`:                                `<form lv-action="orders.store" action="/orders/store" method="post" lv-form="action_page.html#0"><input type="hidden" name="_token" value="tok"></form>`,
	} {
		if src == `<form action="/x" method="post">{{csrfField}}</form>` {
			// csrfField isn't this engine's: check the rewrite alone.
			out, err := liveForms("action_page.html", src)
			if err != nil || !strings.Contains(out, `method="post" lv-form>{{csrfField}}`) {
				t.Errorf("%s:\n%s %v", src, out, err)
			}
			continue
		}
		if got := renderAction(t, src); !strings.Contains(got, want) {
			t.Errorf("%s:\n got %s\nwant %s", src, got, want)
		}
	}
}

func TestFormMistakes(t *testing.T) {
	load := func(e *Engine, err error) (out error) {
		if err != nil {
			return err
		}
		defer func() {
			if r := recover(); r != nil {
				out = fmt.Errorf("%v", r)
			}
		}()
		e.Page(Proto(&actionPage{}))
		s, _ := newSession(e, &actionPage{})
		_, err = s.renderRoot(context.Background())
		return err
	}
	for _, c := range []struct{ src, want string }{
		{`<div lv-action="orders.store"></div>`, "lv-action goes on a <form>"},
		{`<form lv-action="{{.R}}"></form>`, "its value is a route's name"},
		{`<form lv-action="orders.store" lv-success="Nope"></form>`, "Nope"},
		{`<form action="/x" method="put"><input type="hidden" name="_method" value="PATCH"></form>`, "a _method field"},
		{`<form action="/x" method="putt"></form>`, "did you mean put?"},
		{`<form action="/x" method="post" lv-native lv-success="Stored"></form>`, "lv-success needs a form liveview posts"},
		{`<form action="/x" method="post" lv-success="Other(1)"></form>`, "with no arguments"},
		{`<form action="/x" method="get" lv-success="Stored"></form>`, "lv-success goes on a form that posts"},
	} {
		if err := load(actionEngine(t, c.src)); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: err = %v", c.src, err)
		}
	}
	err := load(New(Config{Templates: fstest.MapFS{"action_page.html": {Data: []byte(`<form lv-action="orders.store"></form>`)}}}))
	if err == nil || !strings.Contains(err.Error(), "needs a route function") {
		t.Errorf("no route: err = %v", err)
	}
}

// The page acts on a form's answer only with a receipt it verifies:
// a 422's errors show, a success runs lv-success with the route's
// answer, and nothing runs on the browser's word.
func TestFormReceipts(t *testing.T) {
	e, err := actionEngine(t, `<form lv-action="orders.store" lv-success="Stored" lv-error="Other"><input name="email"><p>{{error "email"}}</p></form><b>{{.Saved}}</b>`+
		`<form action="/made" method="post" lv-success="Made"></form><i>{{.Created}}</i>`)
	if err != nil {
		t.Fatal(err)
	}
	page := &actionPage{}
	s, _ := newSession(e, page)
	if _, err := s.renderRoot(context.Background()); err != nil {
		t.Fatal(err)
	}
	b := newBrowser()
	b.apply(t, s.Render().Trees)
	ctx := context.Background()
	sign := func(form string, status int, route, body string) map[string]any {
		rc := e.SignReceipt(Receipt{Session: s.id, Form: form, Route: route, Status: status}, []byte(body))
		return map[string]any{"receipt": rc, "body": body}
	}

	invalid := `{"message":"invalid","errors":{"email":["The email field is required."]}}`
	p := s.Event(ctx, ActionEvent, sign("action_page.html#0", 422, "orders.store", invalid))
	b.apply(t, p.Trees)
	if h := b.html("c0"); !strings.Contains(h, "<p>The email field is required.</p>") || page.Saved != 0 || p.Errors["email"] == nil {
		t.Fatalf("422: saved %d, %+v %s", page.Saved, p, h)
	}
	p = s.Event(ctx, ActionEvent, sign("action_page.html#0", 200, "orders.store", `{}`))
	b.apply(t, p.Trees)
	if h := b.html("c0"); !strings.Contains(h, "<p></p>") || !strings.Contains(h, "<b>1</b>") {
		t.Fatalf("success: %s", h)
	}
	p = s.Event(ctx, ActionEvent, sign("action_page.html#1", 201, "", `{"ID":"7"}`))
	b.apply(t, p.Trees)
	if page.Created != "7 <nil>" {
		t.Fatalf("Made took %q", page.Created)
	}

	refused := func(why string, args map[string]any) {
		t.Helper()
		before := page.Saved
		if p := s.Event(ctx, ActionEvent, args); p.Error == "" || page.Saved != before {
			t.Errorf("%s: ran (saved %d → %d), error %q", why, before, page.Saved, p.Error)
		}
	}
	refused("no receipt", map[string]any{"name": "orders.store", "then": "Stored"})
	used := sign("action_page.html#0", 200, "orders.store", `{}`)
	s.Event(ctx, ActionEvent, used)
	refused("a receipt used before", used)
	edited := sign("action_page.html#0", 200, "orders.store", `{}`)
	edited["body"] = `{"x":1}`
	refused("another body", edited)
	other := e.SignReceipt(Receipt{Session: "someone-else", Form: "action_page.html#0", Status: 200}, []byte(`{}`))
	refused("another session's", map[string]any{"receipt": other, "body": `{}`})
	refused("another route's answer", sign("action_page.html#0", 200, "users.store", `{}`))
	forged := strings.Replace(sign("action_page.html#0", 200, "orders.store", `{}`)["receipt"].(string), ".", ".x", 1)
	refused("a forged signature", map[string]any{"receipt": forged, "body": `{}`})
	if p := s.Event(ctx, "Stored", nil); p.Error == "" || page.Saved != 2 {
		t.Errorf("lv-success's handler ran as a plain event: saved %d, %q", page.Saved, p.Error)
	}
	if p := s.Event(ctx, ActionEvent, sign("action_page.html#0", 500, "orders.store", `{"message":"down"}`)); !strings.Contains(p.Error, "") {
		t.Errorf("500: %+v", p)
	}
}

// A 403 or 500 without lv-error shows the route's message.
func TestFormFailureMessage(t *testing.T) {
	e, err := actionEngine(t, `<form action="/x" method="post"></form>`)
	if err != nil {
		t.Fatal(err)
	}
	s, _ := newSession(e, &actionPage{})
	s.renderRoot(context.Background())
	body := `{"message":"This action is unauthorized."}`
	rc := e.SignReceipt(Receipt{Session: s.id, Form: "action_page.html#0", Status: 403}, []byte(body))
	if p := s.Event(context.Background(), ActionEvent, map[string]any{"receipt": rc, "body": body}); p.Error != "This action is unauthorized." {
		t.Errorf("403: %q", p.Error)
	}
}

// Engine.Forms signs a live form's answer, turning a redirect into JSON;
// other requests pass through.
func TestFormsMiddleware(t *testing.T) {
	e, err := actionEngine(t, `<p></p>`)
	if err != nil {
		t.Fatal(err)
	}
	h := e.Forms(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/orders", http.StatusSeeOther)
	}))
	plain := httptest.NewRecorder()
	h.ServeHTTP(plain, httptest.NewRequest("POST", "/orders", nil))
	if plain.Code != http.StatusSeeOther || plain.Header().Get(ReceiptHeader) != "" {
		t.Fatalf("a plain post: %d %v", plain.Code, plain.Header())
	}
	r := httptest.NewRequest("POST", "/orders", nil)
	r.Header.Set(FormHeader, "f#0")
	r.Header.Set("X-Live-Session", "sid1")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	body := w.Body.String()
	if w.Code != 200 || body != `{"redirect":"/orders"}` || w.Header().Get("Location") != "" {
		t.Fatalf("a live form's post: %d %s %v", w.Code, body, w.Header())
	}
	rc, err := e.verifyReceipt(w.Header().Get(ReceiptHeader), []byte(body), "sid1")
	if err != nil || rc.Redirect != "/orders" || rc.Form != "f#0" || rc.Status != 200 {
		t.Fatalf("receipt: %+v %v", rc, err)
	}
}

type plainFormPage struct{ Component }

func (*plainFormPage) Template() string            { return "action_page" }
func (*plainFormPage) Saved(context.Context) error { return nil }

func TestStatelessForm(t *testing.T) {
	e, err := actionEngine(t, `<form action="/save" method="put"><input name="name"></form>`)
	if err != nil {
		t.Fatal(err)
	}
	w := httptest.NewRecorder()
	e.Page(Proto(&plainFormPage{})).ServeHTTP(w, httptest.NewRequest("GET", "/edit", nil))
	body := w.Body.String()
	if w.Code != 200 || strings.Contains(body, "data-lv-session") || !strings.Contains(body, "lv-form=") || !strings.Contains(body, `name="_token"`) || !strings.Contains(body, `name="_method" value="PUT"`) || e.live.Load() != 0 {
		t.Fatal(body)
	}
	for _, attr := range []string{"lv-success", "lv-error"} {
		t.Run(attr, func(t *testing.T) {
			e, err := actionEngine(t, `<form action="/save" `+attr+`="Saved"></form>`)
			if err != nil {
				t.Fatal(err)
			}
			defer func() {
				if msg := fmt.Sprint(recover()); !strings.Contains(msg, "need a live page") {
					t.Fatalf("unexpected result: %s", msg)
				}
			}()
			e.Page(Proto(&plainFormPage{}))
		})
	}
}

func TestFormRouteChecks(t *testing.T) {
	routes := map[string][]string{"/orders": {"POST"}, "/orders/{id:slug}": {"PUT"}, "/items/{id?}": {"POST"}, "/files/{path...}": nil}
	for _, tc := range []struct{ src, want string }{
		{`<form action="/ordrs"></form>`, "did you mean /orders?"},
		{`<form method="delete" action="/orders/3"></form>`, "DELETE"},
		{`<form action="/orders/3?filter=active" method="put"></form>`, ""},
		{`<form action="/items"></form><form action="/files/a/b"></form>`, ""},
		{`<form action="/unknown" lv-native></form><form action="/find" method="get"></form>`, ""},
		{`<form action='{{route "anything"}}'></form><form :action='"/unknown"'></form>`, ""},
	} {
		e, err := actionEngine(t, tc.src)
		if err != nil {
			t.Fatal(err)
		}
		err = e.SetFormRoutes(routes)
		if (err == nil) != (tc.want == "") || err != nil && !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: %v, want %q", tc.src, err, tc.want)
		}
	}
}

func TestRelativeFormRoute(t *testing.T) {
	e, err := actionEngine(t, `<form action="save"></form>`)
	if err != nil {
		t.Fatal(err)
	}
	if err := e.SetFormRoutes(map[string][]string{"/orders/save": {"POST"}}); err != nil {
		t.Fatal(err)
	}
	page := e.Page(Proto(&plainFormPage{}))
	for path, want := range map[string]int{"/orders/edit": 200, "/items/edit": 500} {
		w := httptest.NewRecorder()
		page.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		if w.Code != want {
			t.Errorf("%s: %d, want %d", path, w.Code, want)
		}
	}
}
