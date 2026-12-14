package live

import (
	"context"
	"fmt"
	"html/template"
	"strings"
	"sync/atomic"
	"testing"
	"testing/fstest"
)

type Meter struct {
	LiveComponent
	Label string
	N     int
}

func (m *Meter) Inc(ctx context.Context) error { m.N++; return nil }

type Clocked struct {
	LiveComponent
	N int
}

func (c *Clocked) Now() string { return "now" }

var (
	_ = Register[Meter]()
	_ = Register[Clocked]()
)

type meterPage struct {
	Label string
	Hits  int
}

func (p *meterPage) Template() string                  { return "meters" }
func (p *meterPage) Hit(ctx context.Context) error     { p.Hits++; return nil }
func (p *meterPage) Relabel(ctx context.Context) error { p.Label += "!"; return nil }

// A live child whose props and state are what the browser holds isn't
// drawn again when its parent is.
func TestLiveChildHeld(t *testing.T) {
	var ticks atomic.Int64
	fsys := fstest.MapFS{
		"meters.html": {Data: []byte(`<script setup>import Meter from "./components/meter"; import Clocked from "./components/clocked"</script>` +
			`<p>{{.Hits}}</p><Meter :label=".Label" /><Clocked />`)},
		"components/meter.html":   {Data: []byte(`<div>{{tick .Label}}: {{.N}} <button @click="Inc">+</button></div>`)},
		"components/clocked.html": {Data: []byte(`<div>{{.Now}} {{.N}}</div>`)},
	}
	e, err := New(Config{Templates: fsys, PureFuncs: template.FuncMap{"tick": func(s string) string { ticks.Add(1); return s }}})
	if err != nil {
		t.Fatal(err)
	}
	if u := strings.Join(e.Untracked(), "\n"); !strings.Contains(u, "<Clocked>: draws again with its parent: it calls its method Now") || strings.Contains(u, "<Meter>") {
		t.Errorf("report:\n%s", u)
	}
	page := &meterPage{Label: "a"}
	s, _ := newSession(e, page)
	s.renderRoot(context.Background())
	b := newBrowser()
	b.apply(t, s.Render().Trees)
	ctx := context.Background()

	event := func(name string) Patch {
		t.Helper()
		p := s.Event(ctx, name, nil)
		if p.Error != "" {
			t.Fatal(p.Error)
		}
		b.apply(t, p.Trees)
		return p
	}

	// Checked against a full render after each event: held is right.
	event("Hit")
	event("Relabel")
	p := s.ComponentEvent(ctx, "c1", "Inc", nil)
	b.apply(t, p.Trees)
	event("Hit")
	if h := b.html("c1"); !strings.Contains(h, "a!: 1") {
		t.Fatalf("meter: %s", h)
	}

	verifyTracking = false // its full render draws every child again
	defer func() { verifyTracking = true }()
	ticks.Store(0)
	p = event("Hit")
	if n := ticks.Load(); n != 0 {
		t.Errorf("a parent's render drew the unchanged meter %d times", n)
	}
	for _, te := range p.Trees {
		if te.ID == "c1" {
			t.Errorf("the held meter was sent: %s", jsonOf(p.Trees))
		}
	}
	p = event("Relabel")
	if n := ticks.Load(); n != 1 {
		t.Errorf("a new prop drew the meter %d times, want 1", n)
	}
	if h := b.html("c1"); !strings.Contains(h, "a!!: 1") {
		t.Fatalf("meter: %s", h)
	}
	// Its own event, then the parent's: the browser holds the new state.
	b.apply(t, s.ComponentEvent(ctx, "c1", "Inc", nil).Trees)
	ticks.Store(0)
	event("Hit")
	if n := ticks.Load(); n != 0 {
		t.Errorf("after its own event, the parent drew the meter %d times", n)
	}
	if h := b.html("c1"); !strings.Contains(h, "a!!: 2") {
		t.Fatalf("meter: %s", h)
	}
}

// A live component's template is checked for unknown fields at load.
type metersPage struct{}

func (metersPage) Template() string { return "meters" }

func TestLiveComponentFieldsChecked(t *testing.T) {
	e, err := New(Config{Dev: true, Templates: fstest.MapFS{
		"meters.html":           {Data: []byte(`<script setup>import Meter from "./components/meter"</script><Meter />`)},
		"components/meter.html": {Data: []byte(`<div>{{.Nn}}</div>`)},
	}})
	if err != nil {
		t.Fatal(err)
	}
	s, _ := newSession(e, &metersPage{})
	if _, err := s.renderRoot(context.Background()); err == nil || !strings.Contains(err.Error(), "Nn") {
		t.Fatalf("render = %v", err)
	}
}

type Loader struct {
	LiveComponent
	ID     int
	Loaded string
	Mounts int `live:"-"`
}

func (l *Loader) Mount(ctx context.Context) error {
	l.Mounts++
	l.Loaded = fmt.Sprint("item ", l.ID)
	return nil
}

var _ = Register[Loader]()

type loaderPage struct{ Pick int }

func (p *loaderPage) Template() string               { return "loader_page" }
func (p *loaderPage) Next(ctx context.Context) error { p.Pick++; return nil }

// A live component without Update mounts again when its props change.
func TestMountAgainWithoutUpdate(t *testing.T) {
	e, err := New(Config{Templates: fstest.MapFS{
		"loader_page.html":       {Data: []byte(`<script setup>import Loader from "./components/loader"</script><Loader :id=".Pick" />`)},
		"components/loader.html": {Data: []byte(`<p>{{.Loaded}}</p>`)},
	}})
	if err != nil {
		t.Fatal(err)
	}
	s, _ := newSession(e, &loaderPage{})
	s.renderRoot(context.Background())
	b := newBrowser()
	b.apply(t, s.Render().Trees)
	p := s.Event(context.Background(), "Next", nil)
	if p.Error != "" {
		t.Fatal(p.Error)
	}
	b.apply(t, p.Trees)
	if h := b.html("c1"); !strings.Contains(h, "item 1") {
		t.Fatalf("after new props: %s", h)
	}
}
