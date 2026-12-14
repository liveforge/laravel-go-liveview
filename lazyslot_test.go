package live

import (
	"context"
	"strings"
	"testing"
	"testing/fstest"
)

type Drawer struct {
	Component
	Open     bool
	Children Node
	Footer   Node
}

var _ = Register[Drawer]()

type drawerUser struct{ Name string }

type drawerPage struct {
	Picked *drawerUser
}

func (p *drawerPage) Template() string { return "drawer_page" }
func (p *drawerPage) Pick(ctx context.Context) error {
	p.Picked = &drawerUser{Name: "Ann"}
	return nil
}
func (p *drawerPage) Clear(ctx context.Context) error { p.Picked = nil; return nil }

// A slot is drawn when the component shows it: under a false {{if}} it
// may read what isn't there.
func TestSlotsDrawnWhenShown(t *testing.T) {
	e, err := New(Config{Templates: fstest.MapFS{
		"drawer_page.html": {Data: []byte(`<script setup>import Drawer from "./components/drawer"</script>` +
			`<Drawer :open="ne .Picked nil"><b>{{.Picked.Name}}</b><slot:footer><i>{{.Picked.Name}}</i></slot:footer></Drawer>`)},
		"components/drawer.html": {Data: []byte(`<aside>{{if .Open}}{{.Children}}<footer>{{.Footer}}</footer>{{else}}closed{{end}}</aside>`)},
	}})
	if err != nil {
		t.Fatal(err)
	}
	page := &drawerPage{}
	s, _ := newSession(e, page)
	out, err := s.renderRoot(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if got := stripMarkers(out); !strings.Contains(got, "<aside>closed</aside>") {
		t.Fatalf("closed: %s", got)
	}
	b := newBrowser()
	b.apply(t, s.Render().Trees)
	for _, ev := range []string{"Pick", "Clear", "Pick"} {
		p := s.Event(context.Background(), ev, nil)
		if p.Error != "" {
			t.Fatalf("%s: %s", ev, p.Error)
		}
		b.apply(t, p.Trees)
	}
	if h := b.html("c0"); !strings.Contains(h, "<aside><b>Ann</b><footer><i>Ann</i></footer></aside>") {
		t.Fatalf("open: %s", h)
	}
}
