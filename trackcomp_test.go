package live

import (
	"bytes"
	"context"
	"fmt"
	"html/template"
	"log"
	"os"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"testing/fstest"
)

type Cell struct {
	Component
	V        string
	Children Node
}

type Stamp struct {
	Component
	V string
}

func (s *Stamp) Init(ctx context.Context) error { return nil }

var (
	_ = Register[Cell]()
	_ = Register[Stamp]()
)

type cellRow struct {
	ID   int
	Name string
}

type cellTable struct {
	Rows []cellRow
	Open bool
}

func (p *cellTable) Template() string                      { return "cells" }
func (p *cellTable) Toggle(ctx context.Context) error      { p.Open = !p.Open; return nil }
func (p *cellTable) Edit(ctx context.Context, i int) error { p.Rows[i].Name = "changed"; return nil }

// A row that draws a pure component is kept while its props and slot
// contents stay the same: the component isn't drawn again.
func TestPureComponentRowsKept(t *testing.T) {
	var ticks atomic.Int64
	fsys := fstest.MapFS{
		"cells.html": {Data: []byte(`<script setup>import Cell from "./components/cell"; import Stamp from "./components/stamp"</script>` +
			`<p>{{if .Open}}open{{end}}</p><table>{{range .Rows}}<tr id="r{{.ID}}"><Cell :v=".Name"><i>{{.ID}}</i></Cell></tr>{{end}}</table>` +
			`<div>{{range .Rows}}<Stamp :v=".Name" />{{end}}</div>`)},
		"components/cell.html":  {Data: []byte(`<td>{{tick .V}}{{.Children}}</td>`)},
		"components/stamp.html": {Data: []byte(`<s>{{.V}}</s>`)},
	}
	e, err := New(Config{Templates: fsys, PureFuncs: template.FuncMap{"tick": func(s string) string { ticks.Add(1); return s }}})
	if err != nil {
		t.Fatal(err)
	}
	page := &cellTable{}
	for i := 0; i < 20; i++ {
		page.Rows = append(page.Rows, cellRow{ID: i, Name: fmt.Sprint("row ", i)})
	}
	s, _ := newSession(e, page)
	s.renderRoot(context.Background())
	b := newBrowser()
	b.apply(t, s.Render().Trees)

	verifyTracking = false // its full render would draw every cell again
	defer func() { verifyTracking = true }()
	ticks.Store(0)
	p := s.Event(context.Background(), "Toggle", nil)
	b.apply(t, p.Trees)
	if n := ticks.Load(); n != 0 {
		t.Errorf("a toggle drew %d cells again", n)
	}
	ticks.Store(0)
	p = s.Event(context.Background(), "Edit", map[string]any{"$args": []any{7.0}})
	b.apply(t, p.Trees)
	if n := ticks.Load(); n != 1 {
		t.Errorf("an edit of one row drew %d cells", n)
	}
	b.same(t, s)

	report := strings.Join(e.Untracked(), "\n")
	if !strings.Contains(report, "draws <Stamp>, which has an Init hook") {
		t.Errorf("report: %s", report)
	}
	if strings.Contains(report, "<Cell>") || strings.Contains(report, "slotDot") {
		t.Errorf("Cell reported: %s", report)
	}
}

type Tag struct {
	Component
	Label string
}

type Shout struct {
	Component
	Label string
}

func (s *Shout) Loud() string { return strings.ToUpper(s.Label) }

var (
	_ = Register[Tag]()
	_ = Register[Shout]()
)

type cellPage struct {
	Rows   []cellRow
	Suffix string
	Open   bool
}

func (p *cellPage) Template() string                 { return "cellpage" }
func (p *cellPage) Toggle(ctx context.Context) error { p.Open = !p.Open; return nil }
func (p *cellPage) Rename(ctx context.Context) error { p.Suffix += "!"; return nil }

// What a slot reads of the page, and a pure component inside a pure
// component, still redraw the row when they change.
func TestPureComponentSlotsFollowTheirReads(t *testing.T) {
	fsys := fstest.MapFS{
		"cellpage.html": {Data: []byte(`<script setup>import Cell from "./components/cell"; import Shout from "./components/shout"</script>` +
			`<p>{{if .Open}}open{{end}}</p><table>{{range .Rows}}<tr id="r{{.ID}}"><Cell :v=".Name"><i>{{.ID}}{{$.Suffix}}</i></Cell></tr>{{end}}</table>` +
			`<ul>{{range .Rows}}<li id="s{{.ID}}"><Shout :label=".Name" /></li>{{end}}</ul>`)},
		"components/cell.html":  {Data: []byte(`<script setup>import Tag from "./tag"</script><td><Tag :label=".V" />{{.Children}}</td>`)},
		"components/tag.html":   {Data: []byte(`<em>{{.Label}}</em>`)},
		"components/shout.html": {Data: []byte(`<b>{{.Loud}}</b>`)},
	}
	e, err := New(Config{Templates: fsys})
	if err != nil {
		t.Fatal(err)
	}
	page := &cellPage{Suffix: "x"}
	for i := 0; i < 5; i++ {
		page.Rows = append(page.Rows, cellRow{ID: i, Name: fmt.Sprint("row ", i)})
	}
	s, _ := newSession(e, page)
	s.renderRoot(context.Background())
	b := newBrowser()
	b.apply(t, s.Render().Trees)
	for _, ev := range []string{"Toggle", "Rename", "Toggle", "Rename"} {
		p := s.Event(context.Background(), ev, nil)
		if p.Error != "" {
			t.Fatalf("%s: %s", ev, p.Error)
		}
		b.apply(t, p.Trees)
		b.same(t, s)
	}
	if !strings.Contains(b.html("c0"), "<i>4x!!</i>") {
		t.Errorf("the slot didn't follow $.Suffix: %s", b.html("c0"))
	}
	report := strings.Join(e.Untracked(), "\n")
	if !strings.Contains(report, "draws <Shout>, which calls its method Loud") || strings.Contains(report, "<Cell>") {
		t.Errorf("report: %s", report)
	}
}

// The report is quiet unless asked for, sorted and listed once, and a
// component's script props don't keep its row from being skipped.
func TestUntrackedReport(t *testing.T) {
	var logged bytes.Buffer
	log.SetOutput(&logged)
	defer log.SetOutput(os.Stderr)
	for _, report := range []bool{false, true} {
		logged.Reset()
		fsys := scriptFS(sparklineHTML)
		fsys["tally.html"] = &fstest.MapFile{Data: []byte(`<b>{{.N}}{{if .N}}<i>{{who}}</i>{{end}}<u>{{who}}</u></b>`)}
		e, err := New(Config{Templates: fsys, Dev: true, ReportUntracked: report,
			ContextFuncs: func(context.Context) template.FuncMap {
				return template.FuncMap{"who": func() string { return "x" }}
			}})
		if err != nil {
			t.Fatal(err)
		}
		for range 3 {
			if _, err := e.render(&sparkPage{Sales: []float64{1, 2}}); err != nil {
				t.Fatal(err)
			}
		}
		list := e.Untracked()
		if len(list) == 0 || !slices.IsSorted(list) || len(slices.Compact(slices.Clone(list))) != len(list) {
			t.Fatalf("list %q", list)
		}
		if u := strings.Join(list, "\n"); strings.Contains(u, "lvProps") || strings.Contains(u, "spark.html") {
			t.Errorf("the sparkline rows are reported: %s", u)
		}
		if n := strings.Count(logged.String(), "template parts draw again"); report && n != 1 || !report && n != 0 {
			t.Errorf("report %v logged %d times: %s", report, n, logged.String())
		}
	}
}
