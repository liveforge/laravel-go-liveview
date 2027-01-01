package live

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"
)

type Member struct{ Name string }

type room struct {
	Name   string
	Online Presence[Member]
	Joins  []string
}

func (r *room) Template() string { return "room" }

func (r *room) Connected(ctx context.Context) error {
	Listen(ctx, "room.1", func(ctx context.Context, e Joined[Member]) error {
		r.Joins = append(r.Joins, "in-"+e.Meta.Name)
		return nil
	})
	Listen(ctx, "room.1", func(ctx context.Context, e Left[Member]) error {
		r.Joins = append(r.Joins, "out-"+e.Meta.Name)
		return nil
	})
	return r.Online.Track(ctx, "room.1", Member{Name: r.Name})
}

func (r *room) Rename(ctx context.Context, n string) error {
	r.Name = n
	return r.Online.Track(ctx, "room.1", Member{Name: n})
}

var roomFiles = map[string]string{
	"room.html": `<p>{{len .Online.List}}:{{range .Online.List}}{{.Name}},{{end}}</p><i>{{range .Joins}}{{.}}{{end}}</i>`,
}

// roomSession is a joined room, with what the server sends it applied.
func roomSession(t *testing.T, e *Engine, name string) (*Session, *browser) {
	t.Helper()
	s, _ := newSession(e, &room{Name: name})
	if _, err := s.renderRoot(context.Background()); err != nil {
		t.Fatal(err)
	}
	b := newBrowser()
	b.apply(t, s.Render().Trees)
	p, _ := s.connected(context.Background())
	b.apply(t, p.Trees)
	return s, b
}

// settle applies what the session sends until its page shows want.
func settle(t *testing.T, s *Session, b *browser, want string) {
	t.Helper()
	deadline := time.After(2 * time.Second)
	for !strings.Contains(b.html("c0"), want) {
		select {
		case <-s.outSig:
			for _, m := range s.drain() {
				b.apply(t, m.Trees)
			}
		case <-deadline:
			t.Fatalf("want %q; the page shows %s", want, b.html("c0"))
		}
	}
}

func TestPresence(t *testing.T) {
	presences.Delete("room.1")
	e, err := engineWith(t, roomFiles)
	if err != nil {
		t.Fatal(err)
	}
	a, ab := roomSession(t, e, "ann")
	settle(t, a, ab, "<p>1:ann,</p>")
	b, bb := roomSession(t, e, "bob")
	settle(t, b, bb, "<p>2:ann,bob,</p>")
	settle(t, a, ab, "<p>2:ann,bob,</p>")
	settle(t, a, ab, "in-bob")

	// Tracking again updates the meta in place.
	bb.apply(t, b.Event(context.Background(), "Rename", map[string]any{"$args": []any{"rob"}}).Trees)
	settle(t, a, ab, "<p>2:ann,rob,</p>")

	// A closed tab leaves at once, and is back when it rejoins.
	b.connection(1)
	b.connection(-1)
	settle(t, a, ab, "<p>1:ann,</p>")
	b.connection(1)
	settle(t, a, ab, "<p>2:ann,rob,</p>")

	// A session that ends leaves the list.
	hub.drop(b, nil)
	settle(t, a, ab, "<p>1:ann,</p>")
	settle(t, a, ab, "out-rob")
	hub.drop(a, nil)
}

func TestPresenceAcrossServers(t *testing.T) {
	presences.Delete("room.1")
	bus := &memoryBus{}
	setBus(bus)
	defer setBus(nil)
	e, err := engineWith(t, roomFiles)
	if err != nil {
		t.Fatal(err)
	}
	waitHello := make(chan []byte, 16)
	ch, _ := bus.Subscribe(context.Background(), presenceTopicName("room.1"))
	go func() {
		for d := range ch {
			if strings.Contains(string(d), `"o":"elsewhere"`) || strings.Contains(string(d), `"k":"hello"`) {
				continue // the test's own, and the server asking who is there
			}
			waitHello <- d
		}
	}()
	a, ab := roomSession(t, e, "ann")
	settle(t, a, ab, "<p>1:ann,</p>")
	waitSubscribers(t, bus, presenceTopicName("room.1"), 2) // the test's and the server's

	typ := typeKey(reflect.TypeFor[presenceMsg[Member]]())
	send := func(m presenceMsg[Member]) {
		d, _ := json.Marshal(m)
		env, _ := json.Marshal(envelope{Origin: "elsewhere", Type: typ, Data: d})
		_ = bus.Publish(context.Background(), presenceTopicName("room.1"), env)
	}
	// Another server's member joins, and our join went out on the bus.
	send(presenceMsg[Member]{Kind: "join", Key: "x/1", Origin: "elsewhere", Meta: Member{Name: "zed"}})
	settle(t, a, ab, "<p>2:ann,zed,</p>")
	for sawJoin := false; !sawJoin; {
		select {
		case d := <-waitHello:
			sawJoin = strings.Contains(string(d), `"m":{"Name":"ann"}`)
		case <-time.After(5 * time.Second):
			t.Fatal("this server's join didn't reach the bus")
		}
	}
	// A hello asks for our entries again.
	send(presenceMsg[Member]{Kind: "hello", Origin: "elsewhere"})
	select {
	case d := <-waitHello:
		if !strings.Contains(string(d), `"k":"join"`) {
			t.Fatalf("answer to hello: %s", d)
		}
	case <-time.After(time.Second):
		t.Fatal("no answer to hello")
	}
	send(presenceMsg[Member]{Kind: "leave", Key: "x/1", Origin: "elsewhere"})
	settle(t, a, ab, "<p>1:ann,</p>")

	// A server that stops beating drops out.
	send(presenceMsg[Member]{Kind: "join", Key: "y/1", Origin: "gone", Meta: Member{Name: "yan"}})
	settle(t, a, ab, "<p>2:ann,yan,</p>")
	pt, _ := presenceFor[Member]("room.1")
	pt.mu.Lock()
	pt.entries["y/1"].seen = time.Now().Add(-time.Hour)
	pt.mu.Unlock()
	go pt.beat(10 * time.Millisecond)
	settle(t, a, ab, "<p>1:ann,</p>")
	hub.drop(a, nil)
}
