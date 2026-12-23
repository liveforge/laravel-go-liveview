package infertest

import (
	"context"
	"io/fs"
	"strings"
	"testing"
	"testing/fstest"

	"go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/laraveltest"
	"go.laravel.com/routing"
	"go.laravel.com/validation"
	"go.laravel.com/validation/rule"
	"go.laravel.com/web"

	live "github.com/liveforge/laravel-go-liveview"
	livelaravel "github.com/liveforge/laravel-go-liveview/laravel"
	"github.com/liveforge/laravel-go-liveview/laravel/livetest"
)

// Tally is live because its template names Inc.
type Tally struct {
	live.Component
	Step int
	N    int      `live:"-"`
	Log  []string `live:"-"`
}

func (c *Tally) Mount()         { c.Log = append(c.Log, "mount") }
func (c *Tally) Update()        { c.Log = append(c.Log, "update") }
func (c *Tally) Inc()           { c.N += c.Step }
func (c *Tally) By(n int) error { c.N += n; return nil }
func (c *Tally) Reset()         { c.N = 0 }
func (c *Tally) Shown() string  { return strings.Join(c.Log, ",") }
func (c *Tally) Secret(n int)   { c.N = n }
func (c *Tally) Ask(ctx context.Context) error {
	return live.Confirm(ctx, live.Ask{Title: "Sure?"}, "Secret", 99)
}

// Remount has no Update, so Mount runs again when its props change.
type Remount struct {
	live.Component
	Step int
	Runs int `live:"-"`
}

func (c *Remount) Mount() { c.Runs++ }
func (c *Remount) Noop()  {}

// Plain only draws: its event is the page's, and its Mount sees its props.
type Plain struct {
	live.Component
	Name  string
	Upper string `live:"-"`
}

func (p *Plain) Mount() { p.Upper = strings.ToUpper(p.Name) }

type Note struct {
	Title string `json:"title"`
}

func (n *Note) Rules() validation.Rules {
	return validation.For(n, rule.Field(&n.Title, rule.Required).Label("Title"))
}

type NoteForm struct {
	live.Component
	Saved string `live:"-"`
}

func (f *NoteForm) Save(in Note)                                       { f.Saved = in.Title }
func (f *NoteForm) Both(ctx context.Context, r *web.Request, s string) { f.Saved = s + r.URL.Path }

// Quiet has a Save its template doesn't name, and a Done a script calls.
type Quiet struct {
	live.Component
	Hits int `live:"-"`
}

func (q *Quiet) Save(in Note) { q.Hits++ }
func (q *Quiet) Done()        { q.Hits += 10 }

var (
	_ = live.Register[Tally]()
	_ = live.Register[Remount]()
	_ = live.Register[Plain]()
	_ = live.Register[NoteForm]()
	_ = live.Register[Quiet]()
)

type Board struct {
	live.Component
	Step int
	Hits int
}

func (b *Board) Mount()  { b.Step = 1 }
func (b *Board) Hit()    { b.Hits++ }
func (b *Board) Faster() { b.Step++ }

type Welcome struct {
	live.Component
	Name string
}

func (w *Welcome) Mount(ctx context.Context) error { w.Name = "Asha"; return nil }

const imports = `<script setup>
import Tally from "./components/tally"
import Remount from "./components/remount"
import Plain from "./components/plain"
import NoteForm from "./components/note_form"
import Quiet from "./components/quiet"
</script>
`

func templates(change map[string]string) fs.FS {
	files := map[string]string{
		"board.html": imports + `<main><i>{{ Step }}/{{ Hits }}</i><button id="faster" @click="Faster">+</button>
<Tally :step="Step" /><Remount :step="Step" /><Plain name="hit" /><NoteForm /><Quiet /></main>`,
		"welcome.html":              `<p>Hello {{ Name }}</p>`,
		"components/tally.html":     `<div id="tally"><b>{{ N }}</b><u>{{ Shown }}</u><button id="inc" @click="Inc">+</button><button id="by" @click="By(5)">+5</button><button @click="Ask">?</button></div>`,
		"components/remount.html":   `<div><s>runs {{ Runs }}</s><button @click="Noop">x</button></div>`,
		"components/plain.html":     `<button id="plain" @click="Hit">{{ Upper }}</button>`,
		"components/note_form.html": `<form id="note" @submit="Save"><input name="title"><em>{{ error("title") }}</em><q>{{ Saved }}</q><button type="button" id="both" @click="Both('at ')">b</button></form>`,
		"components/quiet.html":     `<div id="quiet" lv-handles="Done">{{ Hits }} hits</div>`,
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

func app(t *testing.T) *laraveltest.Client {
	t.Helper()
	lv := livelaravel.New(livelaravel.Config{Templates: templates(nil)})
	return laraveltest.New(t, laravel.Options{
		Config: laraveltest.Config(), Env: config.NewEnv(nil), Packages: []laravel.Package{lv},
		Routes: laravel.Routes{Web: func(route *routing.Router, _ *config.Config) {
			livelaravel.Live("/board", &Board{})
			livelaravel.Live("/welcome", &Welcome{})
		}},
	})
}

func board(t *testing.T) *livetest.Page {
	t.Helper()
	return livetest.Visit(t, app(t).Client, "/board")
}

func TestAComponentIsLiveWhenItsTemplateNamesItsMethod(t *testing.T) {
	page := board(t)
	page.Find("#inc").Click().Find("#by").Click()
	page.AssertSee("<b>6</b>")
	page.Find("#faster").Click().AssertSee("<b>6</b>") // its state outlives the page's draw
}

func TestAnEventItHasNoMethodForIsThePages(t *testing.T) {
	page := board(t)
	page.AssertSee("HIT").Find("#plain").Click().AssertSee("<i>1/1</i>")
}

func TestMountAndUpdateRunWhenTheyDid(t *testing.T) {
	page := board(t)
	page.AssertSee("<u>mount</u>").AssertSee("runs 1")
	page.Find("#inc").Click().AssertSee("<u>mount</u>")
	page.Find("#plain").Click().AssertSee("<u>mount</u>").AssertSee("runs 1") // same props
	page.Find("#faster").Click().AssertSee("<u>mount,update</u>").AssertSee("runs 2")
}

func TestAHandlerTakesOnlyWhatItNeeds(t *testing.T) {
	page := board(t)
	page.Find("#note").Submit().AssertSee("The Title field is required.")
	page.Find(`input[name="title"]`).Fill("Buy milk")
	page.Find("#note").Submit().AssertSee("<q>Buy milk</q>")
	page.Find("#both").Click().AssertSee("<q>at /board</q>")
}

func TestOnlyWhatItsOwnTemplateNamesIsOpen(t *testing.T) {
	page := board(t)
	quiet := page.Find("#quiet").Component()
	quiet.Submit("Save", map[string][]string{"title": {"x"}}) // NoteForm's template names a Save, not this one
	page.AssertSee("0 hits")
	quiet.Call("Done").AssertSee("10 hits")

	tally := page.Find("#tally").Component()
	tally.Call("Reset").Call("Secret", 7)
	page.AssertSee("<b>0</b>")
}

func TestAQuestionOpensItsHandlerOnce(t *testing.T) {
	page := board(t)
	tally := page.Find("#tally").Component()
	tally.Call("Ask").Confirm().AssertSee("<b>99</b>")
	tally.Call("Secret", 5)
	page.AssertSee("<b>99</b>")
}

func TestAPageThatOnlyLoadsKeepsNoSession(t *testing.T) {
	client := app(t)
	body := client.Get("/welcome").AssertOK().AssertSee("Hello Asha")
	body.AssertDontSee("data-lv-session")
}

func TestErrorsSayWhatMadeItLive(t *testing.T) {
	for name, c := range map[string]struct {
		change map[string]string
		want   string
	}{
		"in a loop": {map[string]string{"board.html": `<script setup>import Tally from "./components/tally"
</script><main>{{ for _, n := range list(1, 2) }}<Tally :step="n" />{{ end }}</main>`},
			`<Tally> is a live component (because of @click="Inc")`},
		"several roots": {map[string]string{"components/tally.html": `<b>{{ N }}</b><button @click="Inc">+</button>`},
			`Tally is a live component (because of @click="Inc")`},
		"no such handler": {map[string]string{"components/tally.html": `<div><button @click="Inc">+</button><button @click="Dec">-</button></div>`},
			"has no method Dec"},
		"wrong arguments": {map[string]string{"components/tally.html": `<div><button @click="By(1, 2)">+</button></div>`},
			"By takes 1 arguments, the template passes 2"},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := live.New(live.Config{Templates: templates(c.change)})
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Errorf("got %v\nwant %s", err, c.want)
			}
		})
	}
}
