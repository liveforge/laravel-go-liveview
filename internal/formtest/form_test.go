package formtest

import (
	"io/fs"
	"net/url"
	"strings"
	"testing"
	"testing/fstest"

	"go.laravel.com"
	"go.laravel.com/auth"
	"go.laravel.com/config"
	"go.laravel.com/laraveltest"
	"go.laravel.com/routing"
	"go.laravel.com/validation"
	"go.laravel.com/validation/rule"
	"go.laravel.com/web"

	live "github.com/liveforge/laravel-go-liveview"
	livelaravel "github.com/liveforge/laravel-go-liveview/laravel"
	"github.com/liveforge/laravel-go-liveview/laravel/livetest"
	_ "github.com/liveforge/laravel-go-liveview/ui"
)

type level struct {
	ID     int64
	Name   string
	Level  int64
	Active bool
	Note   string
}

var (
	saved  []level
	locked bool
)

type LevelForm struct {
	live.Component
	Request *web.Request
	ID      int64
	Name    string
	Level   int64
	Active  bool
	Note    string
	PIN     string
	Owner   string
	Mounts  int `live:"-"`
	Updates int `live:"-"`
}

func (f *LevelForm) Mount()  { f.Mounts++ }
func (f *LevelForm) Update() { f.Updates++ }

func (f *LevelForm) Authorize(r *web.Request) error {
	if locked {
		return auth.Deny("Locked.")
	}
	return nil
}

func (f *LevelForm) Rules() validation.Rules {
	return validation.For(f,
		rule.Field(&f.Name, rule.Bail, rule.Required, rule.Max(10)).Label("Name"),
		rule.Field(&f.Level, rule.Required, rule.Min(1)).Label("Level"),
	)
}

func (f *LevelForm) Save(r *web.Request) *web.Response {
	if f.Name == "taken" {
		return web.Invalid("name", "Taken.")
	}
	saved = append(saved, level{f.ID, f.Name, f.Level, f.Active, f.Note})
	return web.Back().With("status", "Saved "+f.Name)
}

var _ = live.Register[LevelForm]()

type Levels struct {
	live.Component
	Clicks int
	Rows   []level
}

func (p *Levels) HandleParams() { p.Rows = saved }
func (p *Levels) Click()        { p.Clicks++ }

func templates(change map[string]string) fs.FS {
	files := map[string]string{
		"levels.html": `<script setup>
import LevelForm from "./components/level_form"
import { Dialog } from "live/ui"
const open = ref(false)
const editing = ref({ id: 0, name: "", level: 0 })
const add = () => { open.value = true }
</script>
<main><p>{{ session("status") }}</p><i>{{ Clicks }}</i><button id="click" @click="Click">c</button><button @click="add">Add</button>
<Dialog :open="open" close-on-save><slot:title>Level</slot:title><LevelForm v-bind="editing" owner="page" /></Dialog>
<u :for="_, l := range Rows">{{ l.Name }}={{ l.Level }}</u></main>`,
		"components/level_form.html": `<script setup>import { Input, Checkbox } from "live/ui"</script>
<form id="form" @submit="Save">
<Input name="name" label="Name" value="{{old "name" .Name}}" /><Input v-model="Level" type="number" label="Level" /><Input v-model="PIN" type="password" />
<Checkbox v-model="Active" label="Active" /><textarea v-model="Note"></textarea>
<b>{{ Mounts }}/{{ Updates }} {{ Owner }}</b></form>`,
	}
	for k, v := range change {
		files[k] = v
	}
	out := fstest.MapFS{}
	for k, v := range files {
		out[k] = &fstest.MapFile{Data: []byte(v)}
	}
	return out
}

func visit(t *testing.T, change ...map[string]string) *livetest.Page {
	t.Helper()
	files := map[string]string{}
	for _, c := range change {
		files = c
	}
	saved, locked = nil, false
	lv := livelaravel.New(livelaravel.Config{Templates: templates(files)})
	client := laraveltest.New(t, laravel.Options{
		Config: laraveltest.Config(), Env: config.NewEnv(nil), Packages: []laravel.Package{lv},
		Routes: laravel.Routes{Web: func(route *routing.Router, _ *config.Config) { livelaravel.Live("/levels", &Levels{}) }},
	})
	return livetest.Visit(t, client.Client, "/levels")
}

func form(page *livetest.Page) *LevelForm {
	return livetest.State[*LevelForm](page.Find("#form").Component())
}

func TestAComponentIsItsForm(t *testing.T) {
	page := visit(t).SetRef("open", true)
	page.Find("#form").Submit().AssertSee("The Name field is required.").AssertSee("The Level field must be at least 1.").AssertSee("lu-dialog")
	page.Find(`input[name="name"]`).Fill("Diploma")
	page.Find(`input[name="level"]`).Fill("4")
	page.Find("#form").Submit().AssertOK().AssertSee("Saved Diploma").AssertSee("<u>Diploma=4</u>").AssertDontSee("lu-dialog ")
	if page.Ref("open") != false {
		t.Errorf("the page's ref is %v after saving", page.Ref("open"))
	}
	if len(saved) != 1 || saved[0].ID != 0 {
		t.Fatalf("saved %+v", saved)
	}
}

func TestItsInputsShowItsFields(t *testing.T) {
	page := visit(t)
	page.SetRef("editing", map[string]any{"id": 7, "name": "Degree", "level": 5, "active": true, "note": "a <b>", "pin": "1234"}).SetRef("open", true)
	page.AssertSee(`value="Degree"`).AssertSee(`value="5"`).AssertSee("a &lt;b&gt;</textarea>").AssertDontSee(`value="1234"`).AssertSee("checked")
	page.Find("#form").Component().Submit("Save", url.Values{"name": {"Masters"}, "level": {"6"}, "note": {"x"}})
	if len(saved) != 1 || saved[0] != (level{7, "Masters", 6, false, "x"}) {
		t.Fatalf("saved %+v", saved)
	}
}

// An input shows nothing its template doesn't say.
func TestAnInputShowsOnlyWhatIsWritten(t *testing.T) {
	page := visit(t, map[string]string{"components/level_form.html": `<script setup>import { Input } from "live/ui"</script>
<form id="form" @submit="Save"><Input name="name" label="Name" /><input name="level"></form>`})
	page.SetRef("editing", map[string]any{"id": 7, "name": "Degree", "level": 5}).SetRef("open", true).
		AssertDontSee(`value="Degree"`).AssertDontSee(`value="5"`)
	page.Find("#form").Component().Submit("Save", url.Values{"name": {"Masters"}, "level": {"6"}})
	if len(saved) != 1 || saved[0].Name != "Masters" || saved[0].Level != 6 {
		t.Fatalf("a form still sets its fields by the inputs' names: %+v", saved)
	}
}

// After a failed save, old and v-model show what was typed, also when
// something else on the page draws the form again; not a password.
func TestAFailedFormShowsWhatWasTyped(t *testing.T) {
	page := visit(t).SetRef("editing", map[string]any{"id": 7, "name": "Degree", "level": 5, "active": true, "note": "n"}).SetRef("open", true)
	page.Find("#form").Component().Submit("Save", url.Values{"name": {"far too long a name"}, "level": {""}, "note": {"typed"}, "pin": {"1234"}})
	for range 2 {
		page.AssertSee(`value="far too long a name"`).AssertDontSee(`value="5"`).AssertSee("typed</textarea>").AssertDontSee("1234").AssertDontSee(" checked")
		page.SetRef("editing", map[string]any{"id": 7, "name": "Degree", "level": 5, "active": true, "note": "n"})
	}
	page.Find("#form").Component().Submit("Save", url.Values{"name": {"Fine"}, "level": {"6"}})
	page.SetRef("editing", map[string]any{"id": 8, "name": "Other", "level": 0}).SetRef("open", true).
		AssertSee(`value="Other"`).AssertSee(`value="0"`).AssertDontSee("far too long")
}

func TestVModelMistakes(t *testing.T) {
	for input, want := range map[string]string{
		`<Input v-model="Nmae" />`:                           `v-model="Nmae": LevelForm has no field Nmae a form sets (did you mean Name?)`,
		`<Input v-model="Mounts" />`:                         `LevelForm has no field Mounts a form sets`,
		`<Input v-model="Name" value="x" />`:                 `v-model="Name" shows Name already: drop its value`,
		`<select v-model="Name"></select>`:                   `mark its options with selected`,
		`<textarea v-model="Note">x</textarea>`:              `leave the <textarea> empty`,
		`<input type="radio" v-model="Name">`:                `give the radio its value as text`,
		`<input type="file" v-model="Name">`:                 `use bind:file`,
		`</form><input v-model="Name"><form @submit="Save">`: `is for the form of a component with Rules or Authorize`,
	} {
		setup := ""
		if strings.Contains(input, "<Input") {
			setup = `<script setup>import { Input } from "live/ui"</script>`
		}
		_, err := live.New(live.Config{Templates: templates(map[string]string{"components/level_form.html": setup + `<form @submit="Save">` + input + `</form>`})})
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: want %q, got %v", input, want, err)
		}
	}
}

func TestAFormSetsOnlyWhatItHasAnInputFor(t *testing.T) {
	page := visit(t)
	page.SetRef("editing", map[string]any{"id": 7, "name": "Degree", "level": 5}).SetRef("open", true)
	page.Find("#form").Component().Submit("Save", url.Values{"name": {"Masters"}, "level": {"6"}, "id": {"99"}, "owner": {"me"}, "mounts": {"5"}})
	if len(saved) != 1 || saved[0].ID != 7 {
		t.Fatalf("the browser set a field without an input: %+v", saved)
	}
}

func TestAFailedFormLeavesTheComponentAsItWas(t *testing.T) {
	page := visit(t)
	page.SetRef("editing", map[string]any{"id": 7, "name": "Degree", "level": 5}).SetRef("open", true)
	submit := func(v url.Values) { page.Find("#form").Component().Submit("Save", v) }

	submit(url.Values{"name": {"far too long a name"}, "level": {"6"}})
	if f := form(page); f.Name != "Degree" || f.Level != 5 {
		t.Errorf("an invalid form changed the component: %q %d", f.Name, f.Level)
	}
	submit(url.Values{"name": {"x"}, "level": {"abc"}})
	page.AssertSee("is not a whole number")
	submit(url.Values{"name": {"taken"}, "level": {"6"}})
	page.AssertSee("Taken.").AssertSee("lu-dialog ")
	locked = true
	submit(url.Values{"name": {"x"}, "level": {"6"}})
	page.AssertStatus(403).AssertSee("lu-dialog ")
	if len(saved) != 0 {
		t.Fatalf("saved %+v", saved)
	}
}

func TestMountAndUpdateFollowTheProps(t *testing.T) {
	page := visit(t).SetRef("open", true)
	page.AssertSee("<b>1/0 page</b>")
	page.Find("#form").Component().Submit("Save", url.Values{"name": {"taken"}, "level": {"6"}})
	page.Find("#click").Click().AssertSee("<b>1/0 page</b>")
	if f := form(page); f.Name != "taken" || f.Level != 6 {
		t.Errorf("a draw of the page took back what was typed: %q %d", f.Name, f.Level)
	}
	page.SetRef("editing", map[string]any{"id": 8, "name": "Other", "level": 2}).AssertSee("<b>1/1 page</b>").AssertSee(`value="Other"`)
}

func TestVBindErrors(t *testing.T) {
	_, err := live.New(live.Config{Templates: templates(map[string]string{"levels.html": `<script setup>import LevelForm from "./components/level_form"</script><main><LevelForm v-bind="" /></main>`})})
	if err == nil || !strings.Contains(err.Error(), "an expression is empty") {
		t.Errorf("got %v", err)
	}
}

func TestAFormIsCheckedAsItIsTyped(t *testing.T) {
	page := visit(t).SetRef("open", true)
	page.Find("#form").Component().Call("$validate")
	if f := form(page); f.Name != "" {
		t.Errorf("checking the form changed it: %q", f.Name)
	}
}
