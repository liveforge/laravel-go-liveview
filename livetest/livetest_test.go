package livetest_test

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"testing/fstest"

	live "github.com/liveforge/laravel-go-liveview"
	"github.com/liveforge/laravel-go-liveview/livetest"
)

type row struct {
	ID   int
	Name string
}

type taskList struct {
	Rows   []row
	Filter string `live:"client"`
	Notes  string
	Done   bool
}

func (p *taskList) Template() string { return "task_list" }

func (p *taskList) Delete(ctx context.Context, id int) error {
	for i, r := range p.Rows {
		if r.ID == id {
			p.Rows = append(p.Rows[:i], p.Rows[i+1:]...)
		}
	}
	return nil
}

type newTask struct {
	Name  string `live:"name"`
	Size  string `live:"size"`
	Rush  bool   `live:"rush"`
	Notes string `live:"notes"`
}

func (p *taskList) Add(ctx context.Context, f newTask) error {
	if f.Name == "" {
		return live.Invalid("name", "a name is needed")
	}
	p.Rows = append(p.Rows, row{len(p.Rows) + 10, f.Name + "/" + f.Size})
	p.Notes, p.Done = f.Notes, f.Rush
	return nil
}

type badge struct {
	live.Component
	Label string
}

var _ = live.Register[badge]()

const tmpl = `<div>
<input id="filter" bind:value="Filter"><p id="f">filter={{.Filter}}</p>
<ul>{{range .Rows}}<li id="row-{{.ID}}">{{.Name}} <button class="delete" @click="Delete(.ID)"><span>x</span></button></li>{{end}}</ul>
<form @submit="Add"><input name="name"><select name="size"><option>S</option><option selected>M</option></select>
<input type="checkbox" name="rush"><textarea name="notes">keep</textarea><button>add</button></form>
<p id="notes">{{.Notes}} rush={{.Done}}</p><span id="plain">nothing</span>
</div>`

func app(t *testing.T) (http.Handler, *live.Engine) {
	e, err := live.New(live.Config{Templates: fstest.MapFS{
		"task_list.html": {Data: []byte(tmpl)},
		"badge.html":     {Data: []byte(`<b class="badge">{{.Label}}</b>`)},
	}})
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	mux.Handle("/", e.Page(func() any { return &taskList{Rows: []row{{1, "pens"}, {2, "ink"}}} }))
	mux.Handle("/_live/", e.Runtime())
	return mux, e
}

func TestPlainHandler(t *testing.T) {
	h, e := app(t)
	page := livetest.New(t, h).Visit("/")
	page.AssertSee("pens").AssertSee("ink")

	page.Find("#row-2 button.delete span").Click().AssertOK().AssertDontSee("ink")
	if n := len(livetest.State[*taskList](page).Rows); n != 1 {
		t.Fatalf("rows: %d", n)
	}
	page.Find("#filter").Fill("pe").AssertSee("filter=pe")
	if livetest.State[*taskList](page).Filter != "pe" {
		t.Fatal("bound field")
	}

	page.Find("form button").Click().AssertInvalid("name")
	page.Find("form input[name=name]").Fill("tape")
	page.Find("form input[type=checkbox]").Check()
	page.Find("form").Submit().AssertValid().AssertSee("tape/M").AssertSee("keep rush=true")

	if page.Count("li") != 2 || page.Find("#row-11").Text() != "tape/M x" {
		t.Fatalf("count %d text %q", page.Count("li"), page.Find("#row-11").Text())
	}
	if page.Find("#filter").Attr("value") != "pe" {
		t.Fatalf("attr: %q", page.Find("#filter").Attr("value"))
	}

	f := livetest.Render(t, e, &badge{Label: "new"}).AssertSee("new")
	if f.Find("b.badge").Text() != "new" {
		t.Fatal(f.HTML())
	}
}

// fakeT records failures instead of failing.
type fakeT struct {
	testing.TB
	msgs []string
}

func (f *fakeT) Helper()                   {}
func (f *fakeT) Errorf(s string, a ...any) { f.msgs = append(f.msgs, sprintf(s, a...)) }
func (f *fakeT) Fatalf(s string, a ...any) { f.msgs = append(f.msgs, sprintf(s, a...)); panic(f) }
func (f *fakeT) Fatal(a ...any)            { f.msgs = append(f.msgs, sprint(a...)); panic(f) }

func TestWiringFailures(t *testing.T) {
	h, _ := app(t)
	for sel, want := range map[string]string{
		"#plain": `clicking "#plain" does nothing`,
		"#nope":  `no element matches "#nope"`,
	} {
		ft := &fakeT{TB: t}
		func() {
			defer func() { recover() }()
			livetest.New(ft, h).Visit("/").Find(sel).Click()
		}()
		if len(ft.msgs) == 0 || !strings.Contains(ft.msgs[0], want) {
			t.Errorf("%s: %v", sel, ft.msgs)
		}
	}
}

type confirmList struct{ Rows []row }

func (p *confirmList) Template() string { return "confirm_list" }
func (p *confirmList) Delete(ctx context.Context, id int) error {
	return live.Confirm(ctx, live.Ask{Text: "Delete it?"}, "DeleteNow", id)
}
func (p *confirmList) DeleteNow(ctx context.Context, id int) error {
	p.Rows = p.Rows[:0]
	return nil
}

func TestConfirmAndComponent(t *testing.T) {
	e, err := live.New(live.Config{Templates: fstest.MapFS{
		"confirm_list.html": {Data: []byte(`<ul>{{range .Rows}}<li id="row-{{.ID}}">{{.Name}} <button @click="Delete(.ID)">x</button></li>{{end}}</ul>`)},
	}})
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	mux.Handle("/", e.Page(func() any { return &confirmList{Rows: []row{{1, "pens"}}} }))
	mux.Handle("/_live/", e.Runtime())
	page := livetest.New(t, mux).Visit("/")
	page.Find("#row-1 button").Click().AssertOK().AssertPushed("confirm").AssertSee("pens")
	page.Confirm().AssertOK().AssertDontSee("pens")
	if q := page.Find("ul").Component(); livetest.State[*confirmList](q).Rows == nil {
		t.Fatal("the page's state")
	}
}

type scriptOrders struct{ Closed bool }

func (p *scriptOrders) Template() string { return "script_orders" }

// Close closes the panel from Go.
func (p *scriptOrders) Close(ctx context.Context) error {
	p.Closed = live.Ref[bool](ctx, "open")
	live.SetRef(ctx, "open", false)
	return nil
}

// A page script in a test: SetRef stands for the browser's code, the
// server draws from its mirror, live.SetRef comes back to Ref, and a
// browser handler fails saying what to do.
func TestPageScriptRefs(t *testing.T) {
	e, err := live.New(live.Config{Templates: fstest.MapFS{"script_orders.html": {Data: []byte(`<script setup>
  const open = ref(false)
  const items = ref([])
</script>
<main><p id="n">{{ len(items) }}</p><button id="t" @click="open = !open">t</button><button id="c" @click="Close">c</button></main>`)}}})
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	mux.Handle("/", e.Page(func() any { return &scriptOrders{} }))
	mux.Handle("/_live/", e.Runtime())

	page := livetest.New(t, mux).Visit("/")
	if page.Ref("open") != false {
		t.Errorf("first value: %v", page.Ref("open"))
	}
	if got := page.SetRef("items", []any{"lamp", "mug"}).Find("#n").Text(); got != "2" {
		t.Errorf("the mirror isn't drawn: %q", got)
	}
	page.SetRef("open", true).Find("#c").Click()
	if !livetest.State[*scriptOrders](page).Closed || page.Ref("open") != false {
		t.Errorf("Close: read %v, ref now %v", livetest.State[*scriptOrders](page).Closed, page.Ref("open"))
	}

	ft := &fakeT{TB: t}
	func() {
		defer func() { recover() }()
		livetest.New(ft, mux).Visit("/").Find("#t").Click()
	}()
	if len(ft.msgs) == 0 || !strings.Contains(ft.msgs[0], "runs in the browser") || !strings.Contains(ft.msgs[0], "SetRef") {
		t.Errorf("a browser handler: %v", ft.msgs)
	}
}

type ScriptPanel struct {
	live.LiveComponent
	Open     live.State[bool] `live:",show"`
	Children live.Node
}

// Done closes the panel from its own Go code.
func (p *ScriptPanel) Done(ctx context.Context) error {
	p.Open.Set(false)
	return nil
}

var _ = live.Register[ScriptPanel]()

type panelPage struct{}

func (p *panelPage) Template() string { return "panel_page" }

// A component's State given a ref, changed by the component's own Go
// code, writes the ref: the panel doesn't open again from the mirror.
func TestPageScriptRefState(t *testing.T) {
	e, err := live.New(live.Config{Templates: fstest.MapFS{
		"components/script_panel.html": {Data: []byte(`<section class="panel"><button id="done" @click="Done">done</button>{{ .Children }}</section>`)},
		"panel_page.html": {Data: []byte(`<script setup>
  import ScriptPanel from "./components/script_panel"
  const open = ref(false)
</script>
<main><ScriptPanel :open="open">inside</ScriptPanel></main>`)},
	}})
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	mux.Handle("/", e.Page(func() any { return &panelPage{} }))
	mux.Handle("/_live/", e.Runtime())
	page := livetest.New(t, mux).Visit("/")
	if page.Count(".panel") != 0 {
		t.Fatal("drawn while closed")
	}
	page = page.SetRef("open", true)
	if page.Count(".panel") != 1 {
		t.Fatal("the ref didn't open it")
	}
	page = page.Find("#done").Click()
	if page.Count(".panel") != 0 || page.Ref("open") != false {
		t.Errorf("Done: panels %d, ref %v", page.Count(".panel"), page.Ref("open"))
	}
}
