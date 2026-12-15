package live

import (
	"context"
	"strings"
	"testing"
)

type Order struct {
	ID    int
	Total string
}

type Table struct {
	Component
	Rows    []Order
	Cols    []Col
	Caption Slot[int]
}

type Col struct {
	Label string
	Wide  bool
	Cell  Slot[Order]
}

var _ = Register[Table]()

type ledger struct {
	Orders []Order
	Cur    string
}

func (p *ledger) Template() string { return "ledger" }

var tableFiles = map[string]string{
	"components/table.html": `<table>{{if .Caption.Given}}<caption>{{.Caption.Render (len .Rows)}}</caption>{{end}}<tr>{{range .Cols}}<th{{if .Wide}} class="wide"{{end}}>{{.Label}}</th>{{end}}</tr>{{range $row := .Rows}}<tr>{{range $.Cols}}<td>{{.Cell.Render $row}}</td>{{end}}</tr>{{end}}</table>`,
	"ledger.html": `<script setup>import Table from "./components/table"</script><Table :rows=".Orders">
<slot:col label="ID" as="$o">#{{$o.ID}}</slot:col>
<slot:col label="Total" wide as="$o">{{.Cur}}{{$o.Total}}</slot:col>
<slot:caption>{{$it}} orders</slot:caption>
</Table>`,
}

func TestValueSlots(t *testing.T) {
	e, err := engineWith(t, tableFiles)
	if err != nil {
		t.Fatal(err)
	}
	s, _ := newSession(e, &ledger{Orders: []Order{{1, "5"}, {2, "7"}}, Cur: "$"})
	html, err := s.renderRoot(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	want := `<table><caption>2 orders</caption><tr><th>ID</th><th class="wide">Total</th></tr><tr><td>#1</td><td>$5</td></tr><tr><td>#2</td><td>$7</td></tr></table>`
	if !strings.Contains(html, want) {
		t.Fatalf("want\n%s\nin\n%s", want, html)
	}
	// Renders again with the caller's new data.
	s.Render()
	page := s.page.(*ledger)
	page.Orders = append(page.Orders, Order{3, "9"})
	page.Cur = "€"
	b := newBrowser()
	b.apply(t, s.Render().Trees)
	if got := b.html("c0"); !strings.Contains(got, "<td>#3</td><td>€9</td>") || strings.Count(got, "<th") != 2 {
		t.Fatalf("again: %s", got)
	}
}

func TestValueSlotErrors(t *testing.T) {
	for src, want := range map[string]string{
		`<Table><slot:col lable="ID">x</slot:col></Table>`:                            `the slot's rows have no field Lable (did you mean label?)`,
		`<Table><slot:col as="o-x">x</slot:col></Table>`:                              `name a variable, like as="$row"`,
		`<Table><slot:caption>a</slot:caption><slot:caption>b</slot:caption></Table>`: `caption takes one`,
		`<Table><slot:col as="$o">{{$o.Totl}}</slot:col></Table>`:                     `$o.Totl: Order has no field or method Totl (did you mean Total?)`,
		`<Table><slot:colx>x</slot:colx></Table>`:                                     `has no slot "colx" (`,
	} {
		files := map[string]string{"components/table.html": tableFiles["components/table.html"], "ledger.html": `<script setup>import Table from "./components/table"</script>` + src}
		_, err := engineWith(t, files)
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s:\n  got  %v\n  want %s", src, err, want)
		}
	}
}

type goLedger struct {
	Orders []Order
	Cols   []Col
}

func (p *goLedger) Template() string { return "goledger" }

// A repeated slot's rows can come from Go as a prop instead of tags.
func TestARepeatedSlotTakesItsRowsAsAProp(t *testing.T) {
	e, err := engineWith(t, map[string]string{
		"components/table.html": tableFiles["components/table.html"],
		"goledger.html":         `<script setup>import Table from "./components/table"</script><Table :rows=".Orders" :cols=".Cols" />`,
	})
	if err != nil {
		t.Fatal(err)
	}
	s, _ := newSession(e, &goLedger{Orders: []Order{{1, "5"}}, Cols: []Col{{Label: "ID"}, {Label: "Total", Wide: true}}})
	html, err := s.renderRoot(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if want := `<tr><th>ID</th><th class="wide">Total</th></tr><tr><td></td><td></td></tr>`; !strings.Contains(html, want) {
		t.Fatalf("want\n%s\nin\n%s", want, html)
	}
}
