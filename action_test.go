package live

import (
	"context"
	"fmt"
	"html/template"
	"strings"
	"testing"
	"testing/fstest"
)

type actionPage struct{ Saved int }

func (p *actionPage) Template() string                 { return "action_page" }
func (p *actionPage) Stored(ctx context.Context) error { p.Saved++; return nil }

func actionEngine(t *testing.T, page string) (*Engine, error) {
	t.Helper()
	return New(Config{Dev: true, Templates: fstest.MapFS{"action_page.html": {Data: []byte(page)}},
		ContextFuncs: func(ctx context.Context) template.FuncMap {
			return template.FuncMap{
				"route":     func(name string) string { return "/" + strings.ReplaceAll(name, ".", "/") },
				"csrfToken": func() string { return "tok" },
			}
		}})
}

// <form lv-action> posts to its route, also without JavaScript; the
// route's 422 shows as {{error}}, and a success runs lv-success.
func TestFormAction(t *testing.T) {
	e, err := actionEngine(t, `<form lv-action="orders.store" lv-success="Stored"><input name="email"><p>{{error "email"}}</p></form><b>{{.Saved}}</b>`)
	if err != nil {
		t.Fatal(err)
	}
	page := &actionPage{}
	s, _ := newSession(e, page)
	out, err := s.renderRoot(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	want := `<form lv-action="orders.store" action="/orders/store" method="post" lv-success="Stored"><input type="hidden" name="_token" value="tok">`
	if got := stripMarkers(out); !strings.Contains(got, want) {
		t.Fatalf("missing %s in\n%s", want, got)
	}
	b := newBrowser()
	b.apply(t, s.Render().Trees)
	ctx := context.Background()
	p := s.Event(ctx, ActionEvent, map[string]any{"name": "orders.store", "then": "Stored",
		"errors": map[string]any{"email": []any{"The email field is required."}}})
	b.apply(t, p.Trees)
	if h := b.html("c0"); !strings.Contains(h, "<p>The email field is required.</p>") || page.Saved != 0 {
		t.Fatalf("422: saved %d, %s", page.Saved, h)
	}
	p = s.Event(ctx, ActionEvent, map[string]any{"name": "orders.store", "then": "Stored"})
	b.apply(t, p.Trees)
	if h := b.html("c0"); !strings.Contains(h, "<p></p>") || !strings.Contains(h, "<b>1</b>") {
		t.Fatalf("success: %s", h)
	}
}

func TestFormActionMistakes(t *testing.T) {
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

type addressPage struct {
	Country string `live:"client"`
}

func (p *addressPage) Template() string { return "action_page" }
func (p *addressPage) Cities() []string {
	return map[string][]string{"ke": {"Nairobi", "Mombasa"}, "tz": {"Arusha"}}[p.Country]
}

// A dependent select in an lv-action form: the first is bound, the
// second lists what it allows; both post with the form.
func TestDependentSelect(t *testing.T) {
	e, err := actionEngine(t, `<form lv-action="addresses.store"><select name="country" bind:value="Country"><option value="ke">Kenya</option><option value="tz">Tanzania</option></select>`+
		`<select name="city">{{range .Cities}}<option>{{.}}</option>{{end}}</select></form>`)
	if err != nil {
		t.Fatal(err)
	}
	s, _ := newSession(e, &addressPage{Country: "ke"})
	if _, err := s.renderRoot(context.Background()); err != nil {
		t.Fatal(err)
	}
	b := newBrowser()
	b.apply(t, s.Render().Trees)
	p := s.Event(context.Background(), SetEvent, map[string]any{"field": "Country", "value": "tz"})
	if p.Error != "" {
		t.Fatal(p.Error)
	}
	b.apply(t, p.Trees)
	if h := b.html("c0"); !strings.Contains(h, `<select name="city"><option>Arusha</option></select>`) {
		t.Fatalf("cities: %s", h)
	}
}
