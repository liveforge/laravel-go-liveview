package livetest_test

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"testing/fstest"

	"go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/laraveltest"
	"go.laravel.com/routing"
	"go.laravel.com/session"
	"go.laravel.com/web"

	live "github.com/liveforge/laravel-go-liveview"
	livelaravel "github.com/liveforge/laravel-go-liveview/laravel"
	"github.com/liveforge/laravel-go-liveview/laravel/livetest"
)

// StaffLayout is a live layout whose events need staff.menu.
type StaffLayout struct {
	live.LiveComponent
	MenuOpen live.State[bool]
	Request  *web.Request
	URL      *url.URL
	Seen     string // the route the last event ran through
}

func (*StaffLayout) Permission() string { return "staff.menu" }

func (l *StaffLayout) Toggle(ctx context.Context) error {
	l.MenuOpen.Set(!l.MenuOpen.Get())
	l.Seen = l.Request.Route().Name
	return nil
}

var _ = live.Register[StaffLayout]()

type StaffHome struct{ N int }

func (h *StaffHome) Add(context.Context) error { h.N++; return nil }

type StaffOrders struct{ live.Component }

func staffApp(t *testing.T) *laraveltest.Client {
	const use = `<script setup>import StaffLayout from "./staff_layout"</script>`
	lv := livelaravel.New(livelaravel.Config{Templates: fstest.MapFS{
		"staff_layout.html": {Data: []byte(`<!doctype html><html><head><title>{{ Title }}</title></head><body><button id="menu" @click="Toggle">{{ MenuOpen ? "open" : "shut" }}</button><i>{{ Seen }}</i><b>{{ URL.Path }}</b><main>{{ Children }}</main></body></html>`)},
		"staff_home.html":   {Data: []byte(use + `<StaffLayout title="Home"><button id="add" @click="Add">{{ N }}</button><form action="/save" method="post"></form></StaffLayout>`)},
		"staff_orders.html": {Data: []byte(use + `<StaffLayout title="Orders"><p>{{ session("status") }}</p></StaffLayout>`)},
	}})
	return laraveltest.New(t, laravel.Options{
		Config: laraveltest.Config(), Env: config.NewEnv(nil), Packages: []laravel.Package{lv},
		Routes: laravel.Routes{Web: func(route *routing.Router, _ *config.Config) {
			livelaravel.Live("/home", &StaffHome{}).Name("home")
			livelaravel.Live("/orders", &StaffOrders{}).Name("orders")
			// What a sign-in does to the browser's session.
			route.Get("/sign-in/{user}", func(r *web.Request) *web.Response {
				r.Session().Regenerate()
				r.Session().Put(session.UserIDKey, r.PathValue("user"))
				return web.NoContent()
			})
			route.Post("/save", func(*web.Request) *web.Response { return web.Redirect("/orders").With("status", "Saved.") })
		}},
	})
}

// A live layout's events run through the current page's route and the
// layout's own guard, and it stays as a form's redirect moves the page.
func TestLiveLayoutInAnApp(t *testing.T) {
	client := staffApp(t)
	clerk := livetest.Visit(t, client.ActingAs(&staff{ID: "1"}).Client, "/home")
	clerk.Layout().Find("#menu").Click().AssertStatus(403)
	clerk.Find("#add").Click().AssertOK().AssertSee(">1</button>")
	if livetest.State[*StaffLayout](clerk.Layout()).MenuOpen.Get() {
		t.Fatal("the guard let the event through")
	}

	page := livetest.Visit(t, client.ActingAs(&staff{ID: "2", Perms: []string{"staff.menu"}}).Client, "/home")
	page.Layout().AssertSee(">shut</button>").AssertDontSee(`id="add"`).
		Find("#menu").Click().AssertSee(">open</button>").AssertSee("<i>home</i>").AssertSee("<title>Home</title>")
	page.AssertDontSee(`id="menu"`)

	page.Find("form").Submit().AssertRedirect("/orders").AssertSee("Saved.")
	page.Layout().AssertSee(">open</button>").AssertSee("<b>/orders</b>").AssertSee("<title>Orders</title>").
		Find("#menu").Click().AssertSee(">shut</button>").AssertSee("<i>orders</i>")
}

// The same browser, signed in as someone else, gets a new layout: a
// session is its owner's.
func TestLiveLayoutIsItsOwners(t *testing.T) {
	client := staffApp(t).ActingAs(&staff{ID: "2", Perms: []string{"staff.menu"}}).Client
	first := livetest.Visit(t, client, "/home")
	first.Layout().Find("#menu").Click().AssertSee(">open</button>")
	sid := regexp.MustCompile(`data-lv-session="([^"]+)"`).FindStringSubmatch(first.Response.Body)[1]
	type reply struct {
		Root, Text string
		Patch      any
	}
	navigate := func() (nav reply) {
		t.Helper()
		r := httptest.NewRequest("GET", "/orders", nil)
		r.Header.Set("X-Live-Navigate", "1")
		r.Header.Set("X-Live-Session", sid)
		res := client.Do(r)
		if err := json.Unmarshal([]byte(res.Body), &nav); err != nil {
			t.Fatal(err, res.Body)
		}
		return nav
	}
	if nav := navigate(); nav.Patch == nil || !strings.Contains(nav.Text, ">open</button>") {
		t.Fatalf("its owner's navigate: %+v", nav)
	}
	client.Get("/sign-in/3").AssertNoContent()
	if nav := navigate(); nav.Patch != nil || nav.Root == "" || strings.Contains(nav.Root, sid) || !strings.Contains(nav.Text, ">shut</button>") {
		t.Fatalf("someone else's navigate reached the session: %+v", nav)
	}
}
