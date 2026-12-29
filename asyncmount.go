package live

import (
	"context"
	"fmt"
	"html/template"
	"reflect"
	"strconv"
	"strings"
	"time"
)

// A live component mounts before it is drawn: the page waits for its
// Mount. With async on its tag it is drawn at once, from its props, and
// Mount runs in the background:
//
//	<FacilityForm v-bind="editing" async />
//
// Mount runs on a copy, whose values take the component's place in one
// step, drawn as any patch. Until then the browser holds the component's
// events, and keeps what the user changes in its inputs (client/live.js).
// Closing it, or giving it other props, cancels the run.

// loadEvent runs a failed async Mount again.
const loadEvent = "$load"

// asyncMounts reports why a component can't mount in the background; ""
// when it can.
func asyncMounts(ct *componentType) string {
	if !ct.live {
		return "isn't a live component"
	}
	pt := reflect.PointerTo(ct.typ)
	_, mount := pt.MethodByName("Mount")
	_, update := pt.MethodByName("Update")
	if !mount && !update {
		return "has no Mount to run in the background"
	}
	for i := 0; i < ct.typ.NumField(); i++ {
		f := ct.typ.Field(i)
		if f.Type == uploadType || reflect.PointerTo(f.Type).Implements(reflect.TypeFor[pendingAsync]()) || reflect.PointerTo(f.Type).Implements(reflect.TypeFor[streamer]()) {
			return "has the field " + f.Name + ", which a copy of it can't share"
		}
	}
	return ""
}

// loadMount runs hook (Mount or Update) of en on a copy, in the
// background, and takes its values once it is done; s.mu is held.
func (s *Session) loadMount(ctx context.Context, path string, en *liveEntry, hook string) {
	en.load.Cancel()
	comp := en.component()
	comp.load.on = true
	comp.load.changes++
	en.loadHook, comp.load.failed = hook, ""
	copied := reflect.New(en.ct.typ)
	copied.Elem().Set(en.inst.Elem())
	t := en.ct.typ
	for i := 0; i < t.NumField(); i++ { // a State of its own: the page's isn't written from here
		if f := t.Field(i); f.IsExported() && isState(f.Type) {
			st := copied.Elem().Field(i)
			was := st.Addr().Interface().(stateValuer).stateValue()
			st.SetZero()
			_ = st.Addr().Interface().(stateRef).setAny(was)
		}
	}
	before := reflect.New(t).Elem()
	before.Set(copied.Elem())
	states := map[int]any{}
	for i := 0; i < t.NumField(); i++ {
		if f := t.Field(i); f.IsExported() && isState(f.Type) {
			states[i] = copied.Elem().Field(i).Addr().Interface().(stateValuer).stateValue()
		}
	}
	work := func(ctx context.Context) (reflect.Value, error) {
		injectRequest(ctx, copied.Interface())
		return copied, callHook(copied, hook, ctx, nil)
	}
	en.load.then = func(ctx context.Context, got reflect.Value, err error) {
		if s.comps[path] != en {
			return
		}
		comp.load.on = false
		comp.load.changes++
		if err != nil {
			comp.load.failed = s.e.failure(ctx, err).Message
			return
		}
		en.takeLoaded(before, got.Elem(), states)
	}
	en.load.Start(context.WithValue(withSession(ctx, s), componentKey{}, path), work)
}

// stopLoad forgets a load, and that one failed.
func (en *liveEntry) stopLoad() {
	comp := en.component()
	if comp.load.on || comp.load.failed != "" {
		en.load.Cancel()
		comp.load.on, comp.load.failed = false, ""
		comp.load.changes++
	}
}

// takeLoaded gives a component what its Mount set on the copy got, which
// began as before. What an event or its caller changed meanwhile stays.
func (en *liveEntry) takeLoaded(before, got reflect.Value, states map[int]any) {
	to, t := en.inst.Elem(), en.ct.typ
	keep := map[int]reflect.Value{}
	for i := 0; i < t.NumField(); i++ {
		f := t.Field(i)
		if !f.IsExported() {
			continue // set whole, below: the component's own
		}
		own := isState(f.Type) || f.Type == slotT || f.Type == attrsT || injectedField(f)
		for _, as := range en.ct.argSlots {
			own = own || as.index == i
		}
		if own || !reflect.DeepEqual(to.Field(i).Interface(), before.Field(i).Interface()) {
			v := reflect.New(f.Type).Elem()
			v.Set(to.Field(i))
			keep[i] = v
		}
	}
	set := map[int]any{}
	for i, was := range states {
		if now := got.Field(i).Addr().Interface().(stateValuer).stateValue(); !reflect.DeepEqual(now, was) {
			set[i] = now
		}
	}
	comp := *en.component()
	to.Set(got)
	*en.component() = comp
	for i, v := range keep {
		to.Field(i).Set(v)
	}
	for i, v := range set {
		_ = to.Field(i).Addr().Interface().(stateRef).setAny(v)
	}
}

// Loading reports whether the component's Mount runs in the background
// (async on its tag). Its template reads it as {{ if Loading }}.
func (c *Component) Loading() bool { return c.load.on }

// defaultLoadingDelay is Config.LoadingDelay's: a load that takes less
// shows no "Loading" at all.
const defaultLoadingDelay = 200 * time.Millisecond

// loadingDelay is the delay of a component's tag, or else the app's, in
// milliseconds.
func (e *Engine) loadingDelay(own string) (int, error) {
	if own == "" {
		d := e.cfg.LoadingDelay
		if d == 0 {
			d = defaultLoadingDelay
		}
		return max(0, int(d.Milliseconds())), nil
	}
	n, err := strconv.Atoi(own)
	if err != nil || n < 0 {
		return 0, fmt.Errorf("live: delay=%q: it is a number of milliseconds, 0 or more", own)
	}
	return n, nil
}

// hasAsync reports whether tag has async, and not as its component's
// prop: then its delay is the load's.
func hasAsync(tag *tagToken, ct *componentType) bool {
	if _, own := ct.props["async"]; own {
		return false
	}
	for _, a := range tag.attrs {
		if strings.TrimPrefix(a.name, ":") == "async" {
			return true
		}
	}
	return false
}

// loadState is how a component's async Mount goes.
type loadState struct {
	on      bool
	failed  string // what to say when it failed
	record  int    // which props it is for; 0 when it never was async
	changes int    // how often it began or ended
	delay   int    // milliseconds before the browser shows what says it loads
}

// attrs mark a component that is loading, or whose load failed, for the
// browser.
func (l loadState) attrs(cid string) []any {
	if cid == aheadCID || !l.on && l.failed == "" {
		return nil
	}
	out := []any{"data-lv-loading", l.record}
	if l.on && l.delay > 0 {
		out = append(out, "data-lv-delay", l.delay)
	}
	if l.failed != "" {
		out = append(out, "data-lv-failed", true)
	}
	return out
}

func (en *liveEntry) component() *Component {
	return en.inst.Interface().(componentHolder).liveComponent()
}

// loadedBody puts what went wrong with an async Mount first in the
// component's root; its place is a dynamic, empty while nothing did.
func (en *liveEntry) loadedBody(html string) string {
	if en == nil || en.component().load.record == 0 {
		return html
	}
	mark := ` data-lv-c="` + en.cid + `"`
	at := strings.Index(html, mark)
	if at < 0 {
		return html
	}
	end := tagClose(html, at+len(mark))
	if end < 0 {
		return html
	}
	said := ""
	if msg := en.component().load.failed; msg != "" {
		said = `<div class="lv-load-error" id="lv-load-` + en.cid + `" role="alert"><p>` + template.HTMLEscapeString(msg) +
			`</p><button type="button" lv-click="` + loadEvent + `">Try again</button></div>`
	}
	return html[:end] + mDyn + said + mDynEnd + html[end:]
}

// tagClose is the index after the '>' of the tag open at i.
func tagClose(html string, i int) int {
	quote := byte(0)
	for ; i < len(html); i++ {
		switch c := html[i]; {
		case quote != 0:
			if c == quote {
				quote = 0
			}
		case c == '"' || c == '\'':
			quote = c
		case c == '>':
			if strings.HasSuffix(html[:i], "/") {
				return -1
			}
			return i + 1
		}
	}
	return -1
}

// errLoading answers an event of a component still loading, which the
// browser holds back.
var errLoading = &PublicError{Msg: "live: this is still loading; try again"}

// held reports whether event name of en waits for its load: any that would
// run on a component not loaded yet, or whose load failed.
func (en *liveEntry) held(name string) bool {
	if name == dismissErrorsEvent || name == loadEvent {
		return false
	}
	l := en.component().load
	return l.on || l.failed != ""
}
