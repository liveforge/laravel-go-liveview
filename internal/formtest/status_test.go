package formtest

import (
	"testing"
	"testing/fstest"

	"go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/laraveltest"
	"go.laravel.com/routing"
	"go.laravel.com/web"

	live "github.com/liveforge/laravel-go-liveview"
	livelaravel "github.com/liveforge/laravel-go-liveview/laravel"
)

type StatusLayout struct {
	live.Layout
	Title    string
	Children live.Node
}

var _ = live.Register[StatusLayout]()

type Status struct {
	live.LiveComponent
	Draw    bool
	Deleted int
}

func (*Status) Layout() string { return "StatusLayout" }
func (s *Status) Save(r *web.Request) *web.Response {
	return web.Back().With("status", "Saved.")
}
func (s *Status) Show()              { s.Draw = true }
func (s *Status) Delete(n int) error { s.Deleted += n; return nil }
func (s *Status) Leave(r *web.Request) *web.Response {
	return web.Redirect("/other").With("status", "Left.")
}

type StatusOther struct{ live.LiveComponent }

func (*StatusOther) Layout() string { return "StatusLayout" }
func (*StatusOther) Ping()          {}

// What web.Back() flashes shows without a line in the page: in the
// layout's Toaster, unless the page draws it, also after a move to another
// page. A confirm asks before its event.
func TestStatusAndConfirm(t *testing.T) {
	chrome := findChrome(t)
	said := make(chan string, 4)
	app, err := laravel.New(laravel.Options{
		Config: laraveltest.Config(), Env: config.NewEnv(nil), Packages: []laravel.Package{livelaravel.New(livelaravel.Config{Transport: "http", Templates: fstest.MapFS{
			"components/status_layout.html": {Data: []byte("<script setup>import { Toaster } from \"live/ui\"</script>\n<!doctype html><html><head><title>x</title></head><body>{{ Children }}<Toaster :flash='session(\"status\")' /></body></html>")},
			"status_other.html":             {Data: []byte(`<main id="other"><button @click="Ping">x</button></main>`)},
			"status.html": {Data: []byte(`<main><button id="save" @click="Save">s</button><button id="show" @click="Show">d</button><button id="leave" @click="Leave">l</button>
<button id="delete" @click="Delete(1)" confirm="Delete it?" confirm-label="Yes" confirm-tone="danger">x</button><i id="n">{{ Deleted }}</i>
{{ if Draw }}<p id="drawn">{{ session("status") }}</p>{{ end }}
<script inline>
window.addEventListener("load", async () => {
  const q = (s) => document.querySelector(s);
  const say = (m) => fetch("/say?m=" + encodeURIComponent(m));
  const tick = (ms) => new Promise((r) => setTimeout(r, ms));
  const wait = async (what, f) => { for (let n = 0; n < 500; n++) { if (f()) return; await tick(10); } throw Error("no " + what); };
  const toasts = () => [...document.querySelectorAll(".lu-toast-title,.lv-toast span")].map((e) => e.textContent).join();
  try {
    await wait("connection", () => q(".lv-connected") && window.LiveUI);
    q("#save").click();
    await wait("toast", () => toasts() === "Saved.");
    if (!q(".lu-toast")) throw Error("not the Toaster's");
    q("#show").click();
    await wait("the line", () => q("#drawn"));
    q("#save").click();
    await wait("the page's own status", () => q("#drawn").textContent === "Saved.");
    await tick(200);
    if (toasts() !== "Saved.") throw Error("said twice: " + toasts());
    q("#show").click();
    await wait("it to go with the next event", () => q("#drawn").textContent === "");
    q("#delete").click();
    await wait("the question", () => q("dialog.lv-confirm p")?.textContent === "Delete it?" && q(".lv-confirm-danger")?.textContent === "Yes");
    q(".lv-confirm button").click();
    await tick(200);
    if (q("#n").textContent !== "0") throw Error("deleted without a yes");
    q("#delete").click();
    await wait("the question again", () => q(".lv-confirm-ok"));
    q(".lv-confirm-ok").click();
    await wait("the delete", () => q("#n").textContent === "1");
    q("#leave").click();
    await wait("the other page", () => q("#other"));
    await wait("its status", () => toasts().endsWith("Left."));
    say("passed");
  } catch (e) { say("failed: " + e.message + " | " + toasts()); }
});
</script></main>`)},
		}})},
		Routes: laravel.Routes{Web: func(route *routing.Router, _ *config.Config) {
			route.Get("/", livelaravel.Page(&Status{}))
			route.Get("/other", livelaravel.Page(&StatusOther{}))
			route.Get("/say", func(r *web.Request) *web.Response { said <- r.URL.Query().Get("m"); return web.NoContent() })
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	inChrome(t, chrome, app, said)
}
