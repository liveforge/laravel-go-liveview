package live

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

type ChartPoints struct {
	Points []float64 `json:"points"`
}

type sender struct{ Count int }

func (p *sender) Template() string { return "counter" }

func (p *sender) Chart(ctx context.Context) error {
	return Send(ctx, &ChartPoints{Points: []float64{1, 2}})
}

func (p *sender) Anon(ctx context.Context) error {
	return Send(ctx, map[string]int{"n": 1})
}

func (p *sender) Bad(ctx context.Context) error {
	return Send(ctx, ChartPoints{Points: []float64{nan()}})
}

func nan() float64 { z := 0.0; return z / z }

func (c *Stepper) Ping(ctx context.Context) error {
	return Send(ctx, ChartPoints{Points: []float64{float64(c.N)}})
}

func TestSend(t *testing.T) {
	e := engine(t)
	s, _ := newSession(e, &sender{})
	if _, err := s.renderRoot(context.Background()); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	p := s.Event(ctx, "Chart", nil)
	if p.Error != "" || len(p.JS) != 1 {
		t.Fatalf("Chart: %+v", p)
	}
	if got := jsonOf(p.JS); got != `[{"op":"event","arg":{"name":"ChartPoints","data":{"points":[1,2]}}}]` {
		t.Fatalf("sent: %s", got)
	}
	if p := s.Event(ctx, "Anon", nil); p.Error == "" {
		t.Fatalf("a message of an unnamed type was sent: %+v", p)
	}
	if p := s.Event(ctx, "Bad", nil); p.Error == "" {
		t.Fatalf("a message json can't encode was sent: %+v", p)
	}
	if err := Send(ctx, ChartPoints{}); err == nil || !strings.Contains(err.Error(), "outside a live session") {
		t.Fatalf("Send outside a session: %v", err)
	}
}

func TestSendFromComponent(t *testing.T) {
	e, err := engineWith(t, stepperFiles)
	if err != nil {
		t.Fatal(err)
	}
	s, _ := newSession(e, &board{Title: "T", Rows: []item{{1, "a"}, {2, "b"}}})
	if _, err := s.renderRoot(context.Background()); err != nil {
		t.Fatal(err)
	}
	s.Render()
	p := s.ComponentEvent(context.Background(), "c2", "Ping", nil)
	if p.Error != "" || len(p.JS) != 1 {
		t.Fatalf("Ping: %+v", p)
	}
	var got struct {
		Target string
		Arg    sentEvent
	}
	if err := json.Unmarshal([]byte(jsonOf(p.JS[0])), &got); err != nil {
		t.Fatal(err)
	}
	if got.Target != `[data-lv-c="c2"]` || got.Arg.Name != "ChartPoints" {
		t.Fatalf("a component's message reaches its own scripts: %+v", got)
	}
}
