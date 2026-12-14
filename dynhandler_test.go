package live

import (
	"context"
	"strings"
	"testing"
)

type menuItem struct {
	Label, Action string
	ID            int
}

type menuPage struct {
	Items []menuItem
	Last  string
}

func (p *menuPage) Template() string                  { return "menu" }
func (p *menuPage) Profile(ctx context.Context) error { p.Last = "profile"; return nil }
func (p *menuPage) Remove(ctx context.Context, id int) error {
	p.Last = "remove " + string(rune('0'+id))
	return nil
}

// A handler can be named by the data: one menu, no if/else per item.
func TestDynamicHandler(t *testing.T) {
	e, err := engineWith(t, map[string]string{"menu.html": `<ul>{{range .Items}}<li><a @click="{{.Action}}">{{.Label}}</a><b @click="{{.Action}}(.ID)">x</b></li>{{end}}</ul>`})
	if err != nil {
		t.Fatal(err)
	}
	s, _ := newSession(e, &menuPage{Items: []menuItem{{"Me", "Profile", 0}, {"Drop", "Remove", 3}}})
	html, err := s.renderRoot(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`<a lv-click="Profile">Me</a>`, `<b lv-click="Remove" lv-click-args="[3]">x</b>`} {
		if !strings.Contains(html, want) {
			t.Fatalf("want %s in %s", want, html)
		}
	}
	s.Render()
	if p := s.Event(context.Background(), "Remove", map[string]any{"$args": []any{3.0}}); p.Error != "" || s.Page().(*menuPage).Last != "remove 3" {
		t.Fatalf("%+v", p)
	}
}
