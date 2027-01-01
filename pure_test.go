package live

import (
	"context"
	"html/template"
	"strings"
	"testing"
	"testing/fstest"
	"time"
)

type pureRow struct {
	ID    int
	State string
	At    time.Time
}

type PureTable struct {
	LiveComponent
	Pure
	Rows    []*pureRow
	Columns []pureCol
	Note    Node
}

type pureCol struct {
	Label string
	Cell  Slot[pureCell]
}

type pureCell struct {
	Row   *pureRow `live:"row"`
	Index int      `live:"index"`
}

var pureDraws int

func (d *PureTable) CellOf(c pureCol, r *pureRow, i int) (template.HTML, error) {
	pureDraws++
	return c.Cell.Render(pureCell{r, i})
}

// PureWrap passes its own prop on: made anew each draw.
type PureWrap struct {
	Component
	Rows  []*pureRow
	Level string
}

func (w *PureWrap) Say(s string) string { return w.Level + "-" + s }

var _, _ = Register[PureTable](), Register[PureWrap]()

type purePage struct {
	Rows   []*pureRow
	Sel    int
	Clicks int
	Level  string
	word   string
}

func (*purePage) Template() string                      { return "pure_page" }
func (p *purePage) Tone(s string) string                { return p.word + s }
func (p *purePage) Click(ctx context.Context)           { p.Clicks++ }
func (p *purePage) Pick(ctx context.Context, id int)    { p.Sel = id }
func (p *purePage) Word(ctx context.Context, w string)  { p.word = w }
func (p *purePage) State(ctx context.Context, s string) { p.Rows[1].State = s }
func (p *purePage) Up(ctx context.Context, l string)    { p.Level = l }
func (p *purePage) May(ctx context.Context, ok bool)    { pureMay = ok }

var pureMay = true

func TestPureTablesAreLeftAlone(t *testing.T) {
	defer func(v bool) { verifyTracking = v }(verifyTracking)
	const table = `<table><tr :for="i, row := range Rows"><td :for="_, c := range Columns">{{ CellOf(c, row, i) }}</td></tr></table>`
	tpl := `<script setup>import PureTable from "./components/pure_table"
import PureWrap from "./components/pure_wrap"</script>
<p>{{ Clicks }}</p>{{ big := Sel > 1 }}
<PureTable :rows="Rows"><slot:column label="a" v-slot="{ row }"><b>{{ Tone(row.State) }}</b><i :if="row.ID == Sel">picked</i><u :if="big">big</u><s :if='may("x")' @click="Pick(row.ID)">may</s></slot:column></PureTable>
<PureWrap :rows="Rows" :level="Level" />`
	e, err := New(Config{
		DrawingMemory: -1, // each cell drawn is counted
		ContextFuncs: func(context.Context) template.FuncMap {
			return template.FuncMap{"may": func(string) bool { return pureMay }}
		},
		Templates: fstest.MapFS{
			"pure_page.html":             {Data: []byte(tpl)},
			"components/pure_table.html": {Data: []byte(table)},
			"components/pure_wrap.html": {Data: []byte(`<script setup>import PureTable from "./pure_table"</script>
<div><PureTable :rows="Rows"><slot:column label="w" v-slot="{ row }"><em>{{ Say(row.State) }}</em></slot:column></PureTable></div>`)},
		}})
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range e.Untracked() {
		if strings.Contains(line, "PureTable") || strings.Contains(line, "a slot that") {
			t.Error(line)
		}
	}
	pureMay = true
	s, _ := newSession(e, &purePage{Rows: []*pureRow{{1, "new", time.Now()}, {2, "old", time.Now()}}, Level: "low"})
	if _, err := s.renderRoot(context.Background()); err != nil {
		t.Fatal(err)
	}
	b := newBrowser()
	b.apply(t, s.Render().Trees)

	// Each event draws as many cells as it should, and leaves the browser
	// with what drawing everything again would.
	for _, step := range []struct {
		why   string
		name  string
		args  []any
		cells int
		want  []string
	}{
		{"something else on the page", "Click", nil, 0, []string{"<p>1</p>", "<b>new</b>", "<em>low-new</em>"}},
		{"a page field its slot reads", "Pick", []any{1.0}, 2, []string{"<i>picked</i>"}},
		{"and one a variable outside the table is made of", "Pick", []any{2.0}, 2, []string{"<u>big</u>"}},
		{"what the page's method answers", "Word", []any{"so "}, 2, []string{"<b>so new</b>"}},
		{"nothing again", "Click", nil, 0, nil},
		{"a row, which both tables show", "State", []any{"gone"}, 4, []string{"<b>so gone</b>", "<em>low-gone</em>"}},
		{"what another component's method answers", "Up", []any{"high"}, 2, []string{"<em>high-gone</em>"}},
		{"what a context function answers", "May", []any{false}, 2, []string{"!>may</s>"}},
		{"and again", "May", []any{true}, 2, []string{">may</s>"}},
		{"nothing at all", "Click", nil, 0, nil},
	} {
		verifyTracking, pureDraws = false, 0
		p := s.Event(context.Background(), step.name, map[string]any{"$args": step.args})
		drew := pureDraws
		b.taken(t, s, p)
		if drew != step.cells {
			t.Errorf("%s: drew %d cells, want %d", step.why, drew, step.cells)
		}
		seen(t, s, step.want...)
		verifyTracking = true // a render that fails when a skip was wrong
		b.apply(t, s.Render().Trees)
		b.same(t, s)
	}
}

type PureLiar struct {
	LiveComponent
	Pure
}

var liar int

func (*PureLiar) Count() int { return liar }

var _ = Register[PureLiar]()

// A method that reads something else is found by a test of the page.
func TestPureThatIsNot(t *testing.T) {
	e, err := engineWith(t, map[string]string{
		"loads.html":                `<script setup>import PureLiar from "./components/pure_liar"</script><i>{{.Tick}}</i><PureLiar />`,
		"components/pure_liar.html": `<b>{{ Count() }}</b>`,
	})
	if err != nil {
		t.Fatal(err)
	}
	s, _ := newSession(e, &loads{})
	s.renderRoot(context.Background())
	if p := s.Event(context.Background(), "Draw", nil); p.Error != "" {
		t.Fatal(p.Error)
	}
	liar++
	defer func() {
		if r := recover(); r == nil {
			t.Error("nothing said that Count reads a variable")
		}
	}()
	if p := s.Event(context.Background(), "Draw", nil); p.Error != "" {
		panic(p.Error)
	}
}
