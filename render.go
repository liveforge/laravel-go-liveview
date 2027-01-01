package live

import (
	"context"
	"fmt"
	"html/template"
	"reflect"
	"strings"
	"sync"
)

// A render is one execution of a page's or a live component's template.
// Template funcs reach it through $, the template's root data: the page,
// or a component instance, each registered here while the render runs.
type renderPass struct {
	posts    map[postSite]postBinding
	document LayoutData
	ctx      context.Context
	s        *Session // nil outside a session: live components start fresh
	dots     []any    // the callers' dots while their slots render
	// slotLive is, per slot being rendered, whether it lands in a live
	// component, where its events need the caller's scope.
	slotLive []bool
	slotArgs []any // the values Slot[T].Render passes, while they render
	seen     map[string]bool
	count    map[string]int
	owners   []any
	around   string           // the live component whose slots are being drawn
	occ      map[occKey]int   // per instance and tracked part, how often it ran
	log      *drawLog         // the calls of the Pure component being drawn
	unmarked int              // inside drawings that are used elsewhere: their parts aren't marked
	ctxFns   template.FuncMap // Config.ContextFuncs for ctx, made on first use
	ahead    *Session         // an early drawing for this session's browser, with s nil: see ahead.go
}

// renders maps a template root ($) to its render and live scope.
var renders sync.Map // any -> *frame

// ownAddress is page with an address no other has. A render is found by
// its page's address (renders), and Go gives every pointer to an empty
// struct the same one: two visitors of a page with no fields, at once,
// would read each other's request.
func ownAddress(page any) any {
	v := reflect.ValueOf(page)
	if v.Kind() != reflect.Pointer || v.IsNil() || v.Elem().Type().Size() != 0 {
		return page
	}
	box := reflect.New(reflect.StructOf([]reflect.StructField{
		{Name: "Page", Type: v.Elem().Type()},
		{Name: "Pad", Type: reflect.TypeFor[byte]()},
	}))
	return box.Elem().Field(0).Addr().Interface()
}

type frame struct {
	r    *renderPass
	path string // the live component's identity path; "" for the page
	cid  string // its DOM id; "" for the page
	// owner is the page or component instance rendering, and key where
	// the session keeps its deferred values.
	owner any
	key   string
	// held is set for a live component the browser holds as it would
	// render: its body isn't rendered (lvBody).
	held bool
	// slots are a stateless component's slot contents, drawn when read.
	slots map[string]pendingSlot
	// hash is holdHash's, when hashed.
	hash   uint64
	hashed bool
	pure   bool // what it draws from is known: drawn is pureHash's
	drawn  reuseKey
	site   string // where its tag is
	caller any    // the page or component whose template its slots are
	// from is the ref a form's props come from, in an early drawing, and
	// skip leaves its place empty.
	from string
	skip bool
}

func (r *renderPass) enter(owner any, path, cid string) {
	r.enterAs(owner, &frame{r: r, path: path, cid: cid, owner: owner, key: path})
}

// enterAs registers the frame fr under at, a template root.
func (r *renderPass) enterAs(at any, fr *frame) {
	renders.Store(at, fr)
	r.owners = append(r.owners, at)
}

func (r *renderPass) done() {
	for _, o := range r.owners {
		renders.Delete(o)
	}
}

func frameOf(root any) (*frame, error) {
	if hashable(root) {
		if v, ok := renders.Load(root); ok {
			return v.(*frame), nil
		}
	}
	return nil, fmt.Errorf("live: a component rendered outside a live page or component (inside {{template}} called with another dot than the page's or component's, make the partial a component)")
}

// hashable reports whether v can key a map: $ in a {{template}} called
// with a struct holding a slice can't.
func hashable(v any) (ok bool) {
	defer func() {
		if recover() != nil {
			ok = false
		}
	}()
	_ = map[any]bool{v: true}
	return true
}

// execute runs template name with root as its data, as a render.
func (e *Engine) execute(t *template.Template, r *renderPass, name string, root any, path, cid string) (string, error) {
	adoptStates(r.s, reflect.ValueOf(root), path, cid)
	r.enter(root, path, cid)
	defer r.done()
	return draw(t, name, root)
}

func (s *templateSet) funcs() template.FuncMap {
	return template.FuncMap{
		"lvDocument": documentValue,
		// lvCtx calls a Config.ContextFuncs function with the render's
		// context (see passContext).
		"lvCtx": func(root any, name string, args ...any) (any, error) {
			if name == "render" && s.ownRender {
				return s.renderBlock(root, args)
			}
			fn, err := s.ctxFunc(root, name)
			if err != nil {
				return nil, err
			}
			out, err := callFunc(name, fn, args)
			if f, ferr := frameOf(root); ferr == nil && err == nil {
				f.r.log.note(false, name, args, out)
			}
			return out, err
		},
		// lvDefer reads a deferred method (see passDefer).
		"lvDefer":  s.lvDefer,
		"lvMethod": lvMethod,
		// lvState reads a State's value (see passState); lvShown is
		// whether a component with a show State is drawn.
		"lvState": lvState,
		"lvShown": lvShown,
		// A page script's refs (pagescripts.go): one read from the
		// session's mirror, one passed to a prop, all as JSON, and the
		// page's fields its code reads.
		"lvRef":     lvRef,
		"lvRefProp": lvRefProp,
		"lvRefs":    lvRefs,
		"lvFields":  lvFields,
		"slotDot": func(root any) ([]any, error) {
			f, err := frameOf(root)
			if err != nil {
				return nil, err
			}
			if len(f.r.dots) == 0 {
				return nil, fmt.Errorf("live: a slot rendered outside its component")
			}
			dot := f.r.dots[len(f.r.dots)-1]
			if sc, ok := dot.(slotScope); ok {
				dot = sc.dot
			}
			return []any{dot}, nil
		},
		// slotVar is a variable of the caller's that a slot reads.
		"slotVar": func(root any, name string) (any, error) {
			f, err := frameOf(root)
			if err != nil {
				return nil, err
			}
			if len(f.r.dots) > 0 {
				if sc, ok := f.r.dots[len(f.r.dots)-1].(slotScope); ok {
					if v, ok := sc.vars[name]; ok {
						return v, nil
					}
				}
			}
			return nil, fmt.Errorf("live: a slot reads $%s, which its caller didn't pass", name)
		},
		// liveScope is the caller's scope for events in slot contents
		// that land inside a live component; nil when they don't.
		"liveScope": func(root any) (any, error) {
			f, err := frameOf(root)
			if err != nil {
				return nil, err
			}
			if n := len(f.r.slotLive); n == 0 || !f.r.slotLive[n-1] {
				return nil, nil
			}
			return f.cid, nil
		},
		"liveHTTPForm": liveHTTPForm,
		"liveScopeAttr": func(root any) (template.HTMLAttr, error) {
			f, err := frameOf(root)
			if err != nil {
				return "", err
			}
			if n := len(f.r.slotLive); n == 0 || !f.r.slotLive[n-1] {
				return "", nil
			}
			return template.HTMLAttr(`lv-scope="` + f.cid + `"`), nil
		},
		"xnew": s.xnew,
		// What an input with v-model shows (formvalue.go).
		"lvModel": lvModel, "lvModelPick": lvModelPick, "lvModelOn": lvModelOn, "lvModelIs": lvModelIs,
		"lvAhead": s.lvAhead,
		"lvSlot":  s.lvSlot,
		// slotArg is the value a Slot[T] renders its content with.
		"slotArg": func(root any) (any, error) {
			f, err := frameOf(root)
			if err != nil {
				return nil, err
			}
			if len(f.r.slotArgs) == 0 {
				return nil, fmt.Errorf("live: a slot's value read outside its Render")
			}
			return f.r.slotArgs[len(f.r.slotArgs)-1], nil
		},
		"lvSlotEntry": lvSlotEntry, "lvSlotList": lvSlotList, "lvSlotAppend": lvSlotAppend,
		// lvBase renders the component's own template and hands it, as
		// Children, to the component it embeds, which it returns.
		"lvBase": func(root any, tag string) (any, error) {
			f, err := frameOf(root)
			if err != nil {
				return nil, err
			}
			ct := s.comps[tag]
			own, err := draw(s.t, "x-"+tag+":own", root)
			if err != nil {
				return nil, err
			}
			rv := reflect.ValueOf(root).Elem()
			bv := rv.Field(ct.baseIdx)
			// The embedded component's props take the values of fields
			// of the same name and type, set on the outer one.
			for _, p := range ct.base.props {
				bf := ct.base.typ.Field(p.index)
				if of, ok := ct.typ.FieldByName(bf.Name); ok && len(of.Index) == 1 && of.Type == bf.Type {
					if v := rv.Field(of.Index[0]); !v.IsZero() {
						bv.Field(p.index).Set(v)
					}
				}
			}
			bv.Field(ct.base.slots[""]).SetString(own)
			b := bv.Addr().Interface()
			f.r.enter(b, f.path, f.cid)
			return b, nil
		},
		// lvC and lvE mark a live component's render, for its own tree.
		"lvC": func(root any, tag string) (template.HTML, error) {
			f, err := frameOf(root)
			if err != nil {
				return "", err
			}
			// The hash of what this render reads, kept with its tree.
			if fields, ok := s.hold[tag]; ok && f.r.s != nil {
				if !f.hashed {
					rv := reflect.ValueOf(root)
					f.hash, f.hashed = holdHash(rv.Elem(), root.(componentHolder).liveComponent(), fields)
				}
				if f.hashed {
					f.r.s.sh.pending[f.cid] = f.hash
				}
			}
			if f.held {
				return template.HTML(mInstHeld + f.cid + "\x00"), nil
			}
			return template.HTML(mInst + f.cid + "\x00"), nil
		},
		// lvBody renders a live component's body, unless it is held.
		"lvBody": func(root any, tag string) (template.HTML, error) {
			f, err := frameOf(root)
			if err != nil {
				return "", err
			}
			if f.held {
				return "", nil
			}
			if f.skip {
				return aheadHole, nil
			}
			around := f.r.log
			if f.r.log = nil; f.pure {
				f.r.log = &drawLog{}
			}
			body := func() (string, error) { return draw(s.t, "x-"+tag+":live", root) }
			var html string
			var log *drawLog
			name := "<" + s.comps[tag].typ.Name() + "> in " + f.site
			if load := root.(componentHolder).liveComponent().load; f.pure && load.record == 0 && load.changes == 0 && !load.on && f.r.reuses() {
				html, log, err = s.reusing(f.r, f.caller, f.drawn.in(f.cid), name, false, body)
			} else {
				html, err = body()
				log = f.r.log
			}
			if f.r.log = around; around != nil {
				around.bad = true // another one inside it
			}
			if err != nil {
				return "", err
			}
			if f.pure && f.r.s != nil {
				f.r.s.comps[f.path].log = log
				if sum, ok := log.sum(f.drawn); ok {
					f.r.s.sh.pending[f.cid] = sum
				}
			}
			if f.from != "" {
				return template.HTML(fromRef(html, f.from, s.comps[tag].shown)), nil
			}
			if f.r.s != nil {
				return template.HTML(f.r.s.comps[f.path].loadedBody(html)), nil
			}
			return template.HTML(html), nil
		},
		"lvE": func() template.HTML { return template.HTML(mInstEnd) },
	}
}

// xnew makes the component for one use of its tag: a fresh instance for
// a stateless component, the session's instance for a live one.
// slotScope is a caller's dot with the variables its slots read.
type slotScope struct {
	dot  any
	vars map[string]any
}

// withSlotVars takes the "$var:name" pairs out of a call's arguments,
// into the dot its slots render with.
func withSlotVars(dot any, kv []any) (any, []any) {
	var vars map[string]any
	rest := kv[:0:0]
	for i := 0; i+1 < len(kv); i += 2 {
		if k, _ := kv[i].(string); strings.HasPrefix(k, "$var:") {
			if vars == nil {
				vars = map[string]any{}
			}
			vars[strings.TrimPrefix(k, "$var:")] = kv[i+1]
			continue
		}
		rest = append(rest, kv[i], kv[i+1])
	}
	if vars == nil {
		return dot, kv
	}
	return slotScope{dot: dot, vars: vars}, rest
}

func (s *templateSet) xnew(root, dot any, tag, site string, kv ...any) (any, error) {
	ct := s.comps[tag]
	if ct == nil {
		return nil, fmt.Errorf("live: no component %s", pascal(tag))
	}
	f, err := frameOf(root)
	if err != nil {
		return nil, err
	}
	r := f.r
	dot, kv = withSlotVars(dot, kv)
	if ct == suspenseCT {
		return s.suspend(f, root, dot, kv)
	}

	var key any
	from, async, delay := "", false, ""
	for i := 0; i+1 < len(kv); i += 2 {
		switch kv[i] {
		case "$async":
			async, _ = template.IsTrue(unState(kv[i+1]))
		case "$delay":
			delay = fmt.Sprint(unState(kv[i+1]))
		case "$key":
			key = kv[i+1]
		case "$from":
			from, _ = kv[i+1].(string)
		}
	}
	if r.ahead != nil && ct.live && aheadSkips(ct, async) {
		v := reflect.New(ct.typ)
		r.enterAs(v.Interface(), &frame{r: r, path: f.path, cid: aheadCID, owner: v.Interface(), skip: true})
		return v.Interface(), nil
	}

	var v reflect.Value
	var entry *liveEntry
	path, cid := f.path, f.cid
	if ct.live {
		id := f.path + "/" + site
		if key != nil {
			id += "#" + fmt.Sprint(key)
		} else {
			r.count[id]++
			id += fmt.Sprintf("@%d", r.count[id])
		}
		if r.seen[id] {
			return nil, fmt.Errorf("live: <%s key=%q> is used twice in one list; keys must be unique", ct.typ.Name(), fmt.Sprint(key))
		}
		r.seen[id] = true
		path = id
		if r.s != nil {
			entry = r.s.comps[id]
		}
		if entry == nil {
			nv, err := ct.newInstance(r.ctx)
			if err != nil {
				return nil, err
			}
			entry = &liveEntry{ct: ct, inst: nv, fresh: true}
			if r.s != nil {
				if inLayout(id) {
					r.s.nextL++
					entry.cid = fmt.Sprintf("l%d", r.s.nextL)
				} else {
					r.s.nextC++
					entry.cid = fmt.Sprintf("c%d", r.s.nextC)
				}
				r.s.comps[id] = entry
				r.s.byCID[entry.cid] = id
			} else {
				entry.cid = "c0"
				if r.ahead != nil {
					entry.cid = aheadCID
				}
			}
		}
		v = entry.inst
		cid = entry.cid
	} else {
		nv, err := ct.newInstance(r.ctx)
		if err != nil {
			return nil, err
		}
		v = nv
	}
	sv := v.Elem()
	comp := v.Interface().(componentHolder).liveComponent()
	if async && r.s != nil {
		if comp.load.delay, err = r.s.e.loadingDelay(delay); err != nil {
			return nil, err
		}
	}
	comp.extra = comp.extra[:0]
	comp.cid = ""
	if ct.live {
		comp.cid = cid
	}
	if ct.attrs >= 0 {
		sv.Field(ct.attrs).Set(reflect.Zero(sv.Field(ct.attrs).Type()))
	}
	for _, as := range ct.argSlots {
		sv.Field(as.index).Set(reflect.Zero(sv.Field(as.index).Type()))
	}
	kv = spreadFall(ct, kv)
	kv, err = bindProps(ct, kv)
	if err != nil {
		return nil, err
	}
	// A form keeps what was typed in it while its caller passes the same.
	var typed map[string]reflect.Value
	if entry != nil && !entry.fresh && len(ct.forms) > 0 && checksItself(ct) {
		typed = map[string]reflect.Value{}
		for name, p := range ct.props {
			was := reflect.New(p.typ).Elem()
			was.Set(sv.Field(p.index))
			typed[name] = was
		}
	}
	if entry != nil {
		entry.within = r.around
	}
	around := r.around
	if ct.live {
		r.around = path
	}
	defer func() { r.around = around }()
	var passed []string
	var lazy map[string]pendingSlot
	var slots []slotEntry // of its Slot[T] fields
	var on map[string]string
	if entry != nil {
		on = map[string]string{}
	}
	for i := 0; i+1 < len(kv); i += 2 {
		k := kv[i].(string)
		val := kv[i+1]
		switch {
		case k == "$key", k == "$from", k == "$async", k == "$delay":
		case strings.HasPrefix(k, "$on:"):
			if entry != nil {
				on[strings.TrimPrefix(k, "$on:")] = val.(string)
			}
		case strings.HasPrefix(k, "$slot:"):
			name, _ := val.(string)
			if name == "" {
				continue // an :if chain chose none: not given
			}
			inLive := ct.live || len(r.slotLive) > 0 && r.slotLive[len(r.slotLive)-1]
			p := pendingSlot{name: name, root: root, dot: dot, inLive: inLive, field: ct.slots[strings.TrimPrefix(k, "$slot:")]}
			sv.Field(p.field).SetString("")
			if s.lazy[tag] {
				// Drawn when the template reads it (lvSlot).
				if lazy == nil {
					lazy = map[string]pendingSlot{}
				}
				lazy[ct.typ.Field(p.field).Name] = p
				continue
			}
			html, err := s.drawSlot(r, p)
			if err != nil {
				return nil, err
			}
			sv.Field(p.field).SetString(html)
		case strings.HasPrefix(k, "$aslots:"):
			// A slot tag's :for: an entry each.
			inLive := ct.live || len(r.slotLive) > 0 && r.slotLive[len(r.slotLive)-1]
			es, _ := val.([]slotEntry)
			for _, e := range es {
				if err := s.setArgSlot(sv, ct.argSlots[strings.TrimPrefix(k, "$aslots:")], e, r, root, dot, inLive); err != nil {
					return nil, err
				}
				slots = append(slots, e)
			}
		case strings.HasPrefix(k, "$aslot:"):
			e, ok := val.(slotEntry)
			if !ok {
				continue // an :if chain chose none: not given
			}
			inLive := ct.live || len(r.slotLive) > 0 && r.slotLive[len(r.slotLive)-1]
			if err := s.setArgSlot(sv, ct.argSlots[strings.TrimPrefix(k, "$aslot:")], e, r, root, dot, inLive); err != nil {
				return nil, err
			}
			slots = append(slots, e)
		case strings.HasPrefix(k, "$extra:"):
			name := strings.TrimPrefix(k, "$extra:")
			val = comp.addExtra(name, val)
			if ct.attrs >= 0 {
				f := sv.Field(ct.attrs)
				if f.IsNil() {
					f.Set(reflect.ValueOf(Attrs{}))
				}
				f.SetMapIndex(reflect.ValueOf(name), reflect.ValueOf(fmt.Sprint(val)))
			}
		default:
			p := ct.props[k]
			f := sv.Field(p.index)
			passed = append(passed, k)
			if val == nil {
				f.Set(reflect.Zero(f.Type()))
				continue
			}
			rv := reflect.ValueOf(val)
			if rv.Type().AssignableTo(f.Type()) {
				f.Set(rv)
				continue
			}
			if rp, ok := val.(refProp); ok && isState(f.Type()) {
				// A page script's ref: the State takes its value, and its
				// set(prop, v) writes the ref.
				st := f.Addr().Interface().(stateRef)
				if err := st.setAny(rp.v); err != nil && rp.v != nil {
					return nil, fmt.Errorf("<%s %s>: %v", ct.typ.Name(), k, err)
				}
				st.adopt(stateOwner{field: refField + rp.name})
				continue
			}
			if isState(f.Type()) {
				// A plain value for a State prop: the component's own.
				if err := f.Addr().Interface().(stateRef).setAny(unState(val)); err != nil {
					return nil, fmt.Errorf("<%s %s>: %v", ct.typ.Name(), k, err)
				}
				continue
			}
			if sv, ok := val.(stateValuer); ok {
				// A State for a plain prop: its value.
				val = sv.stateValue()
				if val == nil {
					f.Set(reflect.Zero(f.Type()))
					continue
				}
				if rv = reflect.ValueOf(val); rv.Type().AssignableTo(f.Type()) {
					f.Set(rv)
					continue
				}
			}
			cv, err := convert(f.Type(), val)
			if err != nil {
				if optionsOf(f.Type()) != nil {
					return nil, fmt.Errorf("<%s %s>: %v", ct.typ.Name(), k, err)
				}
				return nil, fmt.Errorf("<%s %s>: a %s doesn't fit %s.%s, a %s", ct.typ.Name(), k, rv.Type(), ct.typ.Name(), ct.typ.Field(p.index).Name, f.Type())
			}
			f.Set(cv)
		}
	}
	mounted := false
	if entry != nil {
		props := ct.propValues(sv, passed)
		switch {
		case entry.fresh:
			entry.fresh = false
			entry.fieldsAt = loadsAt(r.ctx)
			mounted = true
			if r.s != nil && r.s.req != nil {
				fillURL(v, r.s.req.URL.Query())
			}
			if async && r.s != nil {
				comp.load.record++
				r.s.loadMount(r.ctx, path, entry, "Mount")
			} else if async && r.ahead != nil {
				comp.load.on = true // drawn for the browser alone: its Mount is the server's
			} else if err := callHook(v, "Mount", withSession(r.ctx, r.s), nil); err != nil {
				return nil, err
			}
		case !reflect.DeepEqual(props, entry.props):
			// New props: Update, or Mount again when there is no Update.
			r.s.forgetInput(v.Interface())
			entry.stopLoad()
			entry.fieldsAt = loadsAt(r.ctx)
			hook := "Update"
			if !v.MethodByName("Update").IsValid() {
				hook = "Mount"
			}
			if async && r.s != nil && v.MethodByName(hook).IsValid() {
				comp.load.record++
				r.s.loadMount(r.ctx, path, entry, hook)
			} else if err := callHook(v, hook, withSession(r.ctx, r.s), nil); err != nil {
				return nil, err
			}
		default:
			for _, name := range passed {
				if was, ok := typed[name]; ok && !isState(was.Type()) {
					sv.Field(ct.props[name].index).Set(was)
				}
			}
		}
		entry.props = props
		entry.on = on
		entry.parent = f.path
		adoptStates(r.s, v, path, cid)
	}
	if entry == nil {
		if err := callHook(v, "Mount", withSession(r.ctx, r.s), nil); err != nil {
			return nil, err
		}
	}
	dkey := path
	if !ct.live && hasDeferred(ct.typ) {
		// A stateless instance is made again each render: its deferred
		// values are kept by place and props.
		at := f.key + "/" + site
		r.count["s:"+at]++
		dkey = fmt.Sprintf("%s@%d?%s", at, r.count["s:"+at], propsKey(sv, ct, passed))
	}
	fr := &frame{r: r, path: path, cid: cid, owner: v.Interface(), key: dkey, slots: lazy}
	if r.ahead != nil {
		fr.from = from
	}
	if entry != nil && r.s != nil {
		if fields, ok := s.hold[tag]; ok {
			fr.hash, fr.hashed = holdHash(sv, comp, fields)
			sh := r.s.sh
			old, kept := sh.held[cid]
			fr.held = fr.hashed && !mounted && r.s.track && sh.trees[cid] != nil && kept && old == fr.hash
		} else if s.holdPure[tag] {
			fr.caller, fr.site = root, typeLabel(reflect.TypeOf(root))+" ("+site+")"
			if fr.drawn, fr.pure = s.pureHash(ct, sv, comp, slots, root, dot); fr.pure {
				sh := r.s.sh
				if old, kept := sh.held[cid]; kept && !mounted && r.s.track && sh.trees[cid] != nil {
					now, ok := s.remake(entry.log, root).sum(fr.drawn)
					fr.held = ok && old == now
					if fr.held {
						sh.pending[cid] = now
					}
				}
			}
		}
	}
	r.enterAs(v.Interface(), fr)
	return v.Interface(), nil
}

// holdHash hashes what a held component's render reads of it: fields,
// and the attributes it was passed. ok is false when they can't be hashed.
func holdHash(sv reflect.Value, comp *Component, fields [][]int) (uint64, bool) {
	h := newDigest()
	defer h.free()
	hashValue(h, reflect.ValueOf(comp.load.changes), 0, nil)
	for _, ix := range fields {
		f, err := sv.FieldByIndexErr(ix)
		if err != nil || !hashValue(h, f, 0, nil) {
			return 0, false
		}
	}
	for _, a := range comp.extra {
		h.text(a.name)
		h.tag(0)
		if !hashValue(h, reflect.ValueOf(a.value), 0, nil) {
			return 0, false
		}
	}
	return h.Sum64(), true
}

// liveEntry is a session's live component instance.
type liveEntry struct {
	ct     *componentType
	inst   reflect.Value // *T
	cid    string
	props  map[string]any
	fresh  bool
	on     map[string]string // emitted event -> the parent's handler
	parent string            // the parent's identity path; "" for the page
	within string            // the path of the live component whose slot it is in

	// An async Mount (asyncmount.go): its run, and the hook it runs.
	load     Async[reflect.Value]
	loadHook string

	log      *drawLog // the last draw's calls, for a Pure component
	fieldsAt uint64   // the last change its fields are sure to have seen
}

// propValues is what the parent passed: a live component's other
// fields are its own state, so changing them is no Update.
func (ct *componentType) propValues(sv reflect.Value, passed []string) map[string]any {
	out := make(map[string]any, len(passed))
	for _, name := range passed {
		out[name] = sv.Field(ct.props[name].index).Interface()
	}
	return out
}

func withSession(ctx context.Context, s *Session) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	if s == nil {
		return ctx
	}
	return context.WithValue(ctx, sessionKey{}, s)
}
