package live

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

var asyncFiles = map[string]string{
	"report.html": `<p>{{.Clicks}}</p>{{if .Sales.Loading}}<i>loading</i>{{else if .Sales.Err}}<b>{{.Sales.Err}}</b>{{else if .Sales.Done}}<ul>{{range .Sales.Value}}<li>{{.}}</li>{{end}}</ul>{{else}}<em>idle</em>{{end}}`,
}

type report struct {
	Clicks int
	Sales  Async[[]string]
	gate   chan []string
	early  bool
	ran    chan context.Context
}

func (p *report) Template() string { return "report" }

func (p *report) Mount(ctx context.Context) error {
	if p.early {
		p.Sales.Start(ctx, p.work)
	}
	return nil
}

func (p *report) work(ctx context.Context) ([]string, error) {
	if p.ran != nil {
		p.ran <- ctx
	}
	select {
	case v, ok := <-p.gate:
		if !ok {
			return nil, errors.New("no sales")
		}
		return v, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (p *report) Load(ctx context.Context) error  { p.Sales.Start(ctx, p.work); return nil }
func (p *report) Click(ctx context.Context) error { p.Clicks++; return nil }
func (p *report) Stop(ctx context.Context) error  { p.Sales.Cancel(); return nil }

// waitOut waits for a message the session sends outside a reply.
func waitOut(t *testing.T, s *Session) []serverMsg {
	t.Helper()
	select {
	case <-s.outSig:
	case <-time.After(2 * time.Second):
		t.Fatal("nothing was sent")
	}
	return s.drain()
}

func asyncSession(t *testing.T, page *report) (*Session, *browser) {
	t.Helper()
	e, err := engineWith(t, asyncFiles)
	if err != nil {
		t.Fatal(err)
	}
	s, _ := newSession(e, page)
	if p, ok := any(page).(interface{ Mount(context.Context) error }); ok {
		_ = p.Mount(context.Background())
	}
	if _, err := s.renderRoot(context.Background()); err != nil {
		t.Fatal(err)
	}
	b := newBrowser()
	b.apply(t, s.Render().Trees)
	return s, b
}

func TestAsync(t *testing.T) {
	page := &report{gate: make(chan []string)}
	s, b := asyncSession(t, page)
	ctx := context.Background()
	if !strings.Contains(b.html("c0"), "idle") {
		t.Fatalf("before Start: %s", b.html("c0"))
	}
	p := s.Event(ctx, "Load", nil)
	b.apply(t, p.Trees)
	if !strings.Contains(b.html("c0"), "loading") || !p.Listen {
		t.Fatalf("Start shows loading and opens the event stream: %s %+v", b.html("c0"), p)
	}
	// The page answers events while the work runs.
	done := make(chan Patch)
	go func() { done <- s.Event(ctx, "Click", nil) }()
	select {
	case p := <-done:
		b.apply(t, p.Trees)
	case <-time.After(time.Second):
		t.Fatal("an event waited for the work")
	}
	page.gate <- []string{"a", "b"}
	for _, m := range waitOut(t, s) {
		b.apply(t, m.Trees)
	}
	if got := b.html("c0"); got != "<p>1</p><ul><li>a</li><li>b</li></ul>" {
		t.Fatalf("result: %s", got)
	}
	// An error is the field's, not the page's.
	b.apply(t, s.Event(ctx, "Load", nil).Trees)
	close(page.gate)
	for _, m := range waitOut(t, s) {
		if m.Error != "" {
			t.Fatalf("the work's error failed the page: %+v", m)
		}
		b.apply(t, m.Trees)
	}
	if got := b.html("c0"); !strings.Contains(got, "<b>no sales</b>") {
		t.Fatalf("error: %s", got)
	}
	if s.running() {
		t.Fatal("a finished run is still counted")
	}
}

func TestAsyncCancel(t *testing.T) {
	page := &report{gate: make(chan []string), ran: make(chan context.Context, 4)}
	s, b := asyncSession(t, page)
	ctx := context.Background()
	s.Event(ctx, "Load", nil)
	first := <-page.ran
	// Starting again cancels the run before.
	s.Event(ctx, "Load", nil)
	second := <-page.ran
	select {
	case <-first.Done():
	case <-time.After(time.Second):
		t.Fatal("a restarted run wasn't cancelled")
	}
	b.apply(t, s.Event(ctx, "Stop", nil).Trees)
	select {
	case <-second.Done():
	case <-time.After(time.Second):
		t.Fatal("Cancel didn't cancel")
	}
	if got := b.html("c0"); !strings.Contains(got, "idle") {
		t.Fatalf("after Cancel: %s", got)
	}
	// Leaving the page cancels its work.
	s.Event(ctx, "Load", nil)
	third := <-page.ran
	s.stopAsync(nil)
	select {
	case <-third.Done():
	case <-time.After(time.Second):
		t.Fatal("ending the session didn't cancel")
	}
	if first.Value(sessionKey{}) != nil {
		t.Fatal("the work's context carries the session")
	}
}

func TestAsyncBeforeJoin(t *testing.T) {
	page := &report{gate: make(chan []string, 1), early: true}
	s, b := asyncSession(t, page)
	if s.tr != transportSSE || !s.waits() {
		t.Fatalf("work started in Mount waits for the join: transport %q", s.tr)
	}
	if !strings.Contains(b.html("c0"), "loading") {
		t.Fatalf("first paint: %s", b.html("c0"))
	}
	page.gate <- []string{"x"}
	p, ok := s.connected(context.Background())
	if !ok {
		t.Fatal("the join didn't start the work")
	}
	b.apply(t, p.Trees)
	for _, m := range waitOut(t, s) {
		b.apply(t, m.Trees)
	}
	if got := b.html("c0"); got != "<p>0</p><ul><li>x</li></ul>" {
		t.Fatalf("after the join: %s", got)
	}
}

type Gauge struct {
	LiveComponent
	N Async[int]
}

var gaugeGate = make(chan int, 1)

func (c *Gauge) Init(ctx context.Context) error {
	c.N.Start(ctx, func(ctx context.Context) (int, error) { return <-gaugeGate, nil })
	return nil
}

func (c *Gauge) Again(ctx context.Context) error { return c.Init(ctx) }

var _ = Register[Gauge]()

type gaugePage struct{ Show bool }

func (p *gaugePage) Template() string               { return "gauges" }
func (p *gaugePage) Hide(ctx context.Context) error { p.Show = false; return nil }

func TestAsyncInLiveComponent(t *testing.T) {
	e, err := engineWith(t, map[string]string{
		"components/gauge.html": `<span>{{if .N.Loading}}…{{else}}{{.N.Value}}{{end}}</span>`,
		"gauges.html":           `<script setup>import Gauge from "./components/gauge"</script><div>{{if .Show}}<Gauge />{{end}}</div>`,
	})
	if err != nil {
		t.Fatal(err)
	}
	s, _ := newSession(e, &gaugePage{Show: true})
	if _, err := s.renderRoot(context.Background()); err != nil {
		t.Fatal(err)
	}
	b := newBrowser()
	b.apply(t, s.Render().Trees)
	if !s.waits() {
		t.Fatal("a component's work from Init doesn't wait for the join")
	}
	gaugeGate <- 7
	p, _ := s.connected(context.Background())
	b.apply(t, p.Trees)
	for _, m := range waitOut(t, s) {
		b.apply(t, m.Trees)
	}
	if got := b.html("c0"); !strings.Contains(got, ">7</span>") {
		t.Fatalf("component result: %s", got)
	}
	// Removing the component cancels its work.
	s.ComponentEvent(context.Background(), "c1", "Again", nil)
	if !s.running() {
		t.Fatal("Again didn't start the work")
	}
	s.Event(context.Background(), "Hide", nil)
	if s.running() {
		t.Fatal("a removed component's work runs on")
	}
}
