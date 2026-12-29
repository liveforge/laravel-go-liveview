package live

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"sort"
	"sync"
	"time"
)

// Presence is a field listing who is on a topic: the visitors of a
// page, the editors of a document. Each page tracks itself with Track,
// and every tracking page's field keeps the list current:
//
//	type Room struct{ Online live.Presence[Member] }
//
//	func (r *Room) Connected(ctx context.Context) error {
//		return r.Online.Track(ctx, "room."+r.ID, Member{Name: user(ctx).Name})
//	}
//
//	{{len .Online.List}} online: {{range .Online.List}}{{.Name}} {{end}}
//
// A page leaves the list when it is left, its live component goes or
// its session ends. To act on changes, Listen on the same topic for
// Joined[M] and Left[M]. With a Config.Bus the list spans every server,
// and a server that stops answering drops out within a minute.
//
// The zero value is ready to use.
type Presence[M any] struct {
	list  []M
	topic string
}

// List is who is on the topic, in the order they came.
func (p Presence[M]) List() []M { return p.list }

// Len is how many are on the topic.
func (p Presence[M]) Len() int { return len(p.list) }

// Joined is published, on this server, on a tracked topic when someone
// arrives there.
type Joined[M any] struct{ Meta M }

// Left is published, on this server, on a tracked topic when someone
// leaves it.
type Left[M any] struct{ Meta M }

// Track puts the calling page (or live component) on topic with meta,
// and keeps the field's list current from then on. Tracking again
// updates meta, or moves to another topic. Call it in Connected or an
// event handler.
func (p *Presence[M]) Track(ctx context.Context, topic string, meta M) error {
	s, ok := ctx.Value(sessionKey{}).(*Session)
	if !ok {
		return fmt.Errorf("live: Track(%q) outside a live session: call it in Connected or an event handler", topic)
	}
	if p.topic != "" && p.topic != topic {
		return errors.New("live: a Presence field tracks one topic; use a field per topic")
	}
	path, _ := ctx.Value(componentKey{}).(string)
	key := fmt.Sprintf("%s/%s/%p", s.id, path, p)
	pt, err := presenceFor[M](topic)
	if err != nil {
		return err
	}
	token := new(int) // this Track's: the listener it replaces mustn't remove it
	pt.put(ctx, key, meta, process, token, time.Time{})
	p.topic = topic
	p.list = pt.list()
	Listen(ctx, changedTopic(topic), func(ctx context.Context, _ presenceChanged) error {
		p.list = pt.list()
		return nil
	})
	// The listener goes with the page, the component or the session:
	// the entry goes with it.
	hub.mu.Lock()
	for l := range hub.bySession[s] {
		if l.path == path && l.topic == changedTopic(topic) {
			l.gone = func() {
				s.onAway(key, nil)
				pt.remove(context.Background(), key, token)
			}
		}
	}
	hub.mu.Unlock()
	// A closed tab leaves at once; its session waits SessionTTL for a
	// rejoin, which puts it back.
	s.onAway(key, func(away bool) {
		if away {
			pt.remove(context.Background(), key, token)
		} else {
			pt.put(context.Background(), key, meta, process, token, time.Time{})
			pt.send(context.Background(), pt.join(key))
		}
	})
	pt.send(ctx, pt.join(key))
	return nil
}

// presenceChanged tells a server's tracking pages to read the list again.
type presenceChanged struct{}

// presenceMsg is what servers tell each other about a topic.
type presenceMsg[M any] struct {
	Kind   string   `json:"k"` // join, leave, hello (send your entries), beat (these are alive)
	Key    string   `json:"key,omitempty"`
	Origin string   `json:"o"`
	Meta   M        `json:"m"`
	Keys   []string `json:"keys,omitempty"`
	At     int64    `json:"at,omitempty"` // a join: when it joined, in Unix nanoseconds, by its server
}

func presenceTopicName(topic string) string { return "$presence:" + topic }
func changedTopic(topic string) string      { return "$presence-changed:" + topic }

// How often a server says its entries are alive, and how long another
// waits before dropping them.
var (
	presenceBeat = 15 * time.Second
	presenceTTL  = 50 * time.Second
)

type presenceEntry[M any] struct {
	meta   M
	origin string
	joined time.Time
	seen   time.Time
	token  *int
}

// presenceTopic is a topic's entries on this server, its own and the
// other servers'.
type presenceTopic[M any] struct {
	topic   string
	mu      sync.Mutex
	entries map[string]*presenceEntry[M]
}

var presences sync.Map // topic -> *presenceTopic[M]

// presenceFor is topic's state, made with its bus listener and beat
// the first time this server tracks it.
func presenceFor[M any](topic string) (*presenceTopic[M], error) {
	v, loaded := presences.LoadOrStore(topic, &presenceTopic[M]{topic: topic, entries: map[string]*presenceEntry[M]{}})
	pt, ok := v.(*presenceTopic[M])
	if !ok {
		return nil, fmt.Errorf("live: topic %q tracks another type than %s", topic, reflect.TypeFor[M]())
	}
	if loaded {
		return pt, nil
	}
	hub.add(&listener{topic: presenceTopicName(topic), typ: reflect.TypeFor[presenceMsg[M]](), direct: func(msg any) {
		pt.fromBus(msg.(presenceMsg[M]))
	}})
	go pt.beat(presenceBeat)
	subscribed(presenceTopicName(topic), func() {
		pt.send(context.Background(), presenceMsg[M]{Kind: "hello", Origin: process})
	})
	return pt, nil
}

func (pt *presenceTopic[M]) send(ctx context.Context, m presenceMsg[M]) {
	if b := currentBus(); b != nil {
		toBus(ctx, b, presenceTopicName(pt.topic), m)
	}
}

// put adds or updates an entry; token, when set, is the Track it
// belongs to.
func (pt *presenceTopic[M]) put(ctx context.Context, key string, meta M, origin string, token *int, at time.Time) {
	pt.mu.Lock()
	e := pt.entries[key]
	now := time.Now()
	if at.IsZero() {
		at = now
	}
	arrived := e == nil
	if arrived {
		e = &presenceEntry[M]{origin: origin, joined: at, token: new(int)}
		pt.entries[key] = e
	}
	changed := arrived || !reflect.DeepEqual(e.meta, meta)
	e.meta, e.seen = meta, now
	if token != nil {
		e.token = token
	}
	pt.mu.Unlock()
	if changed {
		pt.changed(ctx, meta, arrived, false)
	}
}

// remove drops this server's entry key, if token is still its.
func (pt *presenceTopic[M]) remove(ctx context.Context, key string, token *int) {
	pt.mu.Lock()
	e := pt.entries[key]
	if e == nil || e.token != token {
		pt.mu.Unlock()
		return
	}
	delete(pt.entries, key)
	pt.mu.Unlock()
	pt.send(ctx, presenceMsg[M]{Kind: "leave", Key: key, Origin: process})
	pt.changed(ctx, e.meta, false, true)
}

// drop removes another server's entry.
func (pt *presenceTopic[M]) drop(ctx context.Context, key string) {
	pt.mu.Lock()
	e := pt.entries[key]
	if e != nil && e.origin == process {
		e = nil // only our own pages remove our entries
	}
	if e != nil {
		delete(pt.entries, key)
	}
	pt.mu.Unlock()
	if e != nil {
		pt.changed(ctx, e.meta, false, true)
	}
}

// changed tells this server's tracking pages, and its Joined and Left
// listeners.
func (pt *presenceTopic[M]) changed(ctx context.Context, meta M, joined, left bool) {
	publishLocal(ctx, changedTopic(pt.topic), presenceChanged{})
	switch {
	case joined:
		publishLocal(ctx, pt.topic, Joined[M]{Meta: meta})
	case left:
		publishLocal(ctx, pt.topic, Left[M]{Meta: meta})
	}
}

// list is the topic's metas, in the order they came.
func (pt *presenceTopic[M]) list() []M {
	pt.mu.Lock()
	defer pt.mu.Unlock()
	es := make([]*presenceEntry[M], 0, len(pt.entries))
	keys := map[*presenceEntry[M]]string{}
	for k, e := range pt.entries {
		es = append(es, e)
		keys[e] = k
	}
	sort.Slice(es, func(i, j int) bool {
		if !es[i].joined.Equal(es[j].joined) {
			return es[i].joined.Before(es[j].joined)
		}
		return keys[es[i]] < keys[es[j]]
	})
	out := make([]M, len(es))
	for i, e := range es {
		out[i] = e.meta
	}
	return out
}

// fromBus takes another server's news about the topic.
func (pt *presenceTopic[M]) fromBus(m presenceMsg[M]) {
	ctx := context.Background()
	switch m.Kind {
	case "join":
		var at time.Time
		if m.At != 0 {
			at = time.Unix(0, m.At)
		}
		pt.put(ctx, m.Key, m.Meta, m.Origin, nil, at)
	case "leave":
		pt.drop(ctx, m.Key)
	case "hello":
		for _, j := range pt.own() {
			pt.send(ctx, j)
		}
	case "beat":
		pt.mu.Lock()
		now := time.Now()
		missing := false
		for _, k := range m.Keys {
			if e := pt.entries[k]; e != nil {
				e.seen = now
			} else {
				missing = true
			}
		}
		pt.mu.Unlock()
		if missing {
			// We missed its joins: ask for them again.
			pt.send(ctx, presenceMsg[M]{Kind: "hello", Origin: process})
		}
	}
}

// join is the message announcing this server's entry key.
func (pt *presenceTopic[M]) join(key string) presenceMsg[M] {
	pt.mu.Lock()
	defer pt.mu.Unlock()
	m := presenceMsg[M]{Kind: "join", Key: key, Origin: process}
	if e := pt.entries[key]; e != nil {
		m.Meta, m.At = e.meta, e.joined.UnixNano()
	}
	return m
}

// own is a join for each of this server's entries.
func (pt *presenceTopic[M]) own() []presenceMsg[M] {
	pt.mu.Lock()
	defer pt.mu.Unlock()
	var out []presenceMsg[M]
	for k, e := range pt.entries {
		if e.origin == process {
			out = append(out, presenceMsg[M]{Kind: "join", Key: k, Origin: process, Meta: e.meta, At: e.joined.UnixNano()})
		}
	}
	return out
}

// beat tells the other servers this one's entries are alive, and drops
// theirs when they stop saying so.
func (pt *presenceTopic[M]) beat(every time.Duration) {
	t := time.NewTicker(every)
	defer t.Stop()
	for range t.C {
		if currentBus() == nil {
			continue
		}
		var keys, stale []string
		pt.mu.Lock()
		now := time.Now()
		for k, e := range pt.entries {
			switch {
			case e.origin == process:
				keys = append(keys, k)
			case now.Sub(e.seen) > presenceTTL:
				stale = append(stale, k)
			}
		}
		pt.mu.Unlock()
		for _, k := range stale {
			pt.drop(context.Background(), k)
		}
		if len(keys) > 0 {
			pt.send(context.Background(), presenceMsg[M]{Kind: "beat", Origin: process, Keys: keys})
		}
	}
}

// onAway sets fn to run, by key, when the session's last connection
// closes (true) and when one opens again (false); nil removes it.
func (s *Session) onAway(key string, fn func(away bool)) {
	s.awayMu.Lock()
	defer s.awayMu.Unlock()
	if fn == nil {
		delete(s.awayFns, key)
		return
	}
	if s.awayFns == nil {
		s.awayFns = map[string]func(bool){}
	}
	s.awayFns[key] = fn
}

// connection counts a connection opening (+1) or closing (-1), and runs
// the away functions when the session is left with none, or gets one.
func (s *Session) connection(delta int) {
	s.awayMu.Lock()
	before := s.conns
	s.conns += delta
	after := s.conns
	var fns []func(bool)
	if (before == 0) != (after == 0) {
		for _, fn := range s.awayFns {
			fns = append(fns, fn)
		}
	}
	s.awayMu.Unlock()
	for _, fn := range fns {
		fn(after == 0)
	}
	s.setLeft(after == 0)
}
