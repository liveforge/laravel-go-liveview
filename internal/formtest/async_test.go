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
	"github.com/liveforge/laravel-go-liveview/ui"
)

// PlaceForm loads its record and the regions to choose from as it mounts.
type PlaceForm struct {
	live.Component
	ID      int64
	Name    string
	Note    string
	Region  int64
	Zone    string
	Regions []ui.Option `live:"-"`
}

var (
	placeWait time.Duration
	placeFail bool
)

func (f *PlaceForm) Mount(ctx context.Context) error {
	select {
	case <-time.After(placeWait):
	case <-ctx.Done():
		return ctx.Err()
	}
	if placeFail {
		placeFail = false
		return &live.PublicError{Msg: "The places are away."}
	}
	f.Regions = []ui.Option{{Value: "1", Label: "Arusha"}, {Value: "2", Label: "Dodoma"}, {Value: "3", Label: "Mbeya"}}
	if f.ID > 0 {
		f.Name, f.Note, f.Region, f.Zone = f.Name+" fresh", "loaded note", 2, "3"
	}
	return nil
}

func (f *PlaceForm) Rules() validation.Rules {
	return validation.For(f, rule.Field(&f.Name, rule.Required).Label("Name"))
}

type place struct {
	ID         int64
	Name, Note string
	Region     int64
	Zone       string
}

var places []place

func (f *PlaceForm) Save(r *web.Request) *web.Response {
	places = append(places, place{f.ID, f.Name, f.Note, f.Region, f.Zone})
	return web.Back()
}

var _ = live.Register[PlaceForm]()

type Places struct{ live.Component }

const placesPage = `<script setup>
import PlaceForm from "./components/place_form"
import { Dialog } from "live/ui"
const open = ref(false)
const editing = ref({ id: 0, name: "", note: "" })
const edit = (id, name) => { editing.value = { id, name, note: "row note" }; open.value = true }
</script>
<main><button id="one" @click='edit(1, "One")'>1</button><button id="two" @click='edit(2, "Two")'>2</button>
<Dialog :open="open" close-on-save><slot:title>Edit</slot:title><PlaceForm v-bind="editing" ASYNC />
<slot:footer><button type="submit" form="place" id="save">Save</button></slot:footer></Dialog>
SCRIPT</main>`

const placeForm = `<script setup>import { Input, Combobox } from "live/ui"</script><form id="place" @submit="Save"><p class="wait" :if="Loading">Loading</p>
<Input v-model="Name" label="Name" autofocus /><Input v-model="Note" label="Note" /><Combobox v-model="Region" label="Region" :options="Regions" />
<select name="zone"><option value="">None</option><option :for="_, o := range Regions" value="{{ o.Value }}" :selected="o.Value == Zone">{{ o.Label }}</option></select></form>`

func placesApp(t *testing.T, async, script, transport string, said chan string) *laravel.App {
	t.Helper()
	placeWait, placeFail, places = 0, false, nil
	files := fstest.MapFS{
		"places.html":                {Data: []byte(strings.NewReplacer("ASYNC", async, "SCRIPT", script).Replace(placesPage))},
		"components/place_form.html": {Data: []byte(placeForm)},
	}
	app, err := laravel.New(laravel.Options{
		Config: laraveltest.Config(), Env: config.NewEnv(nil), Packages: []laravel.Package{livelaravel.New(livelaravel.Config{Templates: files, Transport: transport})},
		Routes: laravel.Routes{Web: func(route *routing.Router, _ *config.Config) {
			route.Get("/", livelaravel.Page(&Places{}))
			route.Get("/fail", func(r *web.Request) *web.Response { placeFail = true; return web.NoContent() })
			route.Get("/say", func(r *web.Request) *web.Response { said <- r.URL.Query().Get("m"); return web.NoContent() })
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { app.Close() })
	return app
}

// A test waits for the load with Receive.
func TestAsyncFormInATest(t *testing.T) {
	app := placesApp(t, "async", "", "http", make(chan string, 1))
	placeWait = 50 * time.Millisecond
	page := livetest.Visit(t, webtest.New(t, app), "/")
	page.SetRef("editing", map[string]any{"id": 1, "name": "One", "note": "n"}).SetRef("open", true).
		AssertSee("Loading").Receive().AssertDontSee("Loading").AssertSee("One fresh").AssertSee("Dodoma")
}

func TestAsyncFormInTheBrowser(t *testing.T) {
	chrome := findChrome(t)
	for _, transport := range []string{"websocket", "http"} {
		t.Run(transport, func(t *testing.T) {
			said := make(chan string, 4)
			app := placesApp(t, "async", asyncScript, transport, said)
			placeWait = 700 * time.Millisecond
			inChrome(t, chrome, http.Handler(app), said)
			want := []place{{1, "One fresh", "typed", 2, "3"}, {2, "Mine", "loaded note", 3, "3"}}
			if len(places) != 2 || places[0] != want[0] || places[1] != want[1] {
				t.Errorf("saved %+v, want %+v", places, want)
			}
		})
	}
}

const asyncScript = `<script inline>
window.addEventListener("load", async () => {
  const q = (s) => document.querySelector(s);
  const say = (m) => fetch("/say?m=" + encodeURIComponent(m));
  const tick = (ms) => new Promise((r) => setTimeout(r, ms));
  const wait = async (what, f) => { for (let n = 0; n < 500; n++) { if (f()) return; await tick(10); } throw Error("no " + what); };
  const name = () => q("#place [name=name]"), note = () => q("#place [name=note]"), region = () => q("#place [name=region]"), zone = () => q("#place [name=zone]");
  const same = (what, got, want) => { if (got !== want) throw Error(what + ": " + JSON.stringify(got) + ", want " + JSON.stringify(want)); };
  try {
    await wait("connection", () => q(".lv-connected")?.lvPage?.ready);
    await tick(300);
    q("#one").click();
    await tick(60);
    same("the row's name at once", name()?.value, "One");
    same("the row's note at once", note().value, "row note");
    same("the Loading line", !!q(".wait"), true);
    name().focus();
    note().value = "typed";
    await wait("the loading form", () => q("[data-lv-loading]"));
    same("what was typed before the server drew it", note().value, "typed");
    q("#save").click(); q("#save").click();
    await tick(100);
    if (!q("dialog[open] [data-lv-loading]")) throw Error("it saved while loading");
    await wait("the save after loading", () => !q("dialog"));

    q("#two").click();
    await wait("the second form", () => q("[data-lv-loading]"));
    same("the second row", name().value + "|" + note().value, "Two|row note");
    await wait("the second loaded", () => q("#place") && !q("[data-lv-loading]") && !q("[data-lv-early]"));
    same("the fresh values", [name().value, note().value, region().value, zone().value].join("|"), "Two fresh|loaded note|2|3");
    same("the combobox", q("#place .lu-combobox-value").textContent, "Dodoma");
    q(".lu-dialog-close").click();
    await wait("the dialog closed", () => !q("dialog"));

    await fetch("/fail");
    q("#two").click();
    await wait("the third form", () => q("[data-lv-loading]"));
    name().focus(); name().value = "Mine";
    await wait("the error", () => q(".lv-load-error")?.textContent.includes("The places are away."));
    same("typed text after an error", name().value, "Mine");
    q("#save").click();
    await tick(150);
    if (!q("dialog[open]")) throw Error("it saved what didn't load");
    q(".lv-load-error button").click();
    await wait("the retry", () => !q(".lv-load-error") && q("[data-lv-loading]"));
    await wait("the third loaded", () => !q("[data-lv-loading]"));
    same("typed text after the retry", name().value + "|" + note().value, "Mine|loaded note");
    region().value = "3"; region().dispatchEvent(new Event("change", { bubbles: true }));
    q("#save").click();
    await wait("the dialog closed after saving", () => !q("dialog"));

    q("#one").click(); // closed while it loads
    await wait("the last form", () => q("[data-lv-loading]"));
    q(".lu-dialog-close").click();
    await tick(1000);
    if (q("dialog")) throw Error("a closed dialog came back");
    if (q(".lv-toast,.lv-error-page")) throw Error("an error showed: " + q(".lv-toast,.lv-error-page").textContent);
    say("passed");
  } catch (e) { say("failed: " + e.message + " " + q("main").innerHTML.slice(0, 1500)); }
});
</script>`
