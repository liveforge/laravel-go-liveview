package live

import (
	"context"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/liveforge/laravel-go-liveview/internal/watchhook"
)

// Watch keeps a page, or a live component, up to date with a model.
// Embed it, and what the page's data methods return is loaded again when
// a row of that model is created, updated or deleted, by anyone:
//
//	type Products struct {
//		live.Watch[models.Product]
//	}
//
//	func (*Products) Rows(r *web.Request) (ui.Rows[models.Product], error) { … }
//
// Several models are fields of their own:
//
//	type Dashboard struct {
//		Orders   live.Watch[models.Order]
//		Products live.Watch[models.Product]
//	}
//
// A page asks the database only for a change it shows. Its rows are all
// on the screen, or the changed row is one of them: it loads again, at
// most once a second. Otherwise it is one page of a longer list, and the
// browser says "This list has changed", with a button that loads it. A
// page in a hidden browser tab waits until it is looked at. The page
// whose own handler made the change always loads, before the reply.
//
// What loads again is the page's data methods and HandleParams, not its
// Mount; for a component, its data methods and Update (Mount, when it has
// neither).
//
// livelaravel hears model.Create, Update, Save, Delete and Destroy by
// itself. Writes that send no model event, such as a query's Update, and
// types that aren't models say so with Changed.
type Watch[T any] struct{}

func (Watch[T]) watched() reflect.Type { return plainType(reflect.TypeFor[T]()) }

type watchField interface{ watched() reflect.Type }

var watchFieldT = reflect.TypeFor[watchField]()

// isWatch reports whether t is a Watch, not a struct that embeds one.
func isWatch(t reflect.Type) bool {
	return t.Kind() == reflect.Struct && t.NumField() == 0 && t.PkgPath() == reflect.TypeFor[Session]().PkgPath() && t.Implements(watchFieldT)
}

// Changed says rows of T changed, to the pages that Watch it. Model
// writes say so themselves; call it after a write that sends no model
// event, or for a type of your own:
//
//	_, err := model.Query[models.Product]().Where("stock", "=", 0).Update(r, db.Values{"active": false})
//	live.Changed[models.Product](r)
//
// ids are the rows' IDs, when they are known: a page of a longer list
// loads again when it shows one of them.
func Changed[T any](ctx context.Context, ids ...any) { changedType(ctx, reflect.TypeFor[T](), ids) }

func init() {
	watchhook.Changed = changedType
	watchhook.Seq = history.now
	watchhook.SetBus = func(b any) { setBus(b.(Bus)) }
	watchhook.Watch = func(t reflect.Type) { watchesOf(t) }
}

func plainType(t reflect.Type) reflect.Type {
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	return t
}

var (
	watchCache sync.Map // reflect.Type of a page or component -> []reflect.Type
	watchedAny sync.Map // topic -> true, of every type some Watch names
)

// watchesOf are the types t, a page's or component's struct, watches.
func watchesOf(t reflect.Type) []reflect.Type {
	t = plainType(t)
	if t.Kind() != reflect.Struct {
		return nil
	}
	if v, ok := watchCache.Load(t); ok {
		return v.([]reflect.Type)
	}
	var out []reflect.Type
	for i := range t.NumField() {
		f := t.Field(i)
		switch {
		case isWatch(f.Type):
			w := reflect.Zero(f.Type).Interface().(watchField).watched()
			if !slices.Contains(out, w) {
				out = append(out, w)
			}
			watchedAny.Store(watchTopic(w), true)
		case f.Anonymous && f.Type.Kind() == reflect.Struct:
			for _, w := range watchesOf(f.Type) { // a struct several pages share
				if !slices.Contains(out, w) {
					out = append(out, w)
				}
			}
		}
	}
	watchCache.Store(t, out)
	return out
}

func watchTopic(t reflect.Type) string { return "$watch:" + typeKey(t) }

// watchNote is a change on its way to the watchers, across the bus too.
type watchNote struct {
	IDs []string `json:"ids,omitempty"`
	n   uint64   // this process's count of changes, once it heard of it
}

// changeLog numbers the changes this process hears of, and keeps the last
// ones for a page that loaded just before and listens only now.
type changeLog struct {
	mu   sync.Mutex
	n    uint64
	last []loggedChange
}

type loggedChange struct {
	topic string
	watchNote
}

const changesKept = 256

var history changeLog

func (h *changeLog) now() uint64 {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.n
}

func (h *changeLog) add(topic string, note watchNote) watchNote {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.n++
	note.n = h.n
	if len(h.last) == changesKept {
		h.last = slices.Delete(h.last, 0, 1)
	}
	h.last = append(h.last, loggedChange{topic, note})
	return note
}

// since are topic's changes after n; one of unknown rows stands for those
// no longer kept.
func (h *changeLog) since(topic string, n uint64) []watchNote {
	h.mu.Lock()
	defer h.mu.Unlock()
	var out []watchNote
	if len(h.last) == changesKept && h.last[0].n > n+1 {
		out = append(out, watchNote{n: h.last[0].n})
	}
	for _, c := range h.last {
		if c.n > n && c.topic == topic {
			out = append(out, c.watchNote)
		}
	}
	return out
}

// needKey is set on what loads for a watch: the change (uint64) it must
// have seen.
type needKey struct{}

// loadsAt is the last change that a load starting now, with ctx, is sure
// to see.
func loadsAt(ctx context.Context) uint64 {
	if n, ok := ctx.Value(needKey{}).(uint64); ok {
		return n // it may read an answer that began at that change
	}
	return history.now()
}

func changedType(ctx context.Context, t reflect.Type, ids []any) {
	if ctx.Value(needKey{}) != nil {
		// Written while a watch loads: pages would nudge each other forever.
		return
	}
	topic := watchTopic(plainType(t))
	if _, ok := watchedAny.Load(topic); !ok {
		return // no page watches it
	}
	note := watchNote{}
	for _, id := range ids {
		note.IDs = append(note.IDs, idText(reflect.ValueOf(id)))
	}
	nudgeLocal(ctx, topic, note)
	if b := currentBus(); b != nil {
		toBus(ctx, b, topic, note)
	}
}

// nudgeLocal gives a change to this process's watchers. The session whose
// handler runs loads at its end, whatever it shows.
func nudgeLocal(ctx context.Context, topic string, note watchNote) {
	note = history.add(topic, note)
	self, _ := ctx.Value(sessionKey{}).(*Session)
	hub.mu.RLock()
	var to []*rowWatcher
	for l := range hub.topics[topic] {
		if l.watch != nil {
			to = append(to, l.watch)
		}
	}
	hub.mu.RUnlock()
	for _, w := range to {
		if w.s == self && self.own.add(w, note.n) {
			continue
		}
		w.nudge(topic, note)
	}
}

// ownChanges are what the session's running handler changed of what the
// session watches.
type ownChanges struct {
	mu   sync.Mutex
	open bool // a handler runs
	by   map[*rowWatcher]uint64
}

func (o *ownChanges) start() {
	o.mu.Lock()
	o.open, o.by = true, nil
	o.mu.Unlock()
}

func (o *ownChanges) add(w *rowWatcher, n uint64) bool {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.open {
		if o.by == nil {
			o.by = map[*rowWatcher]uint64{}
		}
		o.by[w] = n
	}
	return o.open
}

func (o *ownChanges) take() map[*rowWatcher]uint64 {
	o.mu.Lock()
	defer o.mu.Unlock()
	by := o.by
	o.open, o.by = false, nil
	return by
}

// reloadOwn loads what the handler that ran changed, and returns where
// the render starts, which was path; s.mu is held.
func (s *Session) reloadOwn(ctx context.Context, path string) (string, error) {
	for w := range s.own.take() {
		if err := s.reloadWatch(ctx, w.path); err != nil {
			return path, err
		}
		if inLayout(w.path) && !inLayout(path) {
			s.layout.stale = true // drawn beside the page
			continue
		}
		path = common(path, w.path, false)
	}
	return path, nil
}

// forWatches is ctx for a batch that only loads for watches: what it
// must see, and Config.WatchReads.
func (s *Session) forWatches(ctx context.Context, batch []inbound) context.Context {
	need := uint64(0)
	for _, in := range batch {
		w := in.l.watch
		if w == nil {
			return ctx
		}
		w.mu.Lock()
		need = max(need, w.due)
		w.mu.Unlock()
	}
	ctx = context.WithValue(ctx, needKey{}, need)
	if s.e.cfg.WatchReads != nil {
		ctx = s.e.cfg.WatchReads(ctx, need)
	}
	return bindRequest(ctx)
}

// endOwn is for a handler that failed after a write: its page still hears
// of it, as the others do.
func (s *Session) endOwn() {
	for w, n := range s.own.take() {
		w.mu.Lock()
		if w.due = max(w.due, n); !w.gone {
			w.act()
		}
		w.mu.Unlock()
	}
}

// rowWatcher is a page or live component that watches: what it shows, and
// what changed since it loaded. Its lock is taken last, and never held
// over a load.
type rowWatcher struct {
	s     *Session
	path  string
	owner any // the page or component: another at the same place is new
	types map[string]reflect.Type

	mu     sync.Mutex
	base   *base
	screen screen
	newest uint64         // the last change of what it watches
	due    uint64         // the last one that it must load
	recent []loggedChange // those not on the screen as it was
	stale  bool           // the browser says the list has changed
	last   time.Time      // when it loaded for a change
	timer  *time.Timer    // the next load
	gone   bool
}

// screen is what the last render of a watcher shows.
type screen struct {
	asOf uint64 // the last change its values are sure to have seen
	of   map[string]shownRows
}

type shownRows struct {
	ids  map[string]bool
	part bool // one page of a longer list
}

func (sc screen) shows(topic string, ids []string) bool {
	rows := sc.of[topic]
	return !rows.part || slices.ContainsFunc(ids, func(id string) bool { return rows.ids[id] })
}

// watchEvery is how often a watcher loads for others' changes.
const watchEvery = time.Second

func (w *rowWatcher) nudge(topic string, note watchNote) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.gone || note.n <= w.screen.asOf {
		return
	}
	w.newest = max(w.newest, note.n)
	if w.screen.shows(topic, note.IDs) {
		w.due = max(w.due, note.n)
	} else {
		// A render under way may be drawing it: asked again then.
		if len(w.recent) == 64 {
			w.recent = slices.Delete(w.recent, 0, 1)
		}
		w.recent = append(w.recent, loggedChange{topic, note})
	}
	w.act()
}

// act does what the changes ask for; w.mu is held.
func (w *rowWatcher) act() {
	switch {
	case w.s.unseen():
		// Nobody looks at it: once they do.
	case w.due > w.screen.asOf:
		if w.timer != nil {
			return
		}
		wait, now := time.Duration(0), time.Now()
		if now.Sub(w.last) < watchEvery {
			// On the whole second, with every other page that waits: what
			// they load at once is asked for once.
			wait = now.Truncate(watchEvery).Add(watchEvery).Sub(now)
		}
		w.timer = time.AfterFunc(wait, w.load)
	case w.newest > w.screen.asOf && !w.stale:
		w.stale = true
		w.s.enqueue(serverMsg{T: "ok", Patch: Patch{JS: []Command{{Op: "stale", Arg: w.path}}}})
	}
}

// load hands the reload to the session's inbox, which runs it as an
// event's handler.
func (w *rowWatcher) load() {
	w.mu.Lock()
	w.timer = nil
	if w.gone || w.s.unseen() || w.due <= w.screen.asOf {
		w.mu.Unlock()
		return
	}
	w.last = time.Now()
	l := &listener{s: w.s, path: w.path, topic: "a watched change", base: w.base, watch: w}
	w.mu.Unlock()
	ctx := context.Background()
	if l.base != nil {
		ctx = l.base.r.Context()
	}
	w.s.deliver(ctx, l, watchNote{})
}

func (w *rowWatcher) close() {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.gone = true
	if w.timer != nil {
		w.timer.Stop()
		w.timer = nil
	}
}

// drawn takes what a render shows, and drops the changes it has seen. It
// returns whether the browser's line that the list changed goes.
func (w *rowWatcher) drawn(sc screen, b *base) (fresh bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.screen = sc
	if b != nil {
		w.base = b
	}
	w.recent = slices.DeleteFunc(w.recent, func(c loggedChange) bool {
		if c.n > sc.asOf && sc.shows(c.topic, c.IDs) {
			w.due = max(w.due, c.n)
			return true
		}
		return c.n <= sc.asOf
	})
	if w.stale && w.newest <= sc.asOf {
		w.stale, fresh = false, true
	}
	w.act()
	return fresh
}

// watching reports whether the page or one of its live components
// watches.
func (s *Session) watching() bool {
	if len(watchesOf(reflect.TypeOf(s.page))) > 0 {
		return true
	}
	for _, en := range s.comps {
		if len(watchesOf(en.ct.typ)) > 0 {
			return true
		}
	}
	return false
}

// watch follows a render: watchers come and go with the page and its
// components, and each takes what it shows now; s.mu is held.
func (s *Session) watch(ctx context.Context) {
	if !s.toldWatch && s.watching() {
		s.toldWatch = true // a navigate, or a component drawn later
		s.js = append(s.js, Command{Op: "watch"})
	}
	if !s.joined {
		return
	}
	var b *base
	if got, ok := ctx.Value(baseKey{}).(base); ok {
		b = &base{r: got.r}
	}
	seen := map[string]bool{}
	s.watchOne(b, "", s.page, s.fieldsAt, seen)
	for path, en := range s.comps {
		s.watchOne(b, path, en.inst.Interface(), en.fieldsAt, seen)
	}
	for path, w := range s.watchers {
		if !seen[path] {
			s.unwatch(w)
		}
	}
}

func (s *Session) watchOne(b *base, path string, owner any, fieldsAt uint64, seen map[string]bool) {
	types := watchesOf(reflect.TypeOf(owner))
	if len(types) == 0 {
		return
	}
	seen[path] = true
	w := s.watchers[path]
	if w != nil && (w.owner != owner || w.isGone()) {
		s.unwatch(w)
		w = nil
	}
	if w != nil {
		if w.drawn(s.screenOf(path, owner, w.types, fieldsAt), b) {
			s.js = append(s.js, Command{Op: "fresh", Arg: path})
		}
		return
	}
	w = &rowWatcher{s: s, path: path, owner: owner, types: map[string]reflect.Type{}}
	for _, t := range types {
		w.types[watchTopic(t)] = t
	}
	w.drawn(s.screenOf(path, owner, w.types, fieldsAt), b)
	if s.watchers == nil {
		s.watchers = map[string]*rowWatcher{}
	}
	s.watchers[path] = w
	for topic := range w.types {
		hub.add(&listener{s: s, path: path, topic: topic, typ: reflect.TypeFor[watchNote](), watch: w, gone: w.close})
	}
	s.listening.Store(true)
	// What changed between the load and now.
	for topic := range w.types {
		for _, note := range history.since(topic, w.screen.asOf) {
			w.nudge(topic, note)
		}
	}
}

func (w *rowWatcher) isGone() bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.gone
}

func (s *Session) unwatch(w *rowWatcher) {
	delete(s.watchers, w.path)
	w.mu.Lock()
	stale := w.stale
	w.mu.Unlock()
	if stale {
		s.js = append(s.js, Command{Op: "fresh", Arg: w.path})
	}
	hub.dropWatch(w)
	w.close()
}

func (h *pubsub) dropWatch(w *rowWatcher) {
	h.mu.Lock()
	var gone []func()
	for l := range h.bySession[w.s] {
		if l.watch == w {
			gone = append(gone, h.removeLocked(l)...)
		}
	}
	h.mu.Unlock()
	runGone(gone)
}

// setHidden is the browser saying its tab is hidden, or shown again.
func (s *Session) setHidden(hidden bool) {
	s.hidden.Store(hidden)
	if !hidden {
		s.actWatchers()
	}
}

// setLeft is for a page whose last connection closed, as a tab's does,
// or that has one again: its session waits a while for it.
func (s *Session) setLeft(left bool) {
	if s.left.Swap(left) && !left {
		go s.actWatchers() // a handler may hold the session
	}
}

// unseen reports that nobody looks at the page.
func (s *Session) unseen() bool { return s.hidden.Load() || s.left.Load() }

// actWatchers has the page's watchers do what waited to be looked at.
func (s *Session) actWatchers() {
	s.mu.Lock()
	ws := slices.Collect(maps.Values(s.watchers))
	s.mu.Unlock()
	for _, w := range ws {
		w.mu.Lock()
		if !w.gone {
			w.act()
		}
		w.mu.Unlock()
	}
}

// refreshEvent is the browser's: load what the list's line says changed.
const refreshEvent = "$refresh"

func (s *Session) refreshStale() {
	for path, w := range s.watchers {
		w.mu.Lock()
		stale, n := w.stale, w.newest
		w.mu.Unlock()
		if stale && s.watchers[path] == w {
			s.own.add(w, n)
		}
	}
}

// reloadWatch loads the data of the page (path ""), or of a live
// component, again; s.mu is held.
func (s *Session) reloadWatch(ctx context.Context, path string) error {
	s.deferMu.Lock()
	for key := range s.deferred {
		if s.deferOwner(key) == path {
			delete(s.deferred, key)
		}
	}
	s.deferMu.Unlock()
	if path == "" {
		return s.refresh(ctx)
	}
	en := s.comps[path]
	if en == nil {
		return nil
	}
	ctx = bindRequest(context.WithValue(ctx, componentKey{}, path))
	injectRequest(ctx, en.inst.Interface())
	hook := "Update"
	if !en.inst.MethodByName(hook).IsValid() {
		if hook = "Mount"; !en.inst.MethodByName(hook).IsValid() || hasDeferred(en.ct.typ) {
			return nil
		}
	}
	en.fieldsAt = loadsAt(ctx)
	if en.component().load.record > 0 { // async on its tag
		en.component().load.record++
		s.loadMount(ctx, path, en, hook)
		return nil
	}
	return callHook(en.inst, hook, ctx, nil)
}

// deferOwner is the live component whose render a kept value is of, or ""
// for the page: a stateless component's are its caller's. s.mu is held.
func (s *Session) deferOwner(key string) string {
	at, _, _ := strings.Cut(key, "\x00")
	for at != "" && s.comps[at] == nil {
		i := strings.LastIndexByte(at, '/')
		if i < 0 {
			return ""
		}
		at = at[:i]
	}
	return at
}

// screenOf reads what the owner at path shows: the lists its data methods
// returned, and those it keeps in fields.
func (s *Session) screenOf(path string, owner any, types map[string]reflect.Type, fieldsAt uint64) screen {
	var lists []shownList
	asOf, any := uint64(0), false
	s.deferMu.Lock()
	for key, v := range s.deferred {
		if s.deferOwner(key) != path {
			continue
		}
		lists = findLists(reflect.ValueOf(v), lists, 0)
		if at := s.deferAt[key]; !any || at < asOf {
			asOf, any = at, true
		}
	}
	s.deferMu.Unlock()
	n := len(lists)
	ov := reflect.ValueOf(owner).Elem()
	for i := range ov.NumField() {
		if f := ov.Type().Field(i); f.IsExported() && !f.Anonymous && !injectedField(f) {
			lists = findLists(ov.Field(i), lists, 1)
		}
	}
	if len(lists) > n && fieldsAt < asOf || !any {
		asOf = fieldsAt
	}
	sc := screen{asOf: asOf, of: map[string]shownRows{}}
	for topic, t := range types {
		// The lists of the model itself; without one, any, whose rows may
		// be a struct of its columns.
		own := slices.ContainsFunc(lists, func(l shownList) bool { return l.elem == t })
		rows := shownRows{ids: map[string]bool{}}
		for _, l := range lists {
			if own && l.elem != t {
				continue
			}
			rows.part = rows.part || l.part
			for i := range l.items.Len() {
				if id, ok := idOf(l.items.Index(i)); ok {
					rows.ids[id] = true
				}
			}
		}
		sc.of[topic] = rows
	}
	return sc
}

type shownList struct {
	items reflect.Value
	elem  reflect.Type
	part  bool
}

// findLists adds the lists of structs in v: a slice, a page of rows
// (ui.Rows, a framework paginator), or either in a struct's fields.
func findLists(v reflect.Value, out []shownList, depth int) []shownList {
	for v.Kind() == reflect.Pointer || v.Kind() == reflect.Interface {
		if v.IsNil() {
			return out
		}
		if l, ok := paginated(v); ok {
			return append(out, l)
		}
		v = v.Elem()
	}
	switch v.Kind() {
	case reflect.Slice, reflect.Array:
		if e := plainType(v.Type().Elem()); e.Kind() == reflect.Struct && e != timeType {
			out = append(out, shownList{items: v, elem: e})
		}
	case reflect.Struct:
		if v.Type() == timeType || v.Type() == urlType.Elem() || depth > 2 {
			return out
		}
		items, total := v.FieldByName("Items"), v.FieldByName("Total")
		if items.IsValid() && items.Kind() == reflect.Slice && total.IsValid() && total.CanInt() {
			return append(out, shownList{items: items, elem: plainType(items.Type().Elem()), part: total.Int() > int64(items.Len())})
		}
		for i := range v.NumField() {
			if v.Type().Field(i).IsExported() {
				out = findLists(v.Field(i), out, depth+1)
			}
		}
	}
	return out
}

// paginated is the framework's paginators, which have methods for what
// ui.Rows has fields.
func paginated(v reflect.Value) (shownList, bool) {
	if v.Kind() != reflect.Pointer || v.Type().Elem().PkgPath() != "go.laravel.com/pagination" {
		return shownList{}, false
	}
	m := v.MethodByName("Items")
	if !m.IsValid() || m.Type().NumIn() != 0 || m.Type().NumOut() != 1 || m.Type().Out(0).Kind() != reflect.Slice {
		return shownList{}, false
	}
	items := m.Call(nil)[0]
	l := shownList{items: items, elem: plainType(items.Type().Elem()), part: true}
	if total, ok := v.Interface().(interface{ Total() int }); ok {
		l.part = total.Total() > items.Len()
	}
	return l, true
}

var timeType = reflect.TypeFor[time.Time]()

// idOf is the row's ID field.
func idOf(v reflect.Value) (string, bool) {
	for v.Kind() == reflect.Pointer {
		if v.IsNil() {
			return "", false
		}
		v = v.Elem()
	}
	if v.Kind() != reflect.Struct {
		return "", false
	}
	index := idIndex(v.Type())
	if index == nil {
		return "", false
	}
	f, err := v.FieldByIndexErr(index)
	if err != nil {
		return "", false // in an embedded pointer that is nil
	}
	return idText(f), true
}

var idFields sync.Map // reflect.Type -> []int, nil without one

func idIndex(t reflect.Type) []int {
	if v, ok := idFields.Load(t); ok {
		return v.([]int)
	}
	var index []int
	if f, ok := t.FieldByName("ID"); ok {
		index = f.Index
	}
	idFields.Store(t, index)
	return index
}

func idText(v reflect.Value) string {
	for v.Kind() == reflect.Pointer && !v.IsNil() {
		if _, ok := v.Interface().(fmt.Stringer); ok {
			break
		}
		v = v.Elem()
	}
	if !v.IsValid() || !v.CanInterface() {
		return ""
	}
	return fmt.Sprint(v.Interface())
}
