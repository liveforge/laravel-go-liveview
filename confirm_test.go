package live

import (
	"context"
	"strings"
	"testing"
)

type confirmPage struct {
	Count int
	Gone  []int
}

func (p *confirmPage) Template() string { return "counter" }
func (p *confirmPage) Remove(ctx context.Context, id int) error {
	return Confirm(ctx, Ask{Title: "Remove", Text: "Sure?", Label: "Remove"}, "RemoveNow", id)
}
func (p *confirmPage) RemoveNow(ctx context.Context, id int) error {
	p.Gone = append(p.Gone, id)
	return nil
}
func (p *confirmPage) Saved(ctx context.Context) error {
	Flash(ctx, "success", "Saved")
	return nil
}
func (p *confirmPage) Typo(ctx context.Context) error {
	return Confirm(ctx, Ask{Text: "?"}, "RemoveNo")
}

func TestConfirm(t *testing.T) {
	e := engine(t)
	s, _ := newSession(e, &confirmPage{})
	s.renderRoot(context.Background())
	s.Render()
	p := s.Event(context.Background(), "Remove", map[string]any{"$args": []any{7.0}})
	if p.Error != "" || len(p.JS) != 1 || p.JS[0].Op != "confirm" || !strings.Contains(jsonOf(p.JS), `"name":"RemoveNow","args":[7]`) {
		t.Fatalf("Remove: %s %+v", jsonOf(p.JS), p)
	}
	// What the browser sends once confirmed.
	if p := s.Event(context.Background(), "RemoveNow", map[string]any{"$args": []any{7.0}}); p.Error != "" || len(s.Page().(*confirmPage).Gone) != 1 {
		t.Fatalf("RemoveNow: %+v", p)
	}
	if p := s.Event(context.Background(), "Saved", nil); jsonOf(p.JS) != `[{"op":"flash","arg":{"kind":"success","text":"Saved"}}]` {
		t.Fatalf("Flash: %s", jsonOf(p.JS))
	}
	if p := s.Event(context.Background(), "Typo", nil); p.Status != 500 {
		t.Fatalf("a missing handler: %+v", p)
	}
}
