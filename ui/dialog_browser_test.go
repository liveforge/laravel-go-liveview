package ui_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	live "github.com/liveforge/laravel-go-liveview"
	_ "github.com/liveforge/laravel-go-liveview/ui"
)

type levelsPage struct{ Closed int }

func (*levelsPage) Template() string { return "levels_modal" }

func (p *levelsPage) Save(ctx context.Context, f struct{ Name string }) error {
	return live.Invalid("name", "The name field is required.")
}
func (p *levelsPage) Discard(ctx context.Context) error { p.Closed++; return nil }

// A dialog a page script's ref opens closes once: what closing sends the
// server, such as dropping a failed save's errors, is answered while the
// dialog is still open there, and that answer doesn't show it again. It
// opens clean each time.
func TestModalClosesOnceInBrowser(t *testing.T) {
	chrome := chromeOrSkip(t)
	const page = `<script setup>
  import { Button, Input, Dialog } from "live/ui"
  const open = ref(false);
</script>
<Button @click="open = true" data-add>Add</Button><b id="closed">{{ Closed }}</b>
<Dialog :open="open" ON-CLOSE>
  <slot:title>Add</slot:title>
  <form id="level-form" @submit="Save" novalidate><input type="hidden" name="id" value="7"><Input name="name" label="Name" required /></form>
  <slot:footer><Button type="submit" form="level-form">Save</Button></slot:footer>
</Dialog>
<script inline>
window.addEventListener("load", async () => {
  const q = (s) => document.querySelector(s);
  const say = (m) => fetch("/say?m=" + encodeURIComponent(m));
  const sleep = (ms) => new Promise((r) => setTimeout(r, ms));
  const wait = async (what, f) => {
    for (let n = 0; n < 500; n++) { if (f()) return; await sleep(10); }
    throw Error("no " + what);
  };
  let shown = 0;
  const showModal = HTMLDialogElement.prototype.showModal;
  HTMLDialogElement.prototype.showModal = function () { shown++; return showModal.call(this); };
  const errors = () => [...document.querySelectorAll("#level-form [role=alert]")].filter((n) => !n.hidden && n.textContent.trim()).length;
  try {
    await wait("page script", () => q(".lv-connected")?.lvPage?.ready);
    for (let round = 1; round <= 3; round++) {
      q("[data-add]").click();
      await wait("open dialog in round " + round, () => q("dialog[open] #level-form"));
      if (errors() || q("#level-form [aria-invalid=true]")) throw Error("errors on opening, round " + round);
      q("button[form=level-form]").click();
      const form = q("#level-form");
      form.elements.name.value = " ";
      await wait("error", () => errors() === 1);
      await sleep(100);
      // A field named id doesn't make it another form at each patch.
      if (q("#level-form") !== form || errors() !== 1) throw Error("the failed form was replaced");
      q("dialog[open] .lu-dialog-close").click();
      await wait("closed dialog", () => !q("dialog"));
      await sleep(100);
      if (shown !== round) throw Error("shown " + shown + " times in " + round + " rounds");
    }
    say("passed " + q("#closed").textContent);
  } catch (e) { say("failed: " + e.message); }
});
</script>`
	for name, on := range map[string]string{"ref": "", "ref with @close": `@close="Discard"`, "script submit": ""} {
		t.Run(name, func(t *testing.T) {
			src := strings.Replace(page, "ON-CLOSE", on, 1)
			if name == "script submit" {
				src = strings.Replace(src, `@submit="Save"`, `@submit="save"`, 1)
				src = strings.Replace(src, "ref(false);", "ref(false);\n  const save = async (ctx) => { if (!(await Save(ctx))) open.value = false; };", 1)
			}
			e, err := live.New(live.Config{Templates: fstest.MapFS{"levels_modal.html": {Data: []byte(src)}}})
			if err != nil {
				t.Fatal(err)
			}
			said := browse(t, chrome, e, map[string]func() any{"/": live.Proto(&levelsPage{})})
			want := "passed 0"
			if on != "" {
				want = "passed 3"
			}
			if said != want {
				t.Fatal(said)
			}
		})
	}
}

// chromeOrSkip is where Chrome is.
func chromeOrSkip(t *testing.T) string {
	t.Helper()
	for _, p := range []string{"/Applications/Google Chrome.app/Contents/MacOS/Google Chrome", "google-chrome", "chromium", "chromium-browser"} {
		if at, err := exec.LookPath(p); err == nil {
			return at
		}
	}
	t.Skip("no Chrome or Chromium")
	return ""
}

// browse opens "/" in Chrome and returns what the page tells /say.
func browse(t *testing.T, chrome string, e *live.Engine, pages map[string]func() any) string {
	t.Helper()
	said := make(chan string, 4)
	mux := http.NewServeMux()
	mux.Handle("/_live/", e.Runtime())
	for path, page := range pages {
		if path == "/" {
			path = "/{$}"
		}
		mux.Handle("GET "+path, e.Page(page))
	}
	mux.HandleFunc("GET /say", func(w http.ResponseWriter, r *http.Request) { said <- r.FormValue("m") })
	srv := httptest.NewServer(mux)
	defer srv.Close()
	// Not t.TempDir, which fails the test when Chrome's helpers still
	// write there as they end.
	profile, err := os.MkdirTemp("", "live-dialog-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(profile)
	// Its socket stays open, so the page says when it's done.
	cmd := exec.Command(chrome, "--headless=new", "--disable-gpu", "--no-sandbox", "--no-first-run", "--user-data-dir="+profile, "--remote-debugging-port=0", srv.URL)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { cmd.Process.Kill(); cmd.Wait() }()
	select {
	case m := <-said:
		return m
	case <-time.After(40 * time.Second):
		return "the page said nothing"
	}
}
