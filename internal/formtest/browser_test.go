package formtest

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"testing"
	"testing/fstest"
	"time"

	"go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/laraveltest"
	"go.laravel.com/routing"
	"go.laravel.com/web"

	live "github.com/liveforge/laravel-go-liveview"
	livelaravel "github.com/liveforge/laravel-go-liveview/laravel"
	"github.com/liveforge/laravel-go-liveview/ui"
)

// Catalog is a page with no fields and no handlers: its rows load from
// the request, and its dialogs are the page script's.
type Catalog struct{ live.Component }

func (*Catalog) Levels(r *web.Request) (ui.Rows[level], error) {
	q := ui.QueryOf(r.URL.Query())
	from := min(q.Offset(), len(saved))
	return ui.Rows[level]{Items: saved[from:min(from+q.Limit(), len(saved))], Total: len(saved), Query: q}, nil
}

const catalog = `<script setup>
import LevelForm from "./components/level_form"
import { Dialog, DataTable } from "live/ui"
const open = ref(false)
const editing = ref({ id: 0, name: "", level: 0 })
const show = (l) => { editing.value = l; open.value = true }
const add = () => show({ id: 0, name: "", level: 0 })
const edit = (id, name, level) => show({ id, name, level })
</script>
<main><p id="status">{{ session("status") }}</p><button id="add" @click="add">Add</button>
<Dialog :open="open" close-on-save><slot:title>{{ editing.id ? "Edit" : "Add" }}</slot:title><LevelForm v-bind="editing" />
<slot:footer><button type="submit" form="form" id="save">Save</button></slot:footer></Dialog>
<DataTable :rows="Levels"><slot:column key="name" label="Name" v-slot="{ row }"><span class="row">{{ row.Name }}</span><button class="edit" @click="edit(row.ID, row.Name, row.Level)">e</button></slot:column></DataTable></main>
<script inline>
window.addEventListener("load", async () => {
  const q = (s) => document.querySelector(s);
  const all = (s) => [...document.querySelectorAll(s)].map((n) => n.textContent.trim());
  const say = (m) => fetch("/say?m=" + encodeURIComponent(m));
  const wait = async (what, f) => {
    for (let n = 0; n < 500; n++) { if (f()) return; await new Promise((r) => setTimeout(r, 10)); }
    throw Error("no " + what);
  };
  try {
    window.kept = true;
    // A Chrome just started may replace the entry a pushState adds.
    await wait("history", () => { history.pushState(history.state, "", location.href); return history.length > 1; });
    await wait("connection", () => q(".lv-connected")?.lvPage?.ready);
    q('[aria-label="Next page"]').click();
    await wait("page 2", () => location.search === "?page=2" && all(".row")[0] === "Level 11");
    if (q(".lv-toast,.lv-error-page")) throw Error("paging showed an error");
    history.back();
    await wait("page 1 after Back", () => location.search === "" && all(".row")[0] === "Level 01");

    q("#add").click();
    await wait("the dialog", () => q("dialog[open] #form"));
    q("#save").click();
    await wait("the errors", () => all("#form [role=alert]").filter(Boolean).length === 2);
    q("#form [name=name]").value = "Diploma";
    q("#form [name=level]").value = "4";
    q("#save").click();
    await wait("the dialog closed after saving", () => !q("dialog"));
    await wait("the message", () => all("#status")[0] === "Saved Diploma");

    q("#add").click();
    await wait("the dialog again", () => q("dialog[open] #form"));
    if (q("#form [name=name]").value || q("#form [name=level]").value !== "0") throw Error("a new form isn't its fields' zero values");
    q(".lu-dialog-close").click();
    await wait("the dialog closed", () => !q("dialog"));

    q(".edit").click();
    await wait("the row in the form", () => q("#form [name=name]")?.value === "Level 01" && q("#form [name=level]").value === "1");
    q("#form [name=level]").value = "9";
    q("#save").click();
    await wait("the dialog closed after editing", () => !q("dialog"));
    if (!window.kept) throw Error("the page was loaded again");
    if (q(".lv-toast,.lv-error-page")) throw Error("an error showed: " + q(".lv-toast,.lv-error-page").textContent);
    say("passed");
  } catch (e) { say("failed: " + e.message + " at " + location.search + " " + q("main").innerText.slice(0, 300)); }
});
</script>`

func findChrome(t *testing.T) string {
	t.Helper()
	for _, p := range []string{"/Applications/Google Chrome.app/Contents/MacOS/Google Chrome", "google-chrome", "chromium", "chromium-browser"} {
		if at, err := exec.LookPath(p); err == nil {
			return at
		}
	}
	t.Skip("no Chrome or Chromium")
	return ""
}

// inChrome opens the app's page, which says how it went.
func inChrome(t *testing.T, chrome string, h http.Handler, said <-chan string) {
	t.Helper()
	srv := httptest.NewServer(h)
	defer srv.Close()
	profile, err := os.MkdirTemp("", "live-form-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(profile)
	cmd := exec.Command(chrome, "--headless=new", "--disable-gpu", "--no-sandbox", "--no-first-run", "--user-data-dir="+profile, "--remote-debugging-port=0", srv.URL)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { cmd.Process.Kill(); cmd.Wait() }()
	select {
	case m := <-said:
		if m != "passed" {
			t.Fatal(m)
		}
	case <-time.After(40 * time.Second):
		t.Fatal("the page said nothing")
	}
}

func TestAPageOfFormsInTheBrowser(t *testing.T) {
	chrome := findChrome(t)
	for _, transport := range []string{"websocket", "http"} {
		t.Run(transport, func(t *testing.T) {
			saved, locked = nil, false
			for i := 1; i <= 12; i++ {
				saved = append(saved, level{ID: int64(i), Name: fmt.Sprintf("Level %02d", i), Level: int64(i)})
			}
			said := make(chan string, 4)
			files := templates(map[string]string{"catalog.html": catalog}).(fstest.MapFS)
			lv := livelaravel.New(livelaravel.Config{Templates: files, Transport: transport})
			app, err := laravel.New(laravel.Options{
				Config: laraveltest.Config(), Env: config.NewEnv(nil), Packages: []laravel.Package{lv},
				Routes: laravel.Routes{Web: func(route *routing.Router, _ *config.Config) {
					route.Get("/", livelaravel.Page(&Catalog{})).Name("catalog.index")
					route.Get("/say", func(r *web.Request) *web.Response { said <- r.URL.Query().Get("m"); return web.NoContent() })
				}},
			})
			if err != nil {
				t.Fatal(err)
			}
			defer app.Close()
			inChrome(t, chrome, app, said)
			if last := saved[len(saved)-1]; last.ID != 1 || last.Level != 9 || last.Name != "Level 01" {
				t.Errorf("edited %+v", last)
			}
		})
	}
}
