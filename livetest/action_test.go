package livetest_test

import (
	"context"
	"html/template"
	"net/http"
	"testing"
	"testing/fstest"

	live "github.com/paulmanoni/laravel-go-liveview"
	"github.com/paulmanoni/laravel-go-liveview/livetest"
)

type signup struct{ Saved int }

func (p *signup) Template() string                 { return "signup" }
func (p *signup) Saved1(ctx context.Context) error { p.Saved++; return nil }

// Submit follows an lv-action form to its route and back: the route's
// 422 shows, its success runs lv-success.
func TestSubmitAction(t *testing.T) {
	e, err := live.New(live.Config{
		Funcs: template.FuncMap{"route": func(string) string { return "/users" }},
		Templates: fstest.MapFS{"signup.html": {Data: []byte(
			`<form lv-action="users.store" lv-success="Saved1"><input name="email"><p>{{error "email"}}</p></form><b>saved {{.Saved}}</b>`)}},
	})
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	mux := http.NewServeMux()
	mux.Handle("/signup", e.Page(func() any { return &signup{} }))
	mux.Handle("/_live/", e.Runtime())
	mux.HandleFunc("POST /users", func(w http.ResponseWriter, r *http.Request) {
		email := r.FormValue("email")
		got = append(got, email)
		if email == "" {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusUnprocessableEntity)
			w.Write([]byte(`{"message":"invalid","errors":{"email":["The email field is required."]}}`))
			return
		}
		http.Redirect(w, r, "/signup", http.StatusSeeOther)
	})
	page := livetest.New(t, mux).Visit("/signup")
	page.Find("form").Submit().AssertSee("The email field is required.").AssertSee("saved 0")
	page.Find("input").Fill("a@b.c")
	page.Find("form").Submit().AssertDontSee("required").AssertSee("saved 1")
	if len(got) != 2 || got[1] != "a@b.c" {
		t.Fatalf("the route got %q", got)
	}
}
