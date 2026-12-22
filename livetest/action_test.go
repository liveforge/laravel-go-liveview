package livetest_test

import (
	"context"
	"html/template"
	"net/http"
	"testing"
	"testing/fstest"

	live "github.com/liveforge/laravel-go-liveview"
	"github.com/liveforge/laravel-go-liveview/livetest"
)

type signup struct {
	Saved int
	Open  bool
}

func (p *signup) Template() string                 { return "signup" }
func (p *signup) Saved1(ctx context.Context) error { p.Saved++; return nil }
func (p *signup) Show(ctx context.Context) error   { p.Open = true; return nil }

func signupApp(t *testing.T, page string) (*live.Engine, *[]string) {
	t.Helper()
	e, err := live.New(live.Config{
		Funcs:     template.FuncMap{"route": func(string, ...any) string { return "/users" }},
		Templates: fstest.MapFS{"signup.html": {Data: []byte(page)}},
	})
	if err != nil {
		t.Fatal(err)
	}
	return e, new([]string)
}

func signupMux(e *live.Engine, got *[]string) http.Handler {
	mux := http.NewServeMux()
	mux.Handle("/signup", e.Page(func() any { return &signup{} }))
	mux.Handle("/_live/", e.Runtime())
	mux.HandleFunc("POST /users", func(w http.ResponseWriter, r *http.Request) {
		email := r.FormValue("email")
		*got = append(*got, r.FormValue("_method")+" "+email)
		if email == "" {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusUnprocessableEntity)
			w.Write([]byte(`{"message":"invalid","errors":{"email":["The email field is required."]}}`))
			return
		}
		http.Redirect(w, r, "/signup", http.StatusSeeOther)
	})
	return e.Forms(mux)
}

// Submit posts a form to its route and back, as the browser does: the
// route's 422 shows, its success runs lv-success.
func TestSubmitForm(t *testing.T) {
	e, got := signupApp(t, `<form lv-action="users.store" lv-success="Saved1"><input name="email"><p>{{error "email"}}</p></form><b>saved {{.Saved}}</b>`)
	page := livetest.New(t, signupMux(e, got)).Visit("/signup")
	page.Find("form").Submit().AssertSee("The email field is required.").AssertSee("saved 0")
	page.Find(`input[name="email"]`).Fill("a@b.c")
	page.Find("form").Submit().AssertDontSee("required").AssertSee("saved 1")
	if len(*got) != 2 || (*got)[1] != " a@b.c" {
		t.Fatalf("the route got %q", *got)
	}
}

// A form's redirect, without lv-success, refreshes the page in place:
// it mounts again, so what it had open closes.
func TestSubmitFormRefreshes(t *testing.T) {
	e, got := signupApp(t, `<button @click="Show">add</button><div :if="Open"><form action="/users" method="put"><input name="email"></form></div><b>open {{.Open}}</b>`)
	page := livetest.New(t, signupMux(e, got)).Visit("/signup")
	page.Find("button").Click().AssertSee("open true")
	page.Find(`input[name="email"]`).Fill("a@b.c")
	page.Find("form").Submit().AssertRedirect("/signup").AssertSee("open false")
	if len(*got) != 1 || (*got)[0] != "PUT a@b.c" {
		t.Fatalf("the route got %q", *got)
	}
}
