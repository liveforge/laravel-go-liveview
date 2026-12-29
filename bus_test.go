package live

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// memoryBus is a Bus inside one process.
// engines as several servers would.
type memoryBus struct {
	mu   sync.Mutex
	subs map[string]map[chan []byte]bool
}

// Publish sends data to the topic's subscribers.
func (m *memoryBus) Publish(ctx context.Context, topic string, data []byte) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for ch := range m.subs[topic] {
		select {
		case ch <- data:
		default: // a slow subscriber loses messages, as on a real bus
		}
	}
	return nil
}

// Subscribe delivers the topic's messages until ctx ends.
func (m *memoryBus) Subscribe(ctx context.Context, topic string) (<-chan []byte, error) {
	ch := make(chan []byte, 64)
	m.mu.Lock()
	if m.subs == nil {
		m.subs = map[string]map[chan []byte]bool{}
	}
	if m.subs[topic] == nil {
		m.subs[topic] = map[chan []byte]bool{}
	}
	m.subs[topic][ch] = true
	m.mu.Unlock()
	go func() {
		<-ctx.Done()
		m.mu.Lock()
		delete(m.subs[topic], ch)
		m.mu.Unlock()
		close(ch)
	}()
	return ch, nil
}

// remote publishes on the bus as another process would.
func remote(t *testing.T, b Bus, topic string, typ string, data any) {
	t.Helper()
	d, _ := json.Marshal(data)
	env, _ := json.Marshal(envelope{Origin: "elsewhere", Type: typ, Data: d})
	if err := b.Publish(context.Background(), topic, env); err != nil {
		t.Fatal(err)
	}
}

func waitSubscribed(t *testing.T, b *memoryBus, topic string) {
	t.Helper()
	waitSubscribers(t, b, topic, 1)
}

func waitSubscribers(t *testing.T, b *memoryBus, topic string, want int) {
	t.Helper()
	for i := 0; i < 200; i++ {
		b.mu.Lock()
		n := len(b.subs[topic])
		b.mu.Unlock()
		if n >= want {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("fewer than %d subscribed to %s", want, topic)
}

func TestBus(t *testing.T) {
	b := &memoryBus{}
	setBus(b)
	defer setBus(nil)
	srv, sid, _ := liveServer(t, engine(t), func() any { return &listenerPage{} })
	postMsg(t, srv, sid, clientMsg{T: "join", S: sid})
	waitListening(t, "orders.1")
	waitSubscribed(t, b, "orders.1")
	poll(t, srv.URL+"/_live/s/"+sid+"/poll")

	// What this process publishes reaches the bus, and isn't delivered
	// twice when it comes back.
	ch, _ := b.Subscribe(context.Background(), "orders.1")
	Publish(context.Background(), "orders.1", shipped{N: 2})
	select {
	case data := <-ch:
		if !strings.Contains(string(data), `"t":"github.com/liveforge/laravel-go-liveview.shipped"`) || !strings.Contains(string(data), `"d":{"N":2}`) {
			t.Fatalf("on the bus: %s", data)
		}
	case <-time.After(time.Second):
		t.Fatal("Publish didn't reach the bus")
	}
	// Another process's message is decoded into the listener's type;
	// one of a type nobody here listens for is dropped.
	remote(t, b, "orders.1", "github.com/liveforge/laravel-go-liveview.other", map[string]int{"N": 100})
	remote(t, b, "orders.1", typeKey(reflect.TypeOf(shipped{})), shipped{N: 3})
	var got []string
	for i := 0; i < 5 && !strings.Contains(strings.Join(got, ""), `"5"`); i++ {
		for _, m := range poll(t, srv.URL+"/_live/s/"+sid+"/poll") {
			got = append(got, mustJSON(m.Trees))
		}
	}
	if j := strings.Join(got, ""); !strings.Contains(j, `"5"`) || strings.Contains(j, "100") || strings.Contains(j, `"7"`) {
		t.Fatalf("delivered: %v", got)
	}
}

func TestBusUnsubscribes(t *testing.T) {
	b := &memoryBus{}
	setBus(b)
	defer setBus(nil)
	s, _ := newSession(engine(t), &watcher{})
	ctx := context.WithValue(context.Background(), sessionKey{}, s)
	Listen(ctx, "orders.9", func(ctx context.Context, e shipped) error { return nil })
	waitSubscribed(t, b, "orders.9")
	hub.drop(s, nil)
	for i := 0; i < 200; i++ {
		b.mu.Lock()
		n := len(b.subs["orders.9"])
		b.mu.Unlock()
		if n == 0 {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("a topic nobody listens on stays subscribed")
}

type busItem struct{ ID int }

type busWatches struct {
	Watch[busItem]
	Count int // counter.html's
	Step  string
	loads atomic.Int32
}

func (*busWatches) Template() string { return "counter" }
func (p *busWatches) HandleParams()  { p.loads.Add(1) }

// A change another server made loads a page here that watches the type.
func TestWatchAcrossServers(t *testing.T) {
	b := &memoryBus{}
	setBus(b)
	t.Cleanup(func() { setBus(nil) })
	page := &busWatches{}
	srv, sid, _ := liveServer(t, engine(t), func() any { return page })
	postMsg(t, srv, sid, clientMsg{T: "join", S: sid})
	topic := watchTopic(reflect.TypeFor[busItem]())
	waitSubscribed(t, b, topic)
	remote(t, b, topic, typeKey(reflect.TypeFor[watchNote]()), map[string]any{"ids": []string{"7"}})
	for range 200 {
		if page.loads.Load() >= 2 {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Error("another server's change didn't load the page again")
}
