package live

import (
	"context"
	"reflect"
	"strings"
	"testing"
)

type Sheet struct {
	LiveComponent
	Open  State[bool] `live:",show"`
	Title string
	Shut  int `live:"-"`
}

func (d *Sheet) Mount(context.Context) error { d.Shut = 0; return nil }
func (d *Sheet) Close(context.Context) error {
	d.Shut++
	d.Open.Set(false)
	return nil
}

var _ = Register[Sheet]()

type Bulb struct {
	Component
	On State[bool]
}

var _ = Register[Bulb]()

type sheetPage struct {
	Open  State[bool]
	Count State[int]
}

func (p *sheetPage) Template() string           { return "sheets" }
func (p *sheetPage) Show(context.Context) error { p.Open.Set(true); return nil }
func (p *sheetPage) Bump(context.Context) error { p.Count.Set(p.Count.Get() + 1); return nil }
func (p *sheetPage) Plain() bool                { return p.Open.Get() }

var sheetFiles = map[string]string{
	"components/sheet.html": `<aside class="sheet">{{.Title}} open={{.Open}}<button @click="Close">x</button></aside>`,
	"components/bulb.html":  `<i>{{if .On}}lit{{else}}dark{{end}}</i>`,
	"sheets.html": `<script setup>import Sheet from "./components/sheet"
import Bulb from "./components/bulb"</script>` +
		`<p>{{if .Open}}page sees open{{else}}page sees closed{{end}} {{.Count}} {{$.Count}}</p>` +
		`<Sheet :open=".Open" title="Menu" /><Bulb :on=".Open" /><button @click="Show">show</button>`,
}

func TestStatesAreSharedAndDrawTheirOwner(t *testing.T) {
	e, err := engineWith(t, sheetFiles)
	if err != nil {
		t.Fatal(err)
	}
	e.Page(Proto(&sheetPage{}))
	page := &sheetPage{}
	s, _ := newSession(e, page)
	html, err := s.renderRoot(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	// A template reads a State's value; a show State keeps its component out.
	for _, want := range []string{"page sees closed 0 0", "<i>dark</i>"} {
		if !strings.Contains(html, want) {
			t.Fatalf("missing %q in\n%s", want, html)
		}
	}
	if strings.Contains(html, "sheet") {
		t.Fatalf("a closed sheet was drawn:\n%s", html)
	}
	b := newBrowser()
	b.apply(t, s.Render().Trees)

	// The page sets it: the drawer mounts, sharing the page's value.
	p := s.ComponentEvent(context.Background(), "", "Show", nil)
	if p.Error != "" {
		t.Fatal(p.Error)
	}
	b.apply(t, p.Trees)
	if got := b.html("c0"); !strings.Contains(got, "Menu open=true") || !strings.Contains(got, "page sees open") || !strings.Contains(got, "<i>lit</i>") {
		t.Fatalf("after Show:\n%s", got)
	}
	cid := ""
	for c, path := range s.byCID {
		if s.comps[path].ct.tag == "sheet" {
			cid = c
		}
	}
	if cid == "" {
		t.Fatal("no sheet instance")
	}

	// The drawer sets it: the page, its owner, draws again, without it.
	p = s.ComponentEvent(context.Background(), cid, "Close", nil)
	if p.Error != "" {
		t.Fatal(p.Error)
	}
	b.apply(t, p.Trees)
	if got := b.html("c0"); strings.Contains(got, "Menu") || !strings.Contains(got, "page sees closed") || !strings.Contains(got, "<i>dark</i>") {
		t.Fatalf("after Close:\n%s", got)
	}
	if page.Open.Get() {
		t.Fatal("the page's State stayed true")
	}

	// The browser writes it where its owner holds it, as a script's
	// set("open", false) does.
	b.apply(t, s.ComponentEvent(context.Background(), "", "Show", nil).Trees)
	p = s.ComponentEvent(context.Background(), "", SetEvent, map[string]any{"field": "Open", "value": false})
	if p.Error != "" {
		t.Fatal(p.Error)
	}
	b.apply(t, p.Trees)
	if got := b.html("c0"); strings.Contains(got, "Menu") || !strings.Contains(got, "page sees closed") {
		t.Fatalf("after $set:\n%s", got)
	}

	// A State of another type reads and changes the same way.
	b.apply(t, s.ComponentEvent(context.Background(), "", "Bump", nil).Trees)
	if got := b.html("c0"); !strings.Contains(got, "page sees closed 1 1") {
		t.Fatalf("after Bump:\n%s", got)
	}
	b.same(t, s)
}

func TestAStateScriptPropsKnowItsOwner(t *testing.T) {
	var page sheetPage
	adoptStates(nil, reflect.ValueOf(&page), "", "")
	d := &Sheet{Open: page.Open}
	got, err := setupProps(d)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(got, `"open":false`) || !strings.Contains(got, `"$states":{"open":{"c":"","f":"Open"}}`) {
		t.Fatalf("props: %s", got)
	}
	page.Open.Set(true)
	if !d.Open.Get() {
		t.Fatal("a passed State is a copy, not the same value")
	}
}

type badShow struct {
	Component
	Open State[string] `live:",show"`
}

func TestShowIsForABoolState(t *testing.T) {
	if _, err := describe(reflect.TypeFor[badShow]()); err == nil || !strings.Contains(err.Error(), "show is for a live.State[bool]") {
		t.Fatalf("err = %v", err)
	}
}

type Picker struct {
	Component
	Value State[string]
	Count State[int]
}

var _ = Register[Picker]()

type pickerPage struct{}

func (p *pickerPage) Template() string { return "pickers" }

// A plain attribute passed to a State prop of any type is the
// component's own value.
func TestAPlainValueFillsAStateOfAnyType(t *testing.T) {
	e, err := engineWith(t, map[string]string{
		"components/picker.html": `<b>{{.Value}}/{{.Count}}</b>`,
		"pickers.html":           `<script setup>import Picker from "./components/picker"</script><Picker value="week" count="3" />`,
	})
	if err != nil {
		t.Fatal(err)
	}
	s, _ := newSession(e, &pickerPage{})
	html, err := s.renderRoot(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(html, "<b>week/3</b>") {
		t.Fatalf("got %s", html)
	}
}
