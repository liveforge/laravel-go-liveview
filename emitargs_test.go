package live

import (
	"context"
	"strings"
	"testing"
)

// A parent's handler may take fewer of an emitted event's values.
func TestEmitToFewerArgs(t *testing.T) {
	files := map[string]string{
		"components/stepper.html": stepperFiles["components/stepper.html"],
		"board.html":              `<script setup>import Stepper from "./components/stepper"</script><ul>{{range .Rows}}<li><Stepper key="{{.ID}}" :label=".Name" @done="Hit" /></li>{{end}}</ul><p>hits {{.Hits}}</p>`,
	}
	e, err := engineWith(t, files)
	if err != nil {
		t.Fatal(err)
	}
	page := &board{Rows: []item{{1, "a"}}}
	s, _ := newSession(e, page)
	if _, err := s.renderRoot(context.Background()); err != nil {
		t.Fatal(err)
	}
	b := newBrowser()
	b.apply(t, s.Render().Trees)
	p := s.ComponentEvent(context.Background(), "c1", "Done", nil)
	if p.Error != "" {
		t.Fatal(p.Error)
	}
	b.apply(t, p.Trees)
	if h := b.html("c0"); !strings.Contains(h, "hits 1") {
		t.Fatalf("page: %s", h)
	}
}
