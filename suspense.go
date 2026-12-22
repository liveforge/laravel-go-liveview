package live

import (
	"bytes"
	"fmt"
	"log"
	"reflect"
	"regexp"
	"strings"
)

// Suspense is built in, so a template uses it without an import:
//
//	<Suspense>
//	  <OrdersTable />
//	  <slot:fallback><div class="skeleton"></div></slot:fallback>
//	  <slot:error><p>Couldn't load the orders.</p></slot:error>
//	</Suspense>
//
// The first paint shows the fallback. Once the browser joins, the page
// renders again with the content, so the components inside run their
// Init only then. If the content fails, the error slot shows instead.
//
// <Suspense eager> starts loading the page's deferred values the content
// reads with the first paint, so they are there, or nearer, when the
// browser joins; a visitor that never joins (a crawler) costs the
// queries. On a navigate the browser is there already: the deferred
// values load first, and when they take under navigateWait the content
// shows at once, without the fallback.
type suspense struct {
	Component
	// Eager starts the deferred values the content reads with the first
	// paint, not once the browser joins: <Suspense eager>.
	Eager    bool
	Children Node
	Fallback Node
	Error    Node
}

var (
	suspenseT  = reflect.TypeFor[suspense]()
	suspenseCT = func() *componentType {
		ct, err := describe(suspenseT)
		if err != nil {
			panic(err)
		}
		return ct
	}()
)

// suspenseTags spell the built-ins' tags as the compiler reads them:
// <Suspense> is <x-suspense>, <slot:name> is <x-slot:name>; <Teleport>
// and <FocusTrap> are elements the browser script runs.
var suspenseTags = regexp.MustCompile(`<(/?)(Suspense\b|Teleport\b|FocusTrap\b|slot:)`)

var builtinTags = map[string]string{"Suspense": "x-suspense", "Teleport": "lv-teleport", "FocusTrap": "lv-focus-trap", "slot:": "x-slot:"}

func expandSuspense(src string) string {
	return suspenseTags.ReplaceAllStringFunc(src, func(m string) string {
		sm := suspenseTags.FindStringSubmatch(m)
		return "<" + sm[1] + builtinTags[sm[2]]
	})
}

var teleportTag = regexp.MustCompile(`<Teleport\b[^>]*>`)
var teleportTo = regexp.MustCompile(`\bto\s*=\s*("[^"]+"|'[^']+')`)

// checkBuiltins finds a <Teleport> without a target.
func checkBuiltins(file, src string) error {
	for _, loc := range teleportTag.FindAllStringIndex(src, -1) {
		if !teleportTo.MatchString(src[loc[0]:loc[1]]) {
			return fmt.Errorf("%s:%d: <Teleport> needs a target: <Teleport to=\"body\">", file, 1+strings.Count(src[:loc[0]], "\n"))
		}
	}
	return nil
}

// fallbackDelay is how long a fallback stays invisible: content that
// arrives sooner replaces it without a flash.
const fallbackDelay = "200ms"

// fallbackOpen wraps a fallback, which shows after fallbackDelay. Its
// boxes keep their space while hidden, so nothing moves when it shows.
const fallbackOpen = `<lv-fallback>`

// fallbackStyle is fallbackOpen's style, in the document's <head> with
// the page's scripts, so it carries their nonce; live.js adds the same
// rule (lv-fallbacks) for a fallback a later render brings.
const fallbackStyle = `lv-fallback{display:contents}lv-fallback>*{animation:lv-fallback 0s ` + fallbackDelay +
	` backwards}@keyframes lv-fallback{from,to{visibility:hidden}}`

// suspend renders a <Suspense>: its fallback until a browser joins,
// then its content, or its error slot when the content fails.
func (s *templateSet) suspend(f *frame, root, dot any, kv []any) (any, error) {
	r := f.r
	slots := map[string]string{}
	eager := false
	for i := 0; i+1 < len(kv); i += 2 {
		k, _ := kv[i].(string)
		switch {
		case strings.HasPrefix(k, "$slot:"):
			slots[strings.TrimPrefix(k, "$slot:")] = kv[i+1].(string)
		case k == "eager":
			eager, _ = kv[i+1].(bool)
		}
	}
	run := func(name string) (Node, error) {
		if name == "" {
			return "", nil
		}
		var buf bytes.Buffer
		r.dots = append(r.dots, dot)
		r.slotLive = append(r.slotLive, len(r.slotLive) > 0 && r.slotLive[len(r.slotLive)-1])
		err := executeTo(s.t, &buf, name, root)
		r.dots = r.dots[:len(r.dots)-1]
		r.slotLive = r.slotLive[:len(r.slotLive)-1]
		return Node(buf.String()), err
	}
	sp := &suspense{}
	var err error
	// A layout is drawn whole, its slow values with it.
	if r.s != nil && !inLayout(f.path) && !r.s.joined && !r.s.ready.Load() {
		r.s.suspended.Store(true)
		if eager {
			r.s.eager.Store(true)
		}
		sp.Children, err = run(slots["fallback"])
		if sp.Children != "" {
			sp.Children = fallbackOpen + sp.Children + "</lv-fallback>"
		}
	} else if sp.Children, err = run(slots[""]); err != nil && slots["error"] != "" {
		caught := fmt.Errorf("live: <Suspense>: %w", err)
		if r.s != nil {
			r.s.caughtError(r.ctx, caught)
		} else {
			log.Print(caught)
		}
		sp.Children, err = run(slots["error"])
	}
	if err != nil {
		return nil, err
	}
	r.enter(sp, f.path, f.cid)
	return sp, nil
}
