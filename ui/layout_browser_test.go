package ui_test

import (
	"context"
	"testing"
	"testing/fstest"

	live "github.com/liveforge/laravel-go-liveview"
)

// StoreLayout is a live layout with the kit's components in it.
type StoreLayout struct {
	live.LiveComponent
	Searching live.State[bool]
	Found     string
	Log       int
}

func (l *StoreLayout) Search(context.Context) error  { l.Searching.Set(true); return nil }
func (l *StoreLayout) Refresh(context.Context) error { l.Log++; return nil }
func (l *StoreLayout) Find(ctx context.Context, f struct{ Q string }) error {
	if f.Q == "" {
		return live.Invalid("q", "Type something.")
	}
	l.Found = f.Q
	l.Searching.Set(false)
	return nil
}

var _ = live.Register[StoreLayout]()

type storePage struct{ N int }

func (*storePage) Template() string            { return "store_page" }
func (p *storePage) Add(context.Context) error { p.N++; return nil }

type storeNext struct{ live.Component }

func (*storeNext) Template() string { return "store_next" }

// The kit's Dialog and DropdownMenu work around the page as in it: their
// scripts run, their States and events are the layout's, and the menu's
// survive a move to another page.
func TestKitInALiveLayout(t *testing.T) {
	chrome := chromeOrSkip(t)
	const use = `<script setup>import StoreLayout from "./store_layout"</script>`
	e, err := live.New(live.Config{Templates: fstest.MapFS{
		"store_layout.html": {Data: []byte(`<script setup>import { Button, Dialog, DropdownMenu, Input, MenuItem } from "live/ui"</script>
<!doctype html><html><head><title>Store</title></head><body>
<header><Button id="search" @click="Search">Search</Button><b id="found">{{ Found }}</b><i id="log">{{ Log }}</i>
<DropdownMenu label="More"><MenuItem @click="Refresh">Refresh</MenuItem></DropdownMenu></header>
<Dialog :open="Searching"><slot:title>Search</slot:title>
  <form id="find" @submit="Find" novalidate><Input name="q" label="Words" /></form>
  <slot:footer><Button type="submit" form="find">Go</Button></slot:footer></Dialog>
<main>{{ Children }}</main></body></html>`)},
		"store_next.html": {Data: []byte(use + `<StoreLayout><p id="next">next</p></StoreLayout>`)},
		"store_page.html": {Data: []byte(use + `<StoreLayout><button id="add" @click="Add">{{ N }}</button><input id="draft">
<script inline>
window.addEventListener("load", async () => {
  const q = (s) => document.querySelector(s);
  const say = (m) => fetch("/say?m=" + encodeURIComponent(m));
  const wait = async (what, f) => {
    for (let n = 0; n < 500; n++) { if (f()) return; await new Promise((r) => setTimeout(r, 10)); }
    throw Error("no " + what);
  };
  let shown = 0;
  const showModal = HTMLDialogElement.prototype.showModal;
  HTMLDialogElement.prototype.showModal = function () { shown++; return showModal.call(this); };
  const alerts = () => [...document.querySelectorAll("#find [role=alert]")].filter((n) => !n.hidden && n.textContent.trim()).length;
  try {
    await wait("connection", () => q(".lv-connected"));
    q("#draft").value = "typed";
    const main = q("main"), root = q("[data-lv-root]");
    for (let round = 1; round <= 2; round++) {
      q("#search").click();
      await wait("open dialog", () => q("dialog[open] #find"));
      if (alerts()) throw Error("errors on opening, round " + round);
      q("button[form=find]").click();
      await wait("error", () => alerts() === 1);
      q("dialog[open] .lu-dialog-close").click();
      await wait("closed dialog", () => !q("dialog"));
      if (shown !== round) throw Error("shown " + shown + " times in " + round + " rounds");
    }
    q("#search").click();
    await wait("open dialog", () => q("dialog[open] #find"));
    q("#find").elements.q.value = "tote";
    q("button[form=find]").click();
    await wait("result", () => q("#found").textContent === "tote" && !q("dialog"));
    q(".lu-menu-trigger").click();
    await wait("menu", () => q("[role=menuitem]"));
    q("[role=menuitem]").click();
    await wait("menu item", () => q("#log").textContent === "1");
    if (q("main") !== main || q("[data-lv-root]") !== root || !main.contains(root)) throw Error("the page was replaced");
    if (q("#draft").value !== "typed") throw Error("the page's text went");
    q("#add").click();
    await wait("page event", () => q("#add").textContent === "1");
    Live.navigate("/next");
    await wait("next page", () => q("#next"));
    if (q("#found").textContent !== "tote") throw Error("the layout started again");
    q("#search").click();
    await wait("dialog on the next page", () => q("dialog[open] #find"));
    say("passed");
  } catch (e) { say("failed: " + e.message); }
});
</script></StoreLayout>`)},
	}})
	if err != nil {
		t.Fatal(err)
	}
	if m := browse(t, chrome, e, map[string]func() any{"/": live.Proto(&storePage{}), "/next": live.Proto(&storeNext{})}); m != "passed" {
		t.Fatal(m)
	}
}
