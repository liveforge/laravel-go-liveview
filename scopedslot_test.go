package live

import (
	"bytes"
	"context"
	"log/slog"
	"reflect"
	"strings"
	"testing"
	"testing/fstest"
)

// ScopedCell is what a ScopedTable's column passes its content, as
// Vue's <slot :row :index :last> (#137).
type ScopedCell struct {
	Row   any  `live:"row" of:"Rows"` // an element of the table's :rows
	Index int  `live:"index"`
	Last  bool `live:"last"`
}

type ScopedCol struct {
	Label string
	Cell  Slot[ScopedCell]
}

type ScopedTable struct {
	Component
	Rows []Order
	Cols []ScopedCol
	Note Slot[Order] `live:"order"` // one prop: the value itself
}

func (t *ScopedTable) CellOf(row Order, i int) ScopedCell {
	return ScopedCell{Row: row, Index: i, Last: i == len(t.Rows)-1}
}

var _ = Register[ScopedTable]()

type scopedPage struct{ Rows []Order }

func (p *scopedPage) Template() string { return "scoped" }

func (p *scopedPage) Add(context.Context) error {
	p.Rows = append(p.Rows, Order{3, "9"})
	return nil
}

var scopedFiles = map[string]string{
	"components/scoped_table.html": `<table>{{range $i, $row := .Rows}}<tr>{{range $.Cols}}<td>{{.Cell.Render ($.CellOf $row $i)}}</td>{{end}}</tr>{{end}}</table>{{if .Note.Given}}<p>{{.Note.Render (index .Rows 0)}}</p>{{end}}`,
	"components/if_card.html":      string(ifFiles["components/if_card.html"].Data),
	"scoped.html": `<script setup>import ScopedTable from "./components/scoped_table"; import IfCard from "./components/if_card"</script>
<ScopedTable :rows="Rows">
  <slot:col label="#" v-slot="{ index, last }">{{ index + 1 }}{{ if last }}.{{ end }}</slot:col>
  <slot:col label="ID" v-slot="{ row: r }">#{{ r.ID }}</slot:col>
  <slot:col label="Whole" v-slot="cell">{{ cell.Row.Total }}/{{ cell.Index }}</slot:col>
  <slot:col label="Old" as="o">o{{ o.ID }}</slot:col>
  <slot:col label="Nested" v-slot="{ row }"><IfCard><slot:title>T{{ row.ID }}</slot:title>c</IfCard></slot:col>
  <slot:note v-slot="{ order }">first {{ order.Total }}</slot:note>
</ScopedTable>`,
}

func TestScopedSlots(t *testing.T) {
	e, err := engineWith(t, scopedFiles)
	if err != nil {
		t.Fatal(err)
	}
	s, _ := newSession(e, &scopedPage{Rows: []Order{{1, "5"}, {2, "7"}}})
	b := newBrowser()
	b.apply(t, s.Render().Trees)
	check := func(when string, want ...string) {
		t.Helper()
		out, err := s.renderRoot(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		got := stripMarkers(out)
		for _, w := range want {
			if !strings.Contains(got, w) {
				t.Errorf("%s: missing %s in\n%s", when, w, got)
			}
		}
	}
	check("first",
		`<tr><td>1</td><td>#1</td><td>5/0</td><td>o1</td><td><div class="card"><h2>T1</h2>c</div></td></tr>`,
		`<tr><td>2.</td><td>#2</td><td>7/1</td><td>o2</td><td><div class="card"><h2>T2</h2>c</div></td></tr>`,
		`<p>first 5</p>`,
	)
	p := s.Event(context.Background(), "Add", nil)
	if p.Error != "" {
		t.Fatal(p.Error)
	}
	b.apply(t, p.Trees)
	b.same(t, s)
	check("after Add", `<td>2</td><td>#2</td>`, `<td>3.</td><td>#3</td><td>9/2</td><td>o3</td>`)
}

func TestScopedSlotMistakes(t *testing.T) {
	for src, want := range map[string]string{
		`<ScopedTable><slot:col v-slot="{ rows }">x</slot:col></ScopedTable>`:                   `the col slot has no prop rows (did you mean row?); it has row, index, last`,
		`<ScopedTable><slot:note v-slot="{ order }">{{ order.Totl }}</slot:note></ScopedTable>`: `has no field or method Totl (did you mean Total?)`,
		`<ScopedTable><slot:note v-slot="o">{{ o.Totl }}</slot:note></ScopedTable>`:             `has no field or method Totl`,
		`<ScopedTable><slot:col as="o" v-slot="{ row }">x</slot:col></ScopedTable>`:             `as and v-slot both name the slot's value; keep v-slot`,
		`<ScopedTable><slot:col v-slot="{ }">x</slot:col></ScopedTable>`:                        `names no props`,
		`<ScopedTable><slot:col v-slot="{ row, row }">x</slot:col></ScopedTable>`:               `row is named twice`,
		`<ScopedTable><slot:col v-slot="row.x">x</slot:col></ScopedTable>`:                      `write v-slot="{ row }"`,
		`<Table><slot:col v-slot="{ row }">x</slot:col></Table>`:                                `the col slot names no props`,
		`<IfCard><slot:title v-slot="{ row }">x</slot:title></IfCard>`:                          `IfCard's title slot passes no value`,
		`<IfCard v-slot="{ row }">x</IfCard>`:                                                   `IfCard's children are a live.Node`,
	} {
		files := map[string]string{
			"components/scoped_table.html": scopedFiles["components/scoped_table.html"],
			"components/table.html":        tableFiles["components/table.html"],
			"components/if_card.html":      scopedFiles["components/if_card.html"],
			"scoped.html": `<script setup>import ScopedTable from "./components/scoped_table"; import Table from "./components/table"; import IfCard from "./components/if_card"</script>
<div>` + src + `</div><ScopedTable /><Table /><IfCard />`,
		}
		_, err := engineWith(t, files)
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: want %q, got %v", src, want, err)
		}
	}
	// A slot without named props is taken whole with v-slot, as with as.
	files := map[string]string{
		"components/table.html": tableFiles["components/table.html"],
		"scoped.html":           `<script setup>import Table from "./components/table"</script><Table :rows="Rows"><slot:col label="ID" v-slot="o">#{{ o.ID }}</slot:col></Table>`,
	}
	e, err := engineWith(t, files)
	if err != nil {
		t.Fatal(err)
	}
	s, _ := newSession(e, &scopedPage{Rows: []Order{{4, "1"}}})
	if out, err := s.renderRoot(context.Background()); err != nil || !strings.Contains(out, "<td>#4</td>") {
		t.Errorf("whole: %v\n%s", err, out)
	}
}

func TestParseVSlot(t *testing.T) {
	for in, want := range map[string]string{
		`{ row, index }`:    `{ row: $row, index: $index }`,
		`{row: level}`:      `{ row: $level }`,
		`{ row: $r, last }`: `{ row: $r, last: $last }`,
		`cell`:              `$cell`,
		` $cell `:           `$cell`,
		`{ row, }`:          `{ row: $row }`,
	} {
		if got := templateVSlot(in); got != want {
			t.Errorf("%s: %s, want %s", in, got, want)
		}
	}
}

// A prop of:"Rows" is typed from what the caller passes as :rows: what
// the content reads of it is checked when the owner's type is known
// (#137).
func TestTypedSlotProps(t *testing.T) {
	load := func(src string) (*Engine, error) {
		t.Helper()
		fsys := fstest.MapFS{
			"components/scoped_table.html": {Data: []byte(scopedFiles["components/scoped_table.html"])},
			"scoped.html": {Data: []byte(`<script setup>import ScopedTable from "./components/scoped_table"</script>
<ScopedTable :rows="Rows">` + src + `</ScopedTable>`)},
		}
		return New(Config{Templates: fsys, Dev: true})
	}
	for src, want := range map[string]string{
		`<slot:col v-slot="{ row }">{{ row.Nmae }}</slot:col>`:              `scoped.html:2: <x-slot:col>: row.Nmae: row is a live.Order, an element of Rows: Order has no field or method Nmae`,
		`<slot:col v-slot="{ row: o }">{{ o.Totl }}</slot:col>`:             `o.Totl: row is a live.Order, an element of Rows: Order has no field or method Totl (did you mean Total?)`,
		`<slot:col v-slot="cell">{{ cell.Row.Totl }}</slot:col>`:            `cell.Row.Totl: row is a live.Order`,
		`<slot:col as="o">{{ o.Totl }}</slot:col>`:                          `o.Totl: row is a live.Order`,
		`<slot:col v-slot="{ row }">{{ row.Total }}{{ row.ID }}</slot:col>`: ``,
		`<slot:col v-slot="{ index }">{{ index }}</slot:col>`:               ``,
	} {
		e, err := load(src)
		if err == nil {
			err = e.checkHandlers(&scopedPage{})
		}
		switch {
		case want == "" && err != nil:
			t.Errorf("%s: %v", src, err)
		case want != "" && (err == nil || !strings.Contains(err.Error(), want)):
			t.Errorf("%s: want %q, got %v", src, want, err)
		}
	}

	// In a component's own template, checked when templates load (Dev
	// logs it and shows it on the page).
	var buf bytes.Buffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, nil)))
	t.Cleanup(func() { slog.SetDefault(old) })
	New(Config{Dev: true, Templates: fstest.MapFS{
		"components/scoped_table.html": {Data: []byte(scopedFiles["components/scoped_table.html"])},
		"components/order_list.html": {Data: []byte(`<script setup>import ScopedTable from "./scoped_table"</script>
<div><ScopedTable :rows="Orders"><slot:col v-slot="{ row }">{{ row.Nmae }}</slot:col></ScopedTable></div>`)},
	}})
	if !strings.Contains(buf.String(), "row.Nmae: row is a live.Order, an element of Orders") {
		t.Errorf("in a component: %s", buf.String())
	}

	// of names a slice of the component.
	type badCell struct {
		Row any `live:"row" of:"Rws"`
	}
	type badCol struct{ Cell Slot[badCell] }
	type BadTable struct {
		Component
		Rows []Order
		Cols []badCol
	}
	if _, err := describe(reflect.TypeFor[BadTable]()); err == nil || !strings.Contains(err.Error(), `the col slot's prop row is of:"Rws", which must name a slice field of BadTable`) {
		t.Errorf("bad of: %v", err)
	}
}

type OrderList struct {
	Component
	Orders []Order
}

var _ = Register[OrderList]()
