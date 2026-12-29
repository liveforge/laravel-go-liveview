package ui_test

import (
	"testing"
	"testing/fstest"

	live "github.com/liveforge/laravel-go-liveview"
)

type mountingPage struct{ Count int }

func (*mountingPage) Template() string { return "mounting" }
func (p *mountingPage) Add() error     { p.Count++; return nil }

type nextPage struct{}

func (*nextPage) Template() string { return "next_page" }

// What a page script's onMount returns runs when the page goes, not at the
// first update.
func TestPageOnMountCleansUpWhenThePageGoes(t *testing.T) {
	chrome := chromeOrSkip(t)
	e, err := live.New(live.Config{Templates: fstest.MapFS{
		"next_page.html": {Data: []byte(`<h1 id="next">next</h1><button @click="Look">x</button>`)},
		"mounting.html": {Data: []byte(`<script setup>
  const shown = ref("a")
  onMount(() => { window.cleaned = 0; return () => { window.cleaned++ } })
</script>
<b id="n">{{ Count }}</b><i>{{ shown }}</i><button id="add" @click="Add">add</button><button @click='shown = "b"' id="show">b</button>
<script inline>
window.addEventListener("load", async () => {
  const q = (s) => document.querySelector(s);
  const say = (m) => fetch("/say?m=" + encodeURIComponent(m));
  const wait = async (what, f) => {
    for (let n = 0; n < 500; n++) { if (f()) return; await new Promise((r) => setTimeout(r, 10)); }
    throw Error("no " + what);
  };
  try {
    await wait("page script", () => q(".lv-connected")?.lvPage?.ready);
    q("#add").click();
    await wait("update", () => q("#n").textContent === "1");
    q("#show").click();
    q("#add").click();
    await wait("second update", () => q("#n").textContent === "2");
    if (window.cleaned) throw Error("cleaned up while the page is shown");
    Live.navigate("/next");
    await wait("next page", () => q("#next"));
    await wait("clean-up", () => window.cleaned === 1);
    say("passed");
  } catch (e) { say("failed: " + e.message); }
});
</script>`)},
	}})
	if err != nil {
		t.Fatal(err)
	}
	if said := browse(t, chrome, e, map[string]func() any{"/": live.Proto(&mountingPage{}), "/next": live.Proto(&nextPage{})}); said != "passed" {
		t.Fatal(said)
	}
}

func (*nextPage) Look() error { return nil }
