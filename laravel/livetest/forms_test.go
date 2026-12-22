package livetest_test

import (
	"context"
	"strings"
	"sync"
	"testing"
	"testing/fstest"

	"go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/laraveltest"
	"go.laravel.com/routing"
	"go.laravel.com/validation"
	"go.laravel.com/validation/rule"
	"go.laravel.com/web"
	"go.laravel.com/webtest"

	live "github.com/liveforge/laravel-go-liveview"
	livelaravel "github.com/liveforge/laravel-go-liveview/laravel"
	"github.com/liveforge/laravel-go-liveview/laravel/livetest"
)

var levels struct {
	sync.Mutex
	names []string
}

type Levels struct {
	Rows     []string
	FormOpen bool
}

func (p *Levels) Mount(ctx context.Context) error {
	levels.Lock()
	defer levels.Unlock()
	p.Rows = append([]string(nil), levels.names...)
	return nil
}

func (p *Levels) Add(ctx context.Context) error { p.FormOpen = true; return nil }

type LevelForm struct {
	Name string `json:"name"`
}

func (f *LevelForm) Rules() validation.Rules {
	return validation.For(f, rule.Field(&f.Name, rule.Required))
}

// storeLevel is an ordinary route: it validates, saves and redirects
// back with a flash, as it would for a form without JavaScript.
func storeLevel(r *web.Request) *web.Response {
	in, err := r.Validate[LevelForm]()
	if err != nil {
		return web.Fail(err)
	}
	levels.Lock()
	levels.names = append(levels.names, in.Name)
	levels.Unlock()
	return web.Back().With("status", "Level added.")
}

func levelsApp(t *testing.T) *laravel.App {
	levels.Lock()
	levels.names = nil
	levels.Unlock()
	lv := livelaravel.New(livelaravel.Config{Templates: fstest.MapFS{"levels.html": {Data: []byte(`<p role="status">{{with session "status"}}{{.}}{{end}}</p>
<button @click="Add">Add level</button>
<ul>{{range .Rows}}<li>{{.}}</li>{{end}}</ul>
{{if .FormOpen}}<form id="level-form" action='{{route "levels.store"}}' method="post" novalidate><input name="name"><span>{{error "name"}}</span></form>{{end}}`)}}})
	a, err := laravel.New(laravel.Options{
		Config: laraveltest.Config(), Env: config.NewEnv(nil), Packages: []laravel.Package{lv},
		Routes: laravel.Routes{Web: func(route *routing.Router, _ *config.Config) {
			livelaravel.Live("/levels", &Levels{})
			route.Post("/levels", storeLevel).Name("levels.store")
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { a.Close() })
	return a
}

// A plain Laravel form on a live page: it posts to its route, which
// validates and redirects back with a flash. The 422 shows on the
// field; the redirect refreshes the page in place, so the new row is
// there, the form is closed and the flash shows.
func TestPlainLaravelForm(t *testing.T) {
	client := webtest.New(t, levelsApp(t))
	page := livetest.Visit(t, client, "/levels")
	page.Find("button").Click().AssertSee(`id="level-form"`)
	if !strings.Contains(page.HTML(), `name="_token"`) {
		t.Fatalf("the form has no CSRF token:\n%s", page.HTML())
	}
	page.Find("form").Submit().AssertSee("The name field is required.").AssertSee(`id="level-form"`)
	page.Find(`input[name="name"]`).Fill("Diploma")
	page.Find("form").Submit().
		AssertRedirect("/levels").AssertFlash("status", "Level added.").
		AssertSee("<li>Diploma</li>").AssertSee("Level added.").AssertDontSee(`id="level-form"`)
	// The flash came with the answer: a later page load doesn't show it.
	if res := client.Get("/levels"); strings.Contains(res.Body, "Level added.") {
		t.Errorf("the flash shows again on a later load")
	}
}

type PlainLevels struct{ live.Component }

func (*PlainLevels) Template() string { return "plain_levels" }

func TestStatelessLaravelForm(t *testing.T) {
	lv := livelaravel.New(livelaravel.Config{Templates: fstest.MapFS{"plain_levels.html": {Data: []byte(`<form action="/save"><input name="name"><span>{{error "name"}}</span></form>{{with session "status"}}{{.}}{{end}}`)}}})
	a, err := laravel.New(laravel.Options{Config: laraveltest.Config(), Env: config.NewEnv(nil), Packages: []laravel.Package{lv}, Routes: laravel.Routes{Web: func(route *routing.Router, _ *config.Config) {
		livelaravel.Live("/plain", &PlainLevels{})
		route.Post("/save", storeLevel)
	}}})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	client := webtest.New(t, a)
	page := livetest.Visit(t, client, "/plain")
	page.AssertDontSee("data-lv-session")
	page.Find("form").Submit().AssertRedirect("/plain").AssertSee("The name field is required.")
	page.Find(`input[name="name"]`).Fill("Diploma")
	page.Find("form").Submit().AssertRedirect("/plain").AssertSee("Level added.").AssertDontSee("The name field is required.")
	if strings.Contains(client.Get("/plain").Body, "Level added.") {
		t.Error("flash was repeated")
	}
}
