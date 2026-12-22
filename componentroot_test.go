package live

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

type RootBtn struct {
	Component
	Variant  string `default:"plain"`
	Size     int
	Children Node
}

// SaveBtn's template is a <RootBtn>; BigSaveBtn's a <SaveBtn>.
type SaveBtn struct{ Component }
type BigSaveBtn struct{ Component }

type RootPanel struct {
	LiveComponent
	Open     State[bool] `live:",show"`
	Tone     string      `default:"calm"`
	N        int
	Children Node
}

func (p *RootPanel) Inc(ctx context.Context) error { p.N++; return nil }

type PanelForm struct {
	LiveComponent
	Open State[bool]
	Name string
	Hits int
}

func (f *PanelForm) Hit(ctx context.Context) error  { f.Hits++; return nil }
func (f *PanelForm) Show(ctx context.Context) error { f.Open.Set(true); return nil }

type PlainPanel struct{ Component }
type RootRow struct{ Component }
type LiveRow struct{ LiveComponent }
type RootRest struct {
	Component
	Rest Attrs
}
type WrapsRest struct{ Component }

var (
	_ = Register[RootBtn]()
	_ = Register[SaveBtn]()
	_ = Register[BigSaveBtn]()
	_ = Register[RootPanel]()
	_ = Register[PanelForm]()
	_ = Register[PlainPanel]()
	_ = Register[RootRow]()
	_ = Register[LiveRow]()
	_ = Register[RootRest]()
	_ = Register[WrapsRest]()
)

type rootPage struct {
	Class string
	Shown bool
	Wide  int
	Label string
}

func (*rootPage) Template() string                    { return "rootpage" }
func (p *rootPage) Add(ctx context.Context) error     { return nil }
func (p *rootPage) Restyle(ctx context.Context) error { p.Class, p.Label = "b", "two"; return nil }

func rootFiles(page string) map[string]string {
	all := map[string]string{
		"components/root_btn.html":     `<button class="btn" type="button" data-v="{{ Variant }}" data-s="{{ Size }}">{{ Children }}</button>`,
		"components/save_btn.html":     `<script setup>import RootBtn from "./root_btn"</script><RootBtn variant="main" class="save" type="submit">Save</RootBtn>`,
		"components/big_save_btn.html": `<script setup>import SaveBtn from "./save_btn"</script><!-- big --><SaveBtn class="big" />`,
		"components/root_panel.html":   `<dialog class="panel" data-t="{{ Tone }}"><button @click="Inc">{{ N }}</button>{{ Children }}</dialog>`,
		"components/panel_form.html":   `<script setup>import RootPanel from "./root_panel"</script><RootPanel :open="Open" class="own"><i>{{ Name }} {{ Hits }}</i><a @click="Hit">hit</a></RootPanel>`,
		"components/plain_panel.html":  `<script setup>import RootPanel from "./root_panel"</script><RootPanel :open="true">x</RootPanel>`,
		"components/root_row.html":     `<tr><td>1</td></tr>`,
		"components/root_rest.html":    `<a>{{ len(Rest) }}</a>`,
		"components/wraps_rest.html":   `<script setup>import RootRest from "./root_rest"</script><RootRest />`,
	}
	names := map[string]string{"RootBtn": "root_btn", "SaveBtn": "save_btn", "BigSaveBtn": "big_save_btn", "RootPanel": "root_panel", "PanelForm": "panel_form", "PlainPanel": "plain_panel", "LiveRow": "live_row", "RootRow": "root_row", "RootRest": "root_rest", "WrapsRest": "wraps_rest"}
	imports := ""
	for _, n := range []string{"RootBtn", "SaveBtn", "BigSaveBtn", "RootPanel", "PanelForm", "PlainPanel", "LiveRow", "RootRow", "RootRest", "WrapsRest"} {
		if strings.Contains(page, "<"+n+" ") {
			imports += `import ` + n + ` from "./components/` + names[n] + `"; `
		}
	}
	all["rootpage.html"] = "<script setup>" + imports + "</script>" + page
	return all
}

// Extra attributes on a component whose root is a component go on to it:
// its props take theirs, class adds up, and the rest land on its root.
func TestComponentRootFallthrough(t *testing.T) {
	for page, want := range map[string]string{
		`<SaveBtn />`: `<button class="btn save" type="submit" data-v="main" data-s="0">Save</button>`,
		`<SaveBtn class="wide" id="s" disabled />`:                     `<button class="btn save wide" type="submit" data-v="main" data-s="0" id="s" disabled>Save</button>`,
		`<SaveBtn :class="Class" variant="x" size="3" type="reset" />`: `<button class="btn save a" type="reset" data-v="x" data-s="3">Save</button>`,
		`<SaveBtn :size="Wide" aria-label="Go" />`:                     `<button class="btn save" type="submit" data-v="main" data-s="7" aria-label="Go">Save</button>`,
		`<SaveBtn @click="Add" />`:                                     `<button class="btn save" type="submit" data-v="main" data-s="0" lv-click="Add">Save</button>`,
		`<BigSaveBtn class="wide" size="2" name="go" />`:               `<button class="btn save big wide" type="submit" data-v="main" data-s="2" name="go">Save</button>`,
		`<WrapsRest anything="1" class="c" />`:                         `<a anything="1" class="c">2</a>`,
	} {
		got := renderPage(t, rootFiles(page), &rootPage{Class: "a", Wide: 7})
		if !strings.Contains(got, want) {
			t.Errorf("%s: missing\n  %s\nin\n  %s", page, want, got)
		}
		if strings.Contains(got, "lv-c ") || strings.Contains(got, "$fall") {
			t.Errorf("%s: a stateless component needs no wrapper: %s", page, got)
		}
	}
}

// attrs on a component among several roots makes it the one.
func TestComponentRootMarked(t *testing.T) {
	files := rootFiles(`<SaveBtn class="c" />`)
	files["components/save_btn.html"] = `<script setup>import RootBtn from "./root_btn"</script><b>1</b><RootBtn attrs class="save">Save</RootBtn>`
	got := renderPage(t, files, &rootPage{})
	if want := `<b>1</b><button class="btn save c" type="button" data-v="plain" data-s="0">Save</button>`; !strings.Contains(got, want) {
		t.Errorf("missing\n  %s\nin\n  %s", want, got)
	}
}

// A live component whose root is another live component: each has its own
// id and events, and the attributes land on the inner one, at every draw.
func TestLiveComponentRoot(t *testing.T) {
	e, err := engineWith(t, rootFiles(`<PanelForm :name="Label" :class="Class" tone="loud" id="f" />`))
	if err != nil {
		t.Fatal(err)
	}
	e.Page(Proto(&rootPage{}))
	s, _ := newSession(e, &rootPage{Class: "a", Label: "one"})
	ctx := context.Background()
	html, err := s.renderRoot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(html, `<lv-c data-lv-c="c1"></lv-c>`) {
		t.Fatalf("closed: %s", html)
	}
	b := newBrowser()
	b.apply(t, s.Render().Trees)
	step := func(cid, name string, want ...string) {
		t.Helper()
		p := s.ComponentEvent(ctx, cid, name, nil)
		if p.Error != "" {
			t.Fatalf("%s: %s", name, p.Error)
		}
		b.apply(t, p.Trees)
		got := b.html("c0")
		for _, w := range want {
			if !strings.Contains(got, w) {
				t.Fatalf("after %s: missing\n  %s\nin\n  %s", name, w, got)
			}
		}
	}
	step("c1", "Show", `<lv-c data-lv-c="c1"><dialog data-lv-c="c2" class="panel own a" data-t="loud" id="f">`, `<i>one 0</i>`, `lv-scope="c1"`)
	step("c1", "Hit", `<i>one 1</i>`, `class="panel own a"`, `id="f"`)
	step("c2", "Inc", `>1</button>`, `class="panel own a"`, `data-t="loud"`)
	step("", "Restyle", `class="panel own b"`, `<i>two 1</i>`, `>1</button>`, `data-t="loud"`)
	step("c1", "Hit", `<i>two 2</i>`, `class="panel own b"`)
}

// Its wrapper draws no box, from the first paint; a page without one gets
// no style for it.
func TestComponentRootStyle(t *testing.T) {
	for page, want := range map[string]bool{`<PanelForm :open="true" />`: true, `<SaveBtn />`: false} {
		e, err := engineWith(t, rootFiles(page))
		if err != nil {
			t.Fatal(err)
		}
		doc := fetch(t, e.Page(Proto(&rootPage{})))
		if got := strings.Contains(doc, `<style>lv-c{display:contents}</style>`); got != want {
			t.Errorf("%s: styled %v in %s", page, got, doc)
		}
	}
}

// A script setup's mark goes on the wrapper, for a stateless one too.
func TestComponentRootScript(t *testing.T) {
	files := rootFiles(`<SaveBtn class="c" />`)
	files["components/save_btn.html"] = "<script setup>\nimport RootBtn from \"./root_btn\"\nonMount(() => {})\n</script><RootBtn>Save</RootBtn>"
	got := renderPage(t, files, &rootPage{})
	if !strings.Contains(got, `<lv-c data-lv-setup="save-btn"`) || !strings.Contains(got, `class="btn c"`) {
		t.Errorf("got %s", got)
	}
}

func TestComponentRootErrors(t *testing.T) {
	for page, want := range map[string]string{
		`<SaveBtn colour="x" />`:           `SaveBtn has no prop "colour" and <button> takes no such attribute`,
		`<SaveBtn size="big" />`:           `"big" is not a whole number`,
		`<SaveBtn size />`:                 `give size a value; it is a int of RootBtn`,
		`<SaveBtn onclick="x()" />`:        `use @click`,
		`<PlainPanel @click="Add" />`:      `PlainPanel's root is RootPanel, a live component, so its DOM events are its own`,
		`<PlainPanel :open="Shown" />`:     `open is a State of RootPanel, which PlainPanel's template holds`,
		`<PanelForm colspan="2" />`:        `PanelForm has no prop "colspan" and <dialog> takes no such attribute`,
		`<PanelForm :open="Shown" x="1"/>`: `PanelForm has no prop "x"`,
	} {
		if _, err := engineWith(t, rootFiles(page)); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: got %v, want %s", page, err, want)
		}
	}
	files := rootFiles(`<LiveRow />`)
	files["components/live_row.html"] = "<script setup>import RootRow from \"./root_row\"</script>\n<RootRow />"
	if _, err := engineWith(t, files); err == nil || !strings.Contains(err.Error(), `components/live_row.html:2: LiveRow's root is RootRow, a <tr>, which can't have an element around it`) {
		t.Errorf("a row: %v", err)
	}
}

func fetch(t *testing.T, h http.Handler) string {
	t.Helper()
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", "/", nil))
	if w.Code != 200 {
		t.Fatalf("%d: %s", w.Code, w.Body)
	}
	return w.Body.String()
}
