package live

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"
)

type shipped struct{ N int }

// listener listens from Connected.
type listenerPage struct{ Count int }

func (p *listenerPage) Template() string { return "counter" }

func (p *listenerPage) Connected(ctx context.Context) error {
	Listen(ctx, "orders.1", func(ctx context.Context, e shipped) error {
		p.Count += e.N
		return nil
	})
	return nil
}

// watcher starts listening from an event, on the HTTP transport.
type watcher struct{ Count int }

func (p *watcher) Template() string { return "counter" }

func (p *watcher) Watch(ctx context.Context) error {
	Listen(ctx, "orders.2", func(ctx context.Context, e shipped) error {
		p.Count = e.N
		return nil
	})
	return nil
}

func poll(t *testing.T, url string) []serverMsg {
	t.Helper()
	res, err := http.Get(url)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	var msgs []serverMsg
	_ = json.NewDecoder(res.Body).Decode(&msgs)
	return msgs
}

func waitListening(t *testing.T, topic string) {
	t.Helper()
	for i := 0; i < 200; i++ {
		hub.mu.RLock()
		n := len(hub.topics[topic])
		hub.mu.RUnlock()
		if n > 0 {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("nobody listens on %s", topic)
}

func TestPublish(t *testing.T) {
	srv, sid, _ := liveServer(t, engine(t), func() any { return &listenerPage{} })
	postMsg(t, srv, sid, clientMsg{T: "join", S: sid})
	waitListening(t, "orders.1")
	poll(t, srv.URL+"/_live/s/"+sid+"/poll") // Connected's patch, if any

	Publish(context.Background(), "orders.1", "not a shipped") // another type: ignored
	Publish(context.Background(), "orders.1", shipped{N: 2})
	Publish(context.Background(), "orders.1", shipped{N: 3})
	var got []string
	for i := 0; i < 5 && !strings.Contains(strings.Join(got, ""), "5"); i++ {
		for _, m := range poll(t, srv.URL+"/_live/s/"+sid+"/poll") {
			got = append(got, mustJSON(m.Trees))
		}
	}
	if !strings.Contains(strings.Join(got, ""), "5") {
		t.Fatalf("published patches: %v", got)
	}
}

func TestListenUpgradesHTTP(t *testing.T) {
	srv, sid, body := liveServer(t, engine(t), func() any { return &watcher{} })
	if !strings.Contains(body, `data-lv-transport="http"`) {
		t.Fatalf("starts on HTTP: %s", body)
	}
	postMsg(t, srv, sid, clientMsg{T: "join", S: sid})
	ev := postMsg(t, srv, sid, clientMsg{T: "event", Ref: 1, Name: "Watch"})
	if !ev[0].Listen {
		t.Fatalf("the reply opens the event stream: %+v", ev)
	}
	again := postMsg(t, srv, sid, clientMsg{T: "event", Ref: 2, Name: "Watch"})
	if again[0].Listen {
		t.Fatal("told twice")
	}
	Publish(context.Background(), "orders.2", shipped{N: 7})
	msgs := poll(t, srv.URL+"/_live/s/"+sid+"/poll")
	if len(msgs) != 1 || !strings.Contains(mustJSON(msgs[0].Trees), "7") {
		t.Fatalf("poll: %+v", msgs)
	}
	hub.mu.RLock()
	n := len(hub.topics["orders.2"])
	hub.mu.RUnlock()
	if n != 1 {
		t.Fatalf("listening again replaces: %d listeners", n)
	}
}

func TestListenDropped(t *testing.T) {
	e := engine(t)
	s, _ := newSession(e, &watcher{})
	if _, err := s.renderRoot(context.Background()); err != nil {
		t.Fatal(err)
	}
	s.Event(context.Background(), "Watch", nil)
	if hub.count(s) != 1 {
		t.Fatal("not listening")
	}
	hub.drop(s, nil)
	if hub.count(s) != 0 {
		t.Fatal("still listening")
	}
	Listen(context.Background(), "x", func(context.Context, shipped) error { return nil }) // no session: a warning
}

func TestCommon(t *testing.T) {
	for _, c := range [][3]string{{"/0/1", "/0/2", "/0"}, {"/0", "/0/2", "/0"}, {"/1", "/2", ""}, {"", "/2", ""}} {
		if got := common(c[0], c[1], false); got != c[2] {
			t.Errorf("common(%q, %q) = %q, want %q", c[0], c[1], got, c[2])
		}
	}
}
