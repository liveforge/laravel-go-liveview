package formtest

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"testing/fstest"
	"time"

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

// QuickForm has no hook, so the browser shows it before the server does.
type QuickForm struct {
	live.Component
	ID     int64
	Name   string
	Active bool
}

func (f *QuickForm) Rules() validation.Rules {
	return validation.For(f, rule.Field(&f.Name, rule.Required).Label("Name"))
}

func (f *QuickForm) Save(r *web.Request) *web.Response {
	saved = append(saved, level{ID: f.ID, Name: f.Name, Active: f.Active})
	return web.Back()
}

// SlowPart loads as it mounts: only the server draws it.
type SlowPart struct {
	live.Component
	Loaded string `live:"-"`
}

var mounts int

func (p *SlowPart) Mount(ctx context.Context) { mounts++; p.Loaded = "loaded" }
func (p *SlowPart) Click()                    {}

var _, _ = live.Register[QuickForm](), live.Register[SlowPart]()

type Quick struct{ live.Component }

func (*Quick) Loads(r *web.Request) (string, error) { mounts += 100; return "x", nil }

const quick = `<script setup>
import QuickForm from "./components/quick_form"
import SlowPart from "./components/slow_part"
import { Dialog } from "live/ui"
const open = ref(false)
const editing = ref({ id: 0, name: "", active: false })
const edit = (id, name, active) => { open.value = true; editing.value = { id, name, active } }
const slow = ref(false)
const loading = ref(false)
</script>
<main><button id="edit" @click='edit(7, "Seven", true)'>Edit</button><button id="slow" @click="slow = true">Slow</button>
<Dialog :open="open" close-on-save><slot:title>{{ editing.id ? "Edit" : "Add" }} it</slot:title><QuickForm v-bind="editing" />
<slot:footer><button type="submit" form="quick" id="save">Save</button></slot:footer></Dialog>
<Dialog :open="slow"><slot:title>Slow</slot:title><SlowPart /></Dialog>
<Dialog :open="loading"><slot:title>{{ Loads }}</slot:title>y</Dialog>
SCRIPT</main>`

func quickApp(t *testing.T, script string, said chan string) *laravel.App {
	t.Helper()
	files := fstest.MapFS{
		"quick.html":                 {Data: []byte(strings.Replace(quick, "SCRIPT", script, 1))},
		"components/quick_form.html": {Data: []byte(`<script setup>import { Input, Checkbox } from "live/ui"</script><form id="quick" @submit="Save"><Input v-model="Name" label="Name" /><Checkbox name="active" label="Active" :checked="Active" /><i>{{ ID }}</i></form>`)},
		"components/slow_part.html":  {Data: []byte(`<p class="slow"><b @click="Click">{{ Loaded }}</b></p>`)},
	}
	app, err := laravel.New(laravel.Options{
		Config: laraveltest.Config(), Env: config.NewEnv(nil), Packages: []laravel.Package{livelaravel.New(livelaravel.Config{Templates: files, Transport: "http"})},
		Routes: laravel.Routes{Web: func(route *routing.Router, _ *config.Config) {
			route.Get("/", livelaravel.Page(&Quick{}))
			route.Get("/say", func(r *web.Request) *web.Response { said <- r.URL.Query().Get("m"); return web.NoContent() })
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { app.Close() })
	return app
}

// A dialog's ref opens it in the browser at once, before the server has
// answered: with its title, and its form filled from the ref. What the user
// does in it meanwhile is kept, and sent once the server has drawn it.
func TestDialogsOpenBeforeTheServerAnswers(t *testing.T) {
	chrome := findChrome(t)
	saved, mounts = nil, 0
	said := make(chan string, 4)
	app := quickApp(t, `<script inline>
window.addEventListener("load", async () => {
  const q = (s) => document.querySelector(s);
  const say = (m) => fetch("/say?m=" + encodeURIComponent(m));
  const tick = (ms) => new Promise((r) => setTimeout(r, ms));
  const wait = async (what, f) => { for (let n = 0; n < 500; n++) { if (f()) return; await tick(10); } throw Error("no " + what); };
  const soon = async (what, f) => { const t = performance.now(); await wait(what, f); const d = performance.now() - t; if (d > 250) throw Error(what + " took " + Math.round(d) + " ms"); };
  try {
    await wait("connection", () => q(".lv-connected")?.lvPage?.ready);
    await tick(300); // the dialog's script
    q("#edit").click();
    await soon("the dialog", () => q("dialog[open] #quick"));
    if (q(".lu-dialog-title").textContent !== "Edit it") throw Error("title " + q(".lu-dialog-title").textContent);
    if (q("#quick [name=name]").value !== "Seven" || !q("#quick [name=active]").checked) throw Error("the form isn't filled");
    if (!q("[data-lv-early]")) throw Error("the server drew it already");
    const dialog = q("dialog"), name = q("#quick [name=name]");
    name.value = "Seven!";
    q("#quick [name=active]").focus();
    q("#save").click(); // before the server has it
    await wait("the server's dialog", () => !q("[data-lv-early]"));
    if (q("dialog") && (q("dialog") !== dialog || q("#quick [name=name]") !== name || name.value !== "Seven!")) throw Error("it was drawn anew: " + name.value);
    await wait("the dialog closed after saving", () => !q("dialog"));

    q("#edit").click(); // closed before the server hears that it opened
    await soon("the dialog again", () => q("dialog[open] #quick"));
    if (q("#quick [name=name]").value !== "Seven") throw Error("the last one's text is in it");
    q(".lu-dialog-close").click();
    await soon("the dialog closed", () => !q("dialog[open]"));
    for (let i = 0; i < 150; i++) { await tick(10); if (q("dialog[open]")) throw Error("it opened again by itself"); }
    if (q("dialog")) throw Error("a closed dialog is left");

    q("#slow").click();
    await soon("the slow dialog's frame", () => q("dialog[open] .lu-dialog-title")?.textContent === "Slow");
    if (q(".slow")) throw Error("what the server alone draws is there");
    await wait("its part", () => q(".slow")?.textContent === "loaded" && q("dialog[open]"));
    if (q(".lv-toast,.lv-error-page")) throw Error("an error showed: " + q(".lv-toast,.lv-error-page").textContent);
    say("passed");
  } catch (e) { say("failed: " + e.message + " " + q("main").innerHTML.slice(0, 900)); }
});
</script>`, said)
	inChrome(t, chrome, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			time.Sleep(400 * time.Millisecond)
		}
		app.ServeHTTP(w, r)
	}), said)
	if len(saved) != 1 || saved[0] != (level{ID: 7, Name: "Seven!", Active: true}) {
		t.Errorf("saved %+v", saved)
	}
	if mounts != 1 {
		t.Errorf("drawing dialogs ahead mounted or loaded something: %d", mounts)
	}
}

// A test sees a closed dialog as closed, and nothing in it runs until it
// opens.
func TestAClosedDialogIsntOnThePage(t *testing.T) {
	saved, mounts = nil, 0
	page := livetest.Visit(t, webtest.New(t, quickApp(t, "", make(chan string, 1))), "/").AssertDontSee("lu-dialog").AssertDontSee(`id="quick"`)
	if mounts != 0 {
		t.Errorf("a closed dialog ran something: %d", mounts)
	}
	page.SetRef("slow", true).AssertSee("loaded").AssertSee("lu-dialog-title").SetRef("slow", false).AssertDontSee("lu-dialog-title")
}
