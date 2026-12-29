package live

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"reflect"
	"strings"
	"sync"
	"time"
)

// Bus carries what Publish sends between the app's processes, so a page
// listening on one server hears a message published on another:
//
//	live.Config{Bus: myBus}
//
// Without one, messages reach the sessions of this process only.
// Messages travel as JSON: a listener on another process gets a fresh E
// decoded from it (Listen[E] knows E), and the process that published a
// message delivers it to its own listeners as the value it was given.
// A listener whose E is an interface hears only its own process's
// messages, since there is no type to decode into.
//
// livelaravel.RedisBus adapts a Redis client. A Bus is set for the
// whole process: the last engine made with one sets it.
type Bus interface {
	// Publish sends data to every process subscribed to topic,
	// this one included.
	Publish(ctx context.Context, topic string, data []byte) error
	// Subscribe delivers what is published on topic until ctx is
	// cancelled, then closes the channel.
	Subscribe(ctx context.Context, topic string) (<-chan []byte, error)
}

// envelope is a published message on the bus.
type envelope struct {
	Origin string          `json:"o"` // the publishing process
	Type   string          `json:"t"` // the message's type, as typeKey
	Data   json.RawMessage `json:"d"`
}

// typeKey names a type across processes running the same code.
func typeKey(t reflect.Type) string {
	if t.Name() != "" && t.PkgPath() != "" {
		return t.PkgPath() + "." + t.Name()
	}
	return t.String()
}

var process = newID() // this process, on the bus

// busState is the hub's link to the bus: one subscription per topic
// with listeners in this process.
type busState struct {
	mu    sync.Mutex
	bus   Bus
	subs  map[string]context.CancelFunc
	ready map[string]chan struct{} // closed once the topic's subscription is up
}

var linked busState

// setBus makes b the process's bus; the topics listened on already
// subscribe to it.
func setBus(b Bus) {
	linked.mu.Lock()
	for _, cancel := range linked.subs {
		cancel()
	}
	linked.bus, linked.subs, linked.ready = b, map[string]context.CancelFunc{}, map[string]chan struct{}{}
	linked.mu.Unlock()
	if b == nil {
		return
	}
	hub.mu.RLock()
	topics := make([]string, 0, len(hub.topics))
	for t := range hub.topics {
		topics = append(topics, t)
	}
	hub.mu.RUnlock()
	for _, t := range topics {
		subscribe(t)
	}
}

func currentBus() Bus {
	linked.mu.Lock()
	defer linked.mu.Unlock()
	return linked.bus
}

// subscribe starts the topic's subscription, unless it runs.
func subscribe(topic string) {
	linked.mu.Lock()
	defer linked.mu.Unlock()
	if linked.bus == nil || linked.subs[topic] != nil || strings.HasPrefix(topic, "$presence-changed:") {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	linked.subs[topic] = cancel
	ready := make(chan struct{})
	linked.ready[topic] = ready
	go receiveBus(ctx, linked.bus, topic, ready)
}

// subscribed runs fn once the topic's subscription is up, so what fn
// asks of the other processes, it hears answered.
func subscribed(topic string, fn func()) {
	linked.mu.Lock()
	ready := linked.ready[topic]
	linked.mu.Unlock()
	if ready == nil {
		return
	}
	go func() {
		select {
		case <-ready:
			fn()
		case <-time.After(time.Minute):
		}
	}()
}

// unsubscribe stops the topic's subscription once nothing listens.
func unsubscribe(topic string) {
	linked.mu.Lock()
	defer linked.mu.Unlock()
	if cancel := linked.subs[topic]; cancel != nil {
		cancel()
		delete(linked.subs, topic)
		delete(linked.ready, topic)
	}
}

// receiveBus delivers the topic's messages from other processes,
// subscribing again with backoff when the subscription fails.
func receiveBus(ctx context.Context, b Bus, topic string, ready chan struct{}) {
	wait := 100 * time.Millisecond
	var once sync.Once
	for ctx.Err() == nil {
		ch, err := b.Subscribe(ctx, topic)
		if err != nil {
			slog.Warn(fmt.Sprintf("live: subscribing to %q on the bus: %v", topic, err))
		} else {
			wait = 100 * time.Millisecond
			once.Do(func() { close(ready) })
			for data := range ch {
				fromBus(ctx, topic, data)
			}
		}
		select {
		case <-ctx.Done():
		case <-time.After(wait):
		}
		wait = min(wait*2, 10*time.Second)
	}
}

// fromBus delivers a message another process published to this
// process's listeners whose type it has.
func fromBus(ctx context.Context, topic string, data []byte) {
	var env envelope
	if err := json.Unmarshal(data, &env); err != nil || env.Origin == process {
		return // not ours to read, or delivered already when published
	}
	if strings.HasPrefix(topic, "$watch:") {
		var note watchNote
		if json.Unmarshal(env.Data, &note) == nil {
			nudgeLocal(ctx, topic, note)
		}
		return
	}
	hub.mu.RLock()
	var to []*listener
	for l := range hub.topics[topic] {
		if l.typ.Kind() != reflect.Interface && typeKey(l.typ) == env.Type {
			to = append(to, l)
		}
	}
	hub.mu.RUnlock()
	for _, l := range to {
		v := reflect.New(l.typ)
		if err := json.Unmarshal(env.Data, v.Interface()); err != nil {
			slog.Warn(fmt.Sprintf("live: a %s on %q from the bus: %v", env.Type, topic, err))
			continue
		}
		if l.direct != nil {
			l.direct(v.Elem().Interface())
			continue
		}
		l.s.deliver(ctx, l, v.Elem().Interface())
	}
}

// toBus sends a message published in this process to the others.
func toBus(ctx context.Context, b Bus, topic string, msg any) {
	data, err := json.Marshal(msg)
	if err != nil {
		slog.Warn(fmt.Sprintf("live: Publish(%q, %T): it can't cross the bus: %v", topic, msg, err))
		return
	}
	env, _ := json.Marshal(envelope{Origin: process, Type: typeKey(reflect.TypeOf(msg)), Data: data})
	if err := b.Publish(context.WithoutCancel(ctx), topic, env); err != nil {
		slog.Warn(fmt.Sprintf("live: Publish(%q, %T) on the bus: %v", topic, msg, err))
	}
}
