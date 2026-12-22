package ui_test

import (
	"context"
	"testing"
	"testing/fstest"

	live "github.com/liveforge/laravel-go-liveview"
)

// ProductForm is a live component whose template's root is a <Dialog>.
type ProductForm struct {
	live.LiveComponent
	Open  live.State[bool]
	Name  string
	Saves int
}

func (f *ProductForm) Save(ctx context.Context, in struct{ Name string }) error {
	if len(in.Name) < 3 {
		return live.Invalid("name", "The name is too short.")
	}
	f.Saves++
	f.Open.Set(false)
	return live.Emit(ctx, "saved", in.Name)
}

var _ = live.Register[ProductForm]()

type productsPage struct{ Notice string }

func (*productsPage) Template() string { return "products_root" }
func (p *productsPage) Saved(ctx context.Context, name string) error {
	p.Notice += "[" + name + "]"
	return nil
}

// A component may be a Dialog: it opens, keeps a failed save's errors,
// closes on a save or by its ×, and what its caller puts on its tag is the
// <dialog>'s, at every draw.
func TestDialogAsRootInBrowser(t *testing.T) {
	chrome := chromeOrSkip(t)
	const page = `<script setup>
  import { Button } from "live/ui"
  import ProductForm from "./product_form"
  const open = ref(false);
</script>
<Button @click="open = true" data-add>Add</Button><b id="notice">{{ Notice }}</b>
<ProductForm :open="open" @saved="Saved" class="wide" size="lg" id="product-dialog" data-n="{{ Notice }}" />
<script inline>
window.addEventListener("load", async () => {
  const q = (s) => document.querySelector(s);
  const say = (m) => fetch("/say?m=" + encodeURIComponent(m));
  const sleep = (ms) => new Promise((r) => setTimeout(r, ms));
  const wait = async (what, f) => {
    for (let n = 0; n < 500; n++) { if (f()) return; await sleep(10); }
    throw Error("no " + what);
  };
  const errors = () => [...document.querySelectorAll("#product [role=alert]")].filter((n) => !n.hidden && n.textContent.trim()).length;
  const save = (name) => { q("#product").elements.name.value = name; q("button[form=product]").click(); };
  const check = (when, n) => {
    const d = q("dialog[open]");
    for (const c of ["lu-dialog", "lu-dialog-lg", "wide"]) if (!d.classList.contains(c)) throw Error(when + ": class is " + d.className);
    if (d.id !== "product-dialog" || d.dataset.n !== n) throw Error(when + ": lost its attributes");
    const w = d.parentElement;
    if (w.localName !== "lv-c" || getComputedStyle(w).display !== "contents" || w.className || w.id) throw Error(when + ": the wrapper is " + w.outerHTML.slice(0, 80));
  };
  try {
    await wait("page script", () => q(".lv-connected")?.lvPage?.ready);
    let notice = "";
    for (let round = 1; round <= 3; round++) {
      q("[data-add]").click();
      await wait("open dialog in round " + round, () => q("dialog[open] #product"));
      const dialog = q("dialog[open]");
      if (errors()) throw Error("errors on opening, round " + round);
      check("open", notice);
      save("ab");
      await wait("error", () => errors() === 1);
      check("failed save", notice);
      if (q("dialog[open]") !== dialog) throw Error("another dialog after a failed save");
      if (round === 2) q("dialog[open] .lu-dialog-close").click();
      else { save("Pen" + round); notice += "[Pen" + round + "]"; }
      await wait("closed dialog in round " + round, () => !q("dialog"));
      await wait("notice " + notice, () => q("#notice").textContent === notice);
    }
    say("passed");
  } catch (e) { say("failed: " + e.message); }
});
</script>`
	e, err := live.New(live.Config{Templates: fstest.MapFS{
		"products_root.html": {Data: []byte(page)},
		"product_form.html": {Data: []byte(`<script setup>import { Button, Input, Dialog } from "live/ui"</script>
<Dialog :open="Open">
  <slot:title>Add product</slot:title>
  <form id="product" @submit="Save" novalidate><Input name="name" label="Name" :value="Name" /></form>
  <slot:footer><Button type="submit" form="product">Save</Button></slot:footer>
</Dialog>`)},
	}})
	if err != nil {
		t.Fatal(err)
	}
	if said := browse(t, chrome, e, map[string]func() any{"/": live.Proto(&productsPage{})}); said != "passed" {
		t.Fatal(said)
	}
}
