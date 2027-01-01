package live

import (
	"container/list"
	"encoding/binary"
	"fmt"
	"hash/maphash"
	"log"
	"math"
	"reflect"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"text/template/parse"
	"time"
)

// Drawings used again. A list's rows are mostly the same for everyone who
// looks at it, and the same again when someone comes back. What one page
// drew is kept for the others: the body of a Pure component (pure.go), the
// content of a Slot[T], and a range's item that draws components.
//
// A drawing is found by all it was drawn from, as change tracking knows it:
// the values it reads, and what the page's methods and the context
// functions it called answered, which are asked again each time. So what
// differs between visitors (their name, a button behind can) is a drawing
// of its own. One that called a method of the app's own types isn't kept,
// as that may read the clock, unless the type promises otherwise (Pure).
//
// In tests, and with LIVE_VERIFY=1, a drawing is made again each time it
// would be used, and compared.
type reuse struct {
	shards [16]reuseShard
	most   int // bytes a shard keeps
	// once are the drawings seen one time: a second one is kept, so that
	// what is never drawn again costs no memory.
	once [1 << 11][8]atomic.Uint64
	turn atomic.Uint32
}

// reuseKey is what a drawing is found by: wide enough that no two of all
// visitors' ever meet.
type reuseKey [2]uint64

type reuseShard struct {
	sync.Mutex
	by    map[reuseKey]*list.Element
	order list.List // of *reused, the last used first
	size  int
}

type reused struct {
	key  reuseKey
	html string
	logs []*drawLog // instead: the calls the drawings of a key's values made
	size int
	used time.Time
}

const (
	defaultReuse = 32 << 20
	// reuseIdle is how long a drawing no one asks for is kept.
	reuseIdle = 10 * time.Minute
	// maxLogs is how many ways a drawing's calls may go, each tried in turn.
	maxLogs = 2
)

func newReuse(bytes int) *reuse {
	if bytes == 0 {
		bytes = defaultReuse
	}
	if bytes < 0 {
		return nil
	}
	u := &reuse{}
	u.most = bytes / len(u.shards)
	for i := range u.shards {
		u.shards[i].by = map[reuseKey]*list.Element{}
	}
	return u
}

func (u *reuse) shard(k reuseKey) *reuseShard { return &u.shards[k[0]%uint64(len(u.shards))] }

func (u *reuse) get(k reuseKey) *reused {
	s := u.shard(k)
	s.Lock()
	defer s.Unlock()
	el := s.by[k]
	if el == nil {
		return nil
	}
	s.order.MoveToFront(el)
	r := el.Value.(*reused)
	r.used = time.Now()
	return r
}

// put keeps r, which isn't changed after.
func (u *reuse) put(r *reused) {
	r.size = len(r.html) + 200
	for _, l := range r.logs {
		r.size += 100 * len(l.calls)
	}
	s := u.shard(r.key)
	if r.size > u.most/2 {
		return // it would push out everything else
	}
	r.used = time.Now()
	s.Lock()
	defer s.Unlock()
	if el := s.by[r.key]; el != nil {
		s.drop(el)
	}
	s.by[r.key] = s.order.PushFront(r)
	s.size += r.size
	for s.size > u.most {
		s.drop(s.order.Back())
	}
}

func (s *reuseShard) drop(el *list.Element) {
	r := s.order.Remove(el).(*reused)
	delete(s.by, r.key)
	s.size -= r.size
}

// sweep lets go of what wasn't used since before.
func (u *reuse) sweep(before time.Time) {
	if u == nil {
		return
	}
	for i := range u.shards {
		s := &u.shards[i]
		s.Lock()
		for el := s.order.Back(); el != nil && el.Value.(*reused).used.Before(before); el = s.order.Back() {
			s.drop(el)
		}
		s.Unlock()
	}
}

// again reports whether k was met before, lately.
func (u *reuse) again(k reuseKey) bool {
	met := &u.once[k[0]>>4%uint64(len(u.once))]
	for i := range met {
		switch had := met[i].Load(); {
		case had == k[1]:
			return true
		case had == 0 && met[i].CompareAndSwap(0, k[1]):
			return false
		}
	}
	// The places take turns: two that keep meeting here both stay.
	met[u.turn.Add(1)%uint32(len(met))].Store(k[1])
	return false
}

// find is the drawing of key for the page whose data is root, with the
// calls it makes and what they answer now.
func (s *templateSet) find(u *reuse, key reuseKey, root any) (string, *drawLog, bool) {
	known := u.get(key)
	if known == nil {
		return "", nil, false
	}
	for _, l := range known.logs {
		now := s.remake(l, root)
		if now == nil {
			continue
		}
		k, ok := now.key(key)
		if !ok {
			continue
		}
		if r := u.get(k); r != nil {
			return r.html, now, true
		}
	}
	return "", nil, false
}

// keep keeps a drawing, the second time it is made.
func (s *templateSet) keep(u *reuse, key reuseKey, l *drawLog, html string) {
	k, ok := l.key(key)
	if !ok || !u.again(k) {
		return
	}
	known := u.get(key)
	var logs []*drawLog
	if known != nil {
		logs = known.logs
	}
	for _, had := range logs {
		if had.sameCalls(l) {
			u.put(&reused{key: k, html: html})
			return
		}
	}
	logs = append([]*drawLog{l}, logs...)
	u.put(&reused{key: key, logs: logs[:min(len(logs), maxLogs)]})
	u.put(&reused{key: k, html: html})
}

// reusing draws the part called name, or finds it drawn. draw is the real
// one; inner says it is part of an instance's own tree, whose marks count
// parts where they stand: a drawing used elsewhere has none.
func (s *templateSet) reusing(r *renderPass, root any, key reuseKey, name string, inner bool, draw func() (string, error)) (string, *drawLog, error) {
	u, around := r.s.e.reuse, r.log
	// An instance's body is drawn whole, not without what this browser has,
	// for the others to use.
	really := func(track bool) (string, *drawLog, error) {
		was := r.s.track
		r.log, r.s.track = &drawLog{}, was && track
		if inner {
			r.unmarked++
		}
		html, err := draw()
		if inner {
			r.unmarked--
		}
		l := r.log
		r.log, r.s.track = around, was
		return html, l, err
	}
	// One that turned out not to be is drawn the same way, without marks:
	// each drawing of a page is then as the last.
	if _, no := s.spoiled.Load(name); no {
		html, l, err := really(inner)
		around.take(l)
		return html, l, err
	}
	if html, l, ok := s.find(u, key, root); ok {
		if verifyTracking {
			now, _, err := really(false)
			if err != nil {
				return "", nil, err
			}
			if now != html {
				err := fmt.Errorf("live: %s was drawn before from the same values, but differs now: something it calls reads more than its arguments. If that is a method of a type that embeds live.Pure, take that out; otherwise set Config.DrawingMemory to -1 and report it", name)
				log.Print(err)
				return "", nil, err
			}
		}
		around.take(l)
		return html, l, nil
	}
	html, l, err := really(inner)
	around.take(l)
	switch {
	case err != nil:
	case l.bad || l.impure:
		s.spoiled.Store(name, true)
	case strings.Contains(html, mKeep): // what this browser has isn't drawn
	default:
		if own, ok := l.own(); ok {
			s.keep(u, key, own, html)
		} else {
			s.spoiled.Store(name, true)
		}
	}
	return html, l, err
}

// own is the calls with arguments of their own. Another page makes them
// again, so they can't have what this one goes on changing: ok is false
// when one was given a whole row.
func (l *drawLog) own() (*drawLog, bool) {
	plain := func(t reflect.Type) bool {
		return t.Kind() <= reflect.Complex128 || t.Kind() == reflect.String || t == timeType
	}
	out := &drawLog{calls: slices.Clone(l.calls)}
	for i, c := range out.calls {
		args := slices.Clone(c.args)
		for j, a := range args {
			v := reflect.ValueOf(a)
			switch {
			case !v.IsValid() || plain(v.Type()):
			case v.Kind() == reflect.Pointer && plain(v.Type().Elem()):
				if !v.IsNil() {
					p := reflect.New(v.Type().Elem())
					p.Elem().Set(v.Elem())
					args[j] = p.Interface()
				}
			default:
				return nil, false
			}
		}
		out.calls[i].args = args
	}
	return out, true
}

// reuses reports whether r takes parts from those drawn before.
func (r *renderPass) reuses() bool { return r.s != nil && r.ahead == nil && r.s.e.reuse != nil }

// slotKey starts the key of what a Slot[T]'s content draws: everything but
// the value it is given. ok is false when it can't be told.
func (s *templateSet) slotKey(r *renderPass, e slotEntry, root, dot any, live bool) (reuseKey, bool) {
	f, err := frameOf(root)
	if err != nil {
		return reuseKey{}, false
	}
	h := newDigest()
	defer h.free()
	h.text(s.id)
	h.text(f.cid)
	h.tag(0)
	h.bool(live)
	if sc, ok := dot.(slotScope); ok {
		if !hashValue(h, reflect.ValueOf(sc.vars), 0, nil) {
			return reuseKey{}, false
		}
		dot = sc.dot
	}
	if !s.slotHash(h, f, e, root, dot) {
		return reuseKey{}, false
	}
	return h.key(), true
}

// with is key for the value v.
func (k reuseKey) with(v any) (reuseKey, bool) {
	h := newDigest()
	defer h.free()
	h.num(k[0])
	h.num(k[1])
	ok := hashValue(h, reflect.ValueOf(&v).Elem(), 0, nil)
	return h.key(), ok
}

// in is key for the instance cid, whose id the markup has.
func (k reuseKey) in(cid string) reuseKey {
	got, _ := k.with(cid)
	return got
}

// digest gathers the bytes a hash is made of.
type digest struct{ b []byte }

var digests = sync.Pool{New: func() any { return &digest{} }}

func newDigest() *digest {
	d := digests.Get().(*digest)
	d.b = d.b[:0]
	return d
}

func (d *digest) free() {
	if cap(d.b) <= 1<<20 {
		digests.Put(d)
	}
}

func (d *digest) tag(c byte)      { d.b = append(d.b, c) }
func (d *digest) text(s string)   { d.b = append(d.b, s...) }
func (d *digest) bytes(b []byte)  { d.b = append(d.b, b...) }
func (d *digest) num(n uint64)    { d.b = binary.LittleEndian.AppendUint64(d.b, n) }
func (d *digest) float(f float64) { d.num(math.Float64bits(f)) }
func (d *digest) bool(b bool)     { d.tag(byte(1 + btoi(b))) }

var seed2 = maphash.MakeSeed()

func (d *digest) Sum64() uint64 { return maphash.Bytes(seed, d.b) }
func (d *digest) key() reuseKey { return reuseKey{maphash.Bytes(seed, d.b), maphash.Bytes(seed2, d.b)} }

// settled reports whether the methods of t, one of them called name, say
// the same each time of the same value: those of the types below, of the
// components and of what embeds Pure, and of a string with a name, as an
// enumeration is.
func settled(t reflect.Type, name string) bool {
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	switch t.Kind() {
	case reflect.String, reflect.Array:
		return true
	case reflect.Struct:
		if isPure(t) {
			return true
		}
		if _, ok := t.FieldByName("Component"); ok && componentMethods[name] {
			return true
		}
	}
	return settledPackages[t.PkgPath()] || t.PkgPath() == slotPackage && strings.HasPrefix(t.Name(), "Slot[")
}

var slotPackage = reflect.TypeFor[Slot[int]]().PkgPath()

var settledPackages = map[string]bool{"time": true, "net/url": true, "html/template": true, "math/big": true, "net/netip": true,
	"database/sql": true, "encoding/json": true, "github.com/shopspring/decimal": true}

// unsettled notes that what is being drawn may not be the same again.
func (x *run) unsettled() {
	if f, err := frameOf(x.data); err == nil && f.r.log != nil {
		f.r.log.impure = true
	}
}

// says is unsettled for a value printed by methods of its own.
func (x *run) says(v reflect.Value) {
	if !v.IsValid() {
		return
	}
	t := v.Type()
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	if t.NumMethod() == 0 && reflect.PointerTo(t).NumMethod() == 0 && t.Kind() <= reflect.Complex128 || settled(t, "") {
		return
	}
	x.unsettled()
}

// item compiles a range item's check, which lvSkip makes: one that draws
// components is taken from those drawn before. nil when it isn't one.
func (c *compiling) item(pipe *parse.PipeNode, list, elseList *parse.ListNode) step {
	if len(pipe.Cmds) != 1 || len(pipe.Decl) != 1 || elseList == nil || len(list.Nodes) < 2 {
		return nil
	}
	args := pipe.Cmds[0].Args
	if !isIdent(args[0], "lvSkip") || len(args) < 4 {
		return nil
	}
	n, ok := args[2].(*parse.NumberNode)
	if !ok || !part(int(n.Int64)).reuse {
		return nil
	}
	id := int(n.Int64)
	with := c.args(args[3:])
	root := c.arg(args[1])
	var body step
	c.within(func() {
		c.declare(pipe.Decl[0].Ident[0])
		c.within(func() { body = c.list(&parse.ListNode{NodeType: parse.NodeList, Nodes: list.Nodes[1:]}) })
	})
	name := fmt.Sprintf("an item of a list in %s (part %d)", c.prog.name, id)
	return func(x *run, dot reflect.Value) flow {
		x.at = pipe
		data := anyOf(root.eval(x, dot))
		vals := make([]any, len(with))
		for i := range with {
			vals[i] = anyOf(with[i].raw(x, dot))
		}
		f, err := frameOf(data)
		if err != nil || f.r.s == nil {
			return body(x, dot)
		}
		s := c.set.of
		use := s != nil && f.r.reuses()
		mark, key, ok := checkPart(f, data, id, vals[0], use, vals[1:])
		if cap(mark) > 1 {
			x.w.Write(mark[:cap(mark)])
		}
		if len(mark) == 0 {
			return next // the browser has it
		}
		if !use || !ok {
			return body(x, dot)
		}
		at := x.w.Len()
		ended := next
		html, _, err := s.reusing(f.r, data, key, name, true, func() (string, error) {
			from := x.w.Len()
			ended = body(x, dot)
			out := string(x.w.Bytes()[from:])
			x.w.Truncate(from)
			if ended != next {
				f.r.log.bad = true // a {{continue}}, which ends more than itself
			}
			return out, nil
		})
		if err != nil {
			x.fail("%w", err)
		}
		x.w.Truncate(at)
		x.w.WriteString(html)
		return ended
	}
}
