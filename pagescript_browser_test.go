package live

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"testing"
	"testing/fstest"
	"time"
)

type browserPage struct {
	Notice string
	Rows   []Order
	Saved  int
}

func (p *browserPage) Template() string { return "browser" }
func (p *browserPage) Save(ctx context.Context, n int) error {
	p.Saved = n
	if Ref[bool](ctx, "open") {
		p.Notice = "saved while open"
	}
	SetRef(ctx, "count", 100)
	return nil
}

// Place takes a form's fields from a script's await Place(e).
func (p *browserPage) Place(ctx context.Context, f struct{ Product string }) error {
	if f.Product == "" {
		return &InvalidError{Fields: map[string][]string{"Product": {"Name a product."}}}
	}
	p.Notice = "placed " + f.Product
	return nil
}

type BrowserDialog struct {
	Component
	Open     State[bool] `live:",show"`
	Children Node
}

var _ = Register[BrowserDialog]()

// chromePath is a Chrome or Chromium to drive headless, or "".
func chromePath() string {
	for _, p := range []string{"/Applications/Google Chrome.app/Contents/MacOS/Google Chrome", "/Applications/Chromium.app/Contents/MacOS/Chromium"} {
		if _, err := os.Stat(p); err == nil {
			return p
		}
	}
	for _, n := range []string{"google-chrome", "google-chrome-stable", "chromium", "chromium-browser"} {
		if p, err := exec.LookPath(n); err == nil {
			return p
		}
	}
	return ""
}

// A page script in a real browser (#147): the first paint from the
// refs' initial values, bindings that change at once, the mirror the
// server draws from, a call of a Go method that reads and sets refs, a
// :for and a component's State prop that follow a ref. Skipped without
// Chrome.
func TestPageScriptInABrowser(t *testing.T) {
	chrome := chromePath()
	if chrome == "" {
		t.Skip("no Chrome or Chromium")
	}
	fsys := fstest.MapFS{
		"components/browser_dialog.html": {Data: []byte(`<div class="dlg"><button class="close">x</button>{{ .Children }}</div>
<script setup>el.querySelector(".close").addEventListener("click", () => set("open", false))</script>`)},
		"browser.html": {Data: []byte(`<script setup>
  import BrowserDialog from "./components/browser_dialog"
  const dlg = ref(false)
  const open = ref(false)
  const count = ref(2)
  const name = ref("")
  const items = ref([])
  const title = computed(() => open.value ? "Close" : "Open")
  function add() { items.value.push(count.value) }
  async function save() { const err = await Save(count.value); window.__saveErr = err }
  async function place(ctx) {
    window.__ctx = ctx.event.type + ":" + ctx.form.id + ":" + ctx.el.id + ":" + JSON.stringify(ctx.fields)
    const r = await Place(ctx)
    window.__placed = r ? Object.keys(r.errors).join(",") : "ok"
  }
  function typed(ctx) { window.__typed = ctx.value + ":" + ctx.form.id }
</script>
<main>
  <p id="t">{{ title }}|{{ count + 1 }}|{{ Notice }}|{{ Saved }}</p>
  <button id="toggle" @click="open = !open">t</button>
  <button id="inc" @click="count++">+</button>
  <button id="add" @click="add">add</button>
  <button id="save" @click="save">save</button>
  <div id="a" :if="open" :class="{ on: open }" class="box">open</div>
  <div id="b" :else>closed</div>
  <input id="name" v-model="name" :title="name">
  <p id="items">{{ len(items) }}</p>
  <span id="echo">{{ name }}</span>
  <ul id="list"><li :for="_, x := range items">{{ x }}</li></ul>
  <button id="openDlg" @click="dlg = true">open</button>
  <b id="dlgState">{{ dlg }}</b>
  <BrowserDialog :open="dlg">inside</BrowserDialog>
  <form id="order" @submit="place"><input id="product" name="Product" @input="typed"><button>place</button></form>
</main>
<script inline>
(async () => {
  const sleep = (ms) => new Promise((r) => setTimeout(r, ms));
  const out = [];
  const q = (s) => document.querySelector(s);
  for (let i = 0; i < 50 && !document.querySelector("[data-lv-root].lv-connected"); i++) await sleep(100);
  await sleep(300);
  out.push("first:" + q("#t").textContent + ":" + q("#a").hidden + ":" + q("#b").hidden);
  q("#toggle").click();
  out.push("toggled:" + q("#t").textContent + ":" + q("#a").hidden + ":" + q("#b").hidden + ":" + q("#a").className);
  q("#inc").click();
  out.push("inc:" + q("#t").textContent);
  const inp = q("#name");
  inp.value = "Ada";
  inp.dispatchEvent(new Event("input", { bubbles: true }));
  out.push("model:" + q("#echo").textContent + ":" + inp.title);
  await sleep(600); // the mirror, and the server's redraw of what reads it
  q("#add").click();
  await sleep(600);
  out.push("items:" + q("#items").textContent);
  out.push("after-sync:" + q("#t").textContent + ":" + q("#a").hidden + ":" + q("#echo").textContent);
  q("#save").click();
  await sleep(800);
  out.push("saved:" + q("#t").textContent + ":err=" + window.__saveErr);
  out.push("list:" + [...document.querySelectorAll("#list li")].map((li) => li.textContent).join(","));
  out.push("dialog-before:" + !!q(".dlg") + ":" + q("#dlgState").textContent);
  q("#openDlg").click();
  await sleep(800);
  out.push("dialog-open:" + !!q(".dlg") + ":" + q("#dlgState").textContent);
  q(".dlg .close") && q(".dlg .close").click();
  await sleep(800);
  out.push("dialog-closed:" + !!q(".dlg") + ":" + q("#dlgState").textContent);
  q("#order").requestSubmit();
  await sleep(800);
  out.push("place-empty:" + window.__placed + ":" + q("#product").getAttribute("aria-invalid"));
  q("#product").value = "Lamp";
  q("#product").dispatchEvent(new Event("input", { bubbles: true }));
  out.push("ctx-input:" + window.__typed);
  q("#order").requestSubmit();
  await sleep(800);
  out.push("ctx-submit:" + window.__ctx);
  out.push("placed:" + window.__placed + ":" + q("#t").textContent + ":" + q("#product").getAttribute("aria-invalid"));
  const pre = document.createElement("pre");
  pre.id = "result";
  pre.textContent = out.join("\n");
  document.body.append(pre);
})();
</script>`)},
	}
	e, err := New(Config{Templates: fsys})
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	mux.Handle("/", e.Page(func() any { return &browserPage{} }))
	mux.Handle("/_live/", e.Runtime())
	srv := httptest.NewServer(mux)
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, chrome, "--headless=new", "--disable-gpu", "--no-sandbox", "--virtual-time-budget=8000", "--dump-dom", srv.URL).CombinedOutput()
	if err != nil {
		t.Fatalf("chrome: %v\n%s", err, out)
	}
	m := regexp.MustCompile(`(?s)<pre id="result">(.*?)</pre>`).FindStringSubmatch(string(out))
	if m == nil {
		t.Fatalf("no result:\n%s", out)
	}
	got := strings.TrimSpace(strings.ReplaceAll(m[1], "&amp;", "&"))
	want := strings.Join([]string{
		"first:Open|3||0:true:false",                  // the server's first paint
		"toggled:Close|3||0:false:true:box on",        // text, :if/:else and :class at once
		"inc:Close|4||0",                              // count++
		"model:Ada:Ada",                               // v-model, and :title bound to it
		"items:1",                                     // len(items): the server's, from the mirror
		"after-sync:Close|4||0:false:Ada",             // the redraw set nothing back
		"saved:Close|101|saved while open|3:err=null", // Save read open, set count
		"list:3", // :for over a ref
		"dialog-before:false:false",
		"dialog-open:true:true",                            // a ref for a show State
		"dialog-closed:false:false",                        // the component's set wrote the ref
		"place-empty:Product:true",                         // @submit="place" → await Place(ctx): the form's fields, its errors on the inputs
		"ctx-input:Lamp:order",                             // ctx.value, ctx.form
		`ctx-submit:submit:order:order:{"Product":"Lamp"}`, // ctx.event, ctx.el, ctx.fields
		"placed:ok:Close|101|placed Lamp|3:null",           // and a valid one runs
	}, "\n")
	if got != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}
}
