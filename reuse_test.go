package live

import (
	"context"
	"fmt"
	"html/template"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/fstest"
	"time"
)

type reuseRow struct {
	ID    int
	State string
	At    time.Time
	Calm  calmRow
	Seen  *time.Time
}

var reuseClock atomic.Int64

// Age reads the clock, as an app's rows may.
func (r *reuseRow) Age() string { return fmt.Sprint("age ", reuseClock.Load()) }

type calmRow struct {
	Pure
	ID int
}

func (r calmRow) Twice() int { return r.ID * 2 }

type ReuseChip struct {
	Component
	Text     string
	Children Node
}

// ReuseGate shows its content to an admin.
type ReuseGate struct {
	Component
	Children Node
}

type ReuseTable struct {
	LiveComponent
	Pure
	Rows    []*reuseRow
	Columns []reuseCol
}

type reuseCol struct {
	Label string
	Cell  Slot[reuseCell]
}

type reuseCell struct {
	Row *reuseRow `live:"row"`
}

func (*ReuseTable) CellOf(c reuseCol, r *reuseRow) (template.HTML, error) {
	return c.Cell.Render(reuseCell{r})
}

var _, _ = Register[ReuseChip](), Register[ReuseTable]()
var _ = Register[ReuseGate]()

type reusePage struct {
	Rows []*reuseRow
	Who  string
	Mode string
	N    int
}

func (*reusePage) Template() string           { return "reuse_page" }
func (p *reusePage) Hello(s string) string    { return p.Who + ":" + s }
func (p *reusePage) Of(r *reuseRow) string    { return p.Who + r.State }
func (p *reusePage) Year(at *time.Time) int   { return at.Year() }
func (p *reusePage) Tick(ctx context.Context) { p.N++ }

type reuseWho struct{}

// reuseEngine has a page whose table cells are cell, and counts what the
// chips in it draw.
func reuseEngine(t testing.TB, memory int, page string) (*Engine, *atomic.Int64) {
	t.Helper()
	var drawn atomic.Int64
	table := ""
	if strings.Contains(page, "<ReuseTable") {
		table = `import ReuseTable from "./components/reuse_table"; `
	}
	if strings.Contains(page, "<ReuseChip") {
		table += `import ReuseChip from "./components/reuse_chip"; `
	}
	if strings.Contains(page, "<ReuseGate") {
		table += `import ReuseGate from "./components/reuse_gate"; `
	}
	e, err := New(Config{
		DrawingMemory: memory,
		PureFuncs:     template.FuncMap{"count": func(s string) string { drawn.Add(1); return s }},
		ContextFuncs: func(ctx context.Context) template.FuncMap {
			who, _ := ctx.Value(reuseWho{}).(string)
			return template.FuncMap{"may": func(string) bool { return who == "admin" }}
		},
		Templates: fstest.MapFS{
			"reuse_page.html":             {Data: []byte(`<script setup>` + table + `</script><p>{{ N }}</p>` + page)},
			"components/reuse_chip.html":  {Data: []byte(`<b>{{ count(Text) }}{{ Children }}</b>`)},
			"components/reuse_gate.html":  {Data: []byte(`<i><q :if='may("see")'>{{ Children }}</q><s :if="Children != ''">.</s></i>`)},
			"components/reuse_table.html": {Data: []byte(`<table><tr :for="_, row := range Rows"><td :for="_, c := range Columns">{{ CellOf(c, row) }}</td></tr></table>`)},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	return e, &drawn
}

func reuseVisit(t testing.TB, e *Engine, who string, page any) (string, *Session) {
	t.Helper()
	s, _ := newSession(e, page)
	html, err := s.renderRoot(context.WithValue(context.Background(), reuseWho{}, who))
	if err != nil {
		t.Fatal(err)
	}
	return html, s
}

func reuseRows(n int) []*reuseRow {
	var rows []*reuseRow
	for i := range n {
		rows = append(rows, &reuseRow{ID: i, State: fmt.Sprint("state ", i)})
	}
	return rows
}

const reuseTable = `<ReuseTable :rows="Rows"><slot:column label="a" v-slot="{ row }">%s</slot:column></ReuseTable>`

func calmly(t *testing.T) {
	was := verifyTracking // which draws each again
	verifyTracking = false
	t.Cleanup(func() { verifyTracking = was })
}

// What was drawn for one visitor is there for the next, who has other Go
// values that say the same.
func TestDrawnOnceForEveryone(t *testing.T) {
	calmly(t)
	for what, page := range map[string]string{
		"a Pure table":    fmt.Sprintf(reuseTable, `<ReuseChip :text="row.State" />`),
		"a range's items": `<ul><li :for="_, r := range Rows"><ReuseChip :text="r.State">{{ r.ID }}</ReuseChip></li></ul>`,
	} {
		e, drawn := reuseEngine(t, 0, page)
		first, _ := reuseVisit(t, e, "ann", &reusePage{Rows: reuseRows(5)})
		reuseVisit(t, e, "bob", &reusePage{Rows: reuseRows(5)})
		if n := drawn.Load(); n != 10 {
			t.Errorf("%s: drew %d chips for two, want 10: the second drawing is the one kept", what, n)
		}
		drawn.Store(0)
		third, s := reuseVisit(t, e, "cy", &reusePage{Rows: reuseRows(5)})
		if n := drawn.Load(); n != 0 || sameSession(third) != sameSession(first) {
			t.Errorf("%s: drew %d chips again\n got %s\nwant %s", what, n, third, first)
		}
		// One row changed: that one alone is drawn.
		rows := reuseRows(5)
		rows[2].State = "new"
		got, _ := reuseVisit(t, e, "di", &reusePage{Rows: rows})
		if n := drawn.Load(); n != 1 || !strings.Contains(got, "<b>new") {
			t.Errorf("%s: drew %d chips for a changed row, want 1: %s", what, n, got)
		}
		// And what came from the store goes on as any page.
		b := newBrowser()
		b.apply(t, s.Render().Trees)
		b.taken(t, s, s.Event(context.Background(), "Tick", nil))
	}
}

// What differs between visitors is never another's.
func TestDrawingsAreNotMixed(t *testing.T) {
	calmly(t)
	cell := `<ReuseChip :text="row.State" />{{ Hello(row.State) }}<i :if='may("x")'>secret {{ row.ID }}</i><u>{{ Mode }}</u>`
	for _, page := range []string{fmt.Sprintf(reuseTable, cell), `<div>{{ Who }}<ul><li :for="_, r := range Rows"><ReuseChip :text="r.State" />{{ Hello(r.State) }}<i :if='may("x")'>secret {{ r.ID }}</i><u>{{ Mode }}</u></li></ul></div>`} {
		e, _ := reuseEngine(t, 0, page)
		off, _ := reuseEngine(t, -1, page)
		var wg sync.WaitGroup
		for i := range 8 {
			wg.Go(func() {
				for j := range 30 {
					who := []string{"admin", "ann", "bob"}[(i+j)%3]
					p := func() *reusePage { return &reusePage{Rows: reuseRows(4), Who: who, Mode: fmt.Sprint(j % 2)} }
					got, _ := reuseVisit(t, e, who, p())
					want, _ := reuseVisit(t, off, who, p())
					if got = sameSession(got); got != sameSession(want) {
						t.Errorf("%s got %s\nwant %s", who, got, want)
						return
					}
					if strings.Contains(got, "secret") != (who == "admin") {
						t.Errorf("%s sees %s", who, got)
						return
					}
				}
			})
		}
		wg.Wait()
	}
}

// sameSession is a page without what names its session.
func sameSession(html string) string {
	if _, rest, ok := strings.Cut(html, "<p>"); ok {
		return rest
	}
	return html
}

// A method of an app's type may read the clock: what calls one is drawn
// each time, unless the type says it reads nothing else.
func TestDrawingsThatMayChangeAreNotKept(t *testing.T) {
	calmly(t)
	e, drawn := reuseEngine(t, 0, fmt.Sprintf(reuseTable, `<ReuseChip :text="row.State" />{{ row.Age }}`))
	for i := range 4 {
		reuseClock.Store(int64(i))
		if got, _ := reuseVisit(t, e, "ann", &reusePage{Rows: reuseRows(2)}); !strings.Contains(got, fmt.Sprint("age ", i)) {
			t.Errorf("at %d: %s", i, got)
		}
	}
	if n := drawn.Load(); n != 8 {
		t.Errorf("drew %d chips, want 8", n)
	}

	e, drawn = reuseEngine(t, 0, fmt.Sprintf(reuseTable, `<ReuseChip text="calm" />{{ row.Calm.Twice }}{{ row.At.Year }}`))
	for range 4 {
		if got, _ := reuseVisit(t, e, "ann", &reusePage{Rows: []*reuseRow{{Calm: calmRow{ID: 4}}}}); !strings.Contains(got, "</b>81</td>") {
			t.Error(got)
		}
	}
	if n := drawn.Load(); n != 2 {
		t.Errorf("drew %d chips of a Pure row, want 2", n)
	}
}

// And a click elsewhere draws it again, though the table's fields stay:
// what the method says may have changed. With every render checked.
func TestClockInACellIsDrawnForEachEvent(t *testing.T) {
	e, _ := reuseEngine(t, 0, fmt.Sprintf(reuseTable, `<ReuseChip :text="row.State" />{{ row.Age }}<i :if="row.ID == N">this</i>`))
	reuseClock.Store(10)
	_, s := reuseVisit(t, e, "ann", &reusePage{Rows: reuseRows(3), N: -1})
	b := newBrowser()
	b.apply(t, s.Render().Trees)
	for i := range 4 {
		reuseClock.Store(int64(20 + i))
		b.taken(t, s, s.Event(context.Background(), "Tick", nil))
		seen(t, s, fmt.Sprint("age ", 20+i))
	}
}

// A component in a cell may ask about the visitor: its answer is checked
// like the page's own.
func TestComponentInACellAsksAboutTheVisitor(t *testing.T) {
	page := fmt.Sprintf(reuseTable, `<ReuseGate>{{ row.ID }}</ReuseGate>`)
	e, _ := reuseEngine(t, 0, page)
	for _, line := range e.Untracked() {
		if strings.Contains(line, "ReuseTable") || strings.Contains(line, "a slot that") {
			t.Error(line)
		}
	}
	for i := range 9 {
		who := []string{"admin", "ann"}[i%2]
		if got, _ := reuseVisit(t, e, who, &reusePage{Rows: reuseRows(2)}); strings.Contains(got, "<q>") != (who == "admin") {
			t.Errorf("%s: %s", who, got)
		}
	}
}

// Cells first drawn by an event, and found then to be no one else's, are
// drawn the same in the check that follows.
func TestCellsFirstDrawnByAnEvent(t *testing.T) {
	e, _ := reuseEngine(t, 0, `<div :if="N > 0">`+fmt.Sprintf(reuseTable, `<ReuseGate>{{ Of(row) }}</ReuseGate>`)+`</div>`)
	_, s := reuseVisit(t, e, "admin", &reusePage{Rows: reuseRows(2)})
	b := newBrowser()
	b.apply(t, s.Render().Trees)
	for range 3 {
		b.taken(t, s, s.Event(context.Background(), "Tick", nil))
	}
}

// A call given a row of the page is not made for another page: that row
// is still the first one's, which goes on changing it.
func TestCallsOfAPagesRowsAreNotShared(t *testing.T) {
	calmly(t)
	e, _ := reuseEngine(t, 0, fmt.Sprintf(reuseTable, `<ReuseChip :text="row.State" />{{ Of(row) }}`))
	rows := reuseRows(2)
	for range 3 {
		reuseVisit(t, e, "ann", &reusePage{Rows: rows, Who: "ann"})
	}
	rows[0].State = "changed"
	if got, _ := reuseVisit(t, e, "bob", &reusePage{Rows: reuseRows(2), Who: "bob"}); !strings.Contains(got, "bobstate 0") || strings.Contains(got, "ann") {
		t.Error(got)
	}
	for i := range e.reuse.shards {
		if n := len(e.reuse.shards[i].by); n != 0 {
			t.Errorf("%d drawings kept with another page's rows", n)
		}
	}
}

// One given a time of the row is, with a time of its own.
func TestCallsOfATimeAreShared(t *testing.T) {
	calmly(t)
	e, drawn := reuseEngine(t, 0, fmt.Sprintf(reuseTable, `<ReuseChip :text="row.State" />{{ Year(row.Seen) }}`))
	rows := func(year int) []*reuseRow {
		at := time.Date(year, 1, 1, 0, 0, 0, 0, time.UTC)
		return []*reuseRow{{State: "s", Seen: &at}}
	}
	first := rows(2020)
	for range 3 {
		reuseVisit(t, e, "ann", &reusePage{Rows: first})
	}
	if n := drawn.Load(); n != 2 {
		t.Errorf("drew %d chips, want 2", n)
	}
	*first[0].Seen = first[0].Seen.AddDate(5, 0, 0)
	for year, rows := range map[int][]*reuseRow{2020: rows(2020), 2025: first, 2030: rows(2030)} {
		if got, _ := reuseVisit(t, e, "bob", &reusePage{Rows: rows}); !strings.Contains(got, fmt.Sprint("</b>", year)) {
			t.Errorf("%d: %s", year, got)
		}
	}
}

// A table that can't be shared doesn't keep the others from it.
func TestOneTableDoesNotSpoilAnother(t *testing.T) {
	calmly(t)
	e, drawn := reuseEngine(t, 0, fmt.Sprintf(reuseTable, `{{ Of(row) }}`)+fmt.Sprintf(reuseTable, `<ReuseChip :text="row.State" />`))
	for range 3 {
		reuseVisit(t, e, "ann", &reusePage{Rows: reuseRows(2)})
	}
	bodies := 0
	for i := range e.reuse.shards {
		for _, el := range e.reuse.shards[i].by {
			if strings.HasPrefix(el.Value.(*reused).html, "<table") {
				bodies++
			}
		}
	}
	if n := drawn.Load(); n != 4 || bodies != 1 {
		t.Errorf("drew %d chips, want 4, and kept %d tables, want 1", n, bodies)
	}
}

// A test of a page says when something used again shouldn't be.
func TestWrongReuseIsFound(t *testing.T) {
	n := 0
	e, err := New(Config{
		PureFuncs: template.FuncMap{"count": func(s string) string { n++; return fmt.Sprint(s, n) }},
		Templates: fstest.MapFS{
			"reuse_page.html":            {Data: []byte(`<script setup>import ReuseChip from "./components/reuse_chip"</script><ul><li :for="_, r := range Rows"><ReuseChip :text="r.State" /></li></ul>`)},
			"components/reuse_chip.html": {Data: []byte(`<b>{{ count(Text) }}</b>`)},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	// count says another thing each time, so no two drawings are the same,
	// and the third, which would use the second, fails.
	for i := range 3 {
		s, _ := newSession(e, &reusePage{Rows: reuseRows(1)})
		_, err = s.renderRoot(context.Background())
		if i < 2 && err != nil {
			t.Fatal(err)
		}
	}
	if err == nil || !strings.Contains(err.Error(), "differs now") {
		t.Errorf("error %v", err)
	}
}

// What is kept stays within its limit, and goes when no one asks for it.
func TestDrawingMemory(t *testing.T) {
	u := newReuse(16 * 10_000)
	html := strings.Repeat("x", 1000)
	for i := range 1000 {
		k, _ := (reuseKey{}).with(i)
		u.put(&reused{key: k, html: html})
	}
	size, n := 0, 0
	for i := range u.shards {
		size += u.shards[i].size
		n += len(u.shards[i].by)
		if u.shards[i].order.Len() != len(u.shards[i].by) {
			t.Error("the order and the index differ")
		}
	}
	if size > 16*10_000 || n < 80 {
		t.Errorf("%d bytes in %d drawings", size, n)
	}
	u.put(&reused{key: reuseKey{1, 1}, html: strings.Repeat("x", 9000)})
	if u.get(reuseKey{1, 1}) != nil {
		t.Error("one drawing took most of a shard")
	}
	u.sweep(time.Now().Add(time.Minute))
	for i := range u.shards {
		if len(u.shards[i].by) != 0 || u.shards[i].size != 0 {
			t.Errorf("after the sweep: %d", u.shards[i].size)
		}
	}
	// Every drawing of a big page is kept the second time.
	for range 2 {
		n = 0
		for i := range 3000 {
			if k, _ := (reuseKey{}).with(i); u.again(k) {
				n++
			}
		}
	}
	if n < 2990 {
		t.Errorf("%d of 3000 drawings met again", n)
	}
	if newReuse(-1) != nil || newReuse(0) == nil {
		t.Error("DrawingMemory")
	}
}
