package live

import (
	"context"
	"fmt"
	"html/template"
	"net/url"
	"reflect"
	"runtime/debug"
	"sort"
	"strings"
	"sync"
	"unicode"
)

// Component is embedded by a component: a struct whose fields are its
// props and whose template is <name>.html, beside it or under
// components/. It is live, keeping its state and handling its events,
// when its template uses one: an @event naming a method of its own, a
// bound field, a live.Async or live.Stream. Otherwise it only draws.
//
//	type Button struct {
//		live.Component
//		Variant string `default:"secondary"`
//		Children live.Node
//	}
//
//	var _ = live.Register[Button]()
type Component struct {
	extra []attrKV
	cid   string // a live component's DOM id
	load  loadState
}

// LiveComponent is embedded by a component that is live whatever its
// template uses.
type LiveComponent struct{ Component }

// Layout is embedded by the component every page renders in on its
// first load: a whole document, with the page as its Children.
//
//	type AppLayout struct {
//		live.Layout
//		Title    string `default:"My app"`
//		Children live.Node
//	}
type Layout struct{ Component }

// Node is rendered markup passed into a component: the field named
// Children (or tagged live:"default") gets the tag's children, other Node
// fields are named slots, <x-slot:footer> for Footer. An empty Node is
// false in {{if}}.
type Node = template.HTML

// Attrs is a field that accepts any attribute the caller sets that isn't
// a prop, for components that forward arbitrary attributes.
type Attrs map[string]string

type attrKV struct {
	name  string
	value any
}

// LiveAttrs renders the caller's extra attributes merged over the
// element's own; templates get it from the compiler, not by hand.
func (c *Component) LiveAttrs(own ...any) (template.HTMLAttr, error) {
	var callerOrder []string
	caller := map[string]any{}
	if c != nil {
		for _, a := range c.extra {
			if _, seen := caller[a.name]; !seen {
				callerOrder = append(callerOrder, a.name)
			}
			caller[a.name] = a.value
		}
	}
	if c != nil && c.cid != "" {
		own = append(append([]any{"data-lv-c", c.cid}, c.load.attrs(c.cid)...), own...)
	}
	a, err := renderAttrs(map[string]any{"$attrs": caller, "$order": callerOrder}, own)
	if a != "" {
		a = " " + a // the compiler writes <tag{{$.LiveAttrs}}>
	}
	return a, err
}

// LiveMark renders a live component's id and own, without the caller's
// extra attributes: for the <lv-c> around a root that is a component,
// which takes those itself (LiveFall).
func (c *Component) LiveMark(own ...any) (template.HTMLAttr, error) {
	if c == nil {
		return (*Component)(nil).LiveAttrs(own...)
	}
	return (&Component{cid: c.cid, load: c.load}).LiveAttrs(own...)
}

// LiveFall is the caller's extra attributes, handed on to the component
// at the root of this one's template.
func (c *Component) LiveFall() any {
	if c == nil {
		return []attrKV(nil)
	}
	return c.extra
}

// LiveClass is the caller's class attribute, with a leading space, for a
// root element whose own class is computed with {{if}}.
func (c *Component) LiveClass() string {
	var out string
	if c != nil {
		for _, a := range c.extra {
			if a.name == "class" && a.value != nil {
				out = " " + fmt.Sprint(a.value)
			}
		}
	}
	return out
}

func (c *Component) liveComponent() *Component { return c }

type componentHolder interface{ liveComponent() *Component }

// componentType is a registered component.
type componentType struct {
	why string // what made it live, when its template did
	// forms are the handlers its template's forms submit to, each with
	// the fields its inputs name when the component is the form.
	forms    map[string]map[string]int
	shown    map[string]string // the field each of its form's inputs shows, by the input's name
	secret   map[string]bool   // its form's password inputs
	tag      string            // "cart-item"
	typ      reflect.Type
	live     bool
	layout   bool           // embeds Layout
	base     *componentType // the component it embeds, which wraps its template
	baseIdx  int
	props    map[string]propField // by attribute name
	order    []string
	slots    map[string]int      // slot name ("" default) -> field index
	argSlots map[string]*argSlot // slots that take a value (Slot[T]), by name
	attrs    int                 // Attrs field index, or -1
	defaults []func(v reflect.Value) error
	show     string // the State prop tagged show: drawn only while true
	ahead    bool   // and tagged ahead: a page script's ref shows it before the server does
}

type propField struct {
	index    int
	required bool
	typ      reflect.Type
}

var registry = struct {
	sync.Mutex
	byTag map[string]*componentType
}{byTag: map[string]*componentType{}}

// Register makes T, a struct embedding Component or LiveComponent,
// available to templates that import it: CartItem is <CartItem> after
// import CartItem from "./cart_item" in <script setup>. Call it next
// to the type, once: var _ = live.Register[CartItem]()
//
// Register panics when T is not a component, or when another type
// already took its tag.
func Register[T any]() struct{} {
	t := reflect.TypeFor[T]()
	ct, err := describe(t)
	if err != nil {
		panic(err)
	}
	registry.Lock()
	defer registry.Unlock()
	if prev, ok := registry.byTag[ct.tag]; ok {
		if prev.typ == t {
			return struct{}{}
		}
		panic(fmt.Sprintf("live: %s and %s both have the template %s.html; rename one", typeName(prev.typ), typeName(t), ct.fileName()))
	}
	registry.byTag[ct.tag] = ct
	return struct{}{}
}

func typeName(t reflect.Type) string { return t.PkgPath() + "." + t.Name() }

var (
	componentT     = reflect.TypeFor[Component]()
	liveComponentT = reflect.TypeFor[LiveComponent]()
	layoutT        = reflect.TypeFor[Layout]()
	slotT          = reflect.TypeFor[Node]()
	holderT        = reflect.TypeFor[componentHolder]()
	attrsT         = reflect.TypeFor[Attrs]()
)

func describe(t reflect.Type) (*componentType, error) {
	if t.Kind() != reflect.Struct {
		return nil, fmt.Errorf("live: Register[%s]: a component is a struct", t)
	}
	if err := checkHooks(reflect.PointerTo(t), false); err != nil {
		return nil, err
	}
	ct := &componentType{tag: tagOf(t), typ: t, props: map[string]propField{}, slots: map[string]int{}, argSlots: map[string]*argSlot{}, attrs: -1}
	embeds := false
	for i := 0; i < t.NumField(); i++ {
		f := t.Field(i)
		if f.Anonymous && (f.Type == componentT || f.Type == liveComponentT || f.Type == layoutT) {
			embeds, ct.live, ct.layout = true, f.Type == liveComponentT, f.Type == layoutT
			continue
		}
		if f.Anonymous && f.Type.Kind() == reflect.Struct && reflect.PointerTo(f.Type).Implements(holderT) {
			// Another component: its template wraps this one's, which
			// is its Children.
			base, err := describe(f.Type)
			if err != nil {
				return nil, err
			}
			if base.live {
				return nil, fmt.Errorf("live: %s embeds %s, a live component; embed a stateless one, or use it as a tag", t.Name(), f.Type.Name())
			}
			if _, ok := base.slots[""]; !ok {
				return nil, fmt.Errorf("live: %s embeds %s, which has no Children live.Node field to hold %s's template", t.Name(), f.Type.Name(), t.Name())
			}
			embeds, ct.base, ct.baseIdx, ct.layout = true, base, i, base.layout
			for _, d := range base.defaults {
				idx, d := i, d
				ct.defaults = append(ct.defaults, func(s reflect.Value) error { return d(s.Field(idx)) })
			}
			continue
		}
		if !f.IsExported() || injectedField(f) {
			continue
		}
		tag := f.Tag.Get("live")
		if _, url := urlTag(tag); tag == "-" || url {
			continue // not a prop: state, or kept in the address
		}
		name, opts, _ := strings.Cut(tag, ",")
		if name == "" || name == "required" || name == "default" || name == "client" || name == "show" {
			if name != "" {
				opts = name + "," + opts
			}
			name = kebab(f.Name)
		}
		if sname, as := describeSlot(f); as != nil {
			for _, k := range as.order {
				if ifDirectiveNames[k] {
					return nil, fmt.Errorf("live: %s.%s: its rows' field %s would be the attribute :%s, which is a directive (:if, :else-if, :else); rename it", t.Name(), f.Name, pascal(k), k)
				}
			}
			for _, p := range as.props {
				if p.of == "" {
					continue
				}
				of, ok := t.FieldByName(p.of)
				if k := of.Type; !ok || !of.IsExported() || k.Kind() != reflect.Slice && k.Kind() != reflect.Array {
					return nil, fmt.Errorf("live: %s.%s: the %s slot's prop %s is of:%q, which must name a slice field of %s (as Rows []Order)", t.Name(), f.Name, sname, p.name, p.of, t.Name())
				}
			}
			ct.argSlots[sname] = as
			if !as.repeated {
				continue
			}
			// A repeated slot's rows can come from Go too: :columns or
			// <slot:column> tags fill the same field.
		}
		switch f.Type {
		case slotT:
			if f.Name == "Children" || hasTagOption(opts, "default") {
				ct.slots[""] = i
			} else {
				ct.slots[name] = i
			}
			continue
		case attrsT:
			ct.attrs = i
			continue
		}
		if hasTagOption(opts, "show") {
			if !isState(f.Type) || f.Type != reflect.TypeFor[State[bool]]() {
				return nil, fmt.Errorf("live: %s.%s: show is for a live.State[bool]", t.Name(), f.Name)
			}
			if ct.show != "" {
				return nil, fmt.Errorf("live: %s: one State is tagged show; %s is the second", t.Name(), f.Name)
			}
			ct.show = name
			ct.ahead = hasTagOption(opts, "ahead")
		}
		if ifDirectiveNames[name] {
			return nil, fmt.Errorf("live: %s.%s: the prop %q would be written :%s, which is a directive (:if, :else-if, :else); rename it, or name it with a live tag", t.Name(), f.Name, name, name)
		}
		ct.props[name] = propField{index: i, required: hasTagOption(opts, "required"), typ: f.Type}
		ct.order = append(ct.order, name)
		if def, ok := f.Tag.Lookup("default"); ok {
			v, err := convert(f.Type, def)
			if err != nil {
				return nil, fmt.Errorf("live: %s.%s: default %q: %v", t.Name(), f.Name, def, err)
			}
			idx := i
			ct.defaults = append(ct.defaults, func(s reflect.Value) error { s.Field(idx).Set(v); return nil })
		}
	}
	if !embeds {
		return nil, fmt.Errorf("live: Register[%s]: embed live.Component or live.Layout", t.Name())
	}
	if len(watchesOf(t)) > 0 && !ct.layout {
		ct.live = true // it is drawn again on its own
	}
	if ct.base != nil && ct.live {
		return nil, fmt.Errorf("live: %s embeds %s, so it is stateless: it can't also embed live.LiveComponent or live.Watch", t.Name(), ct.base.typ.Name())
	}
	if _, ok := ct.slots[""]; ct.layout && !ok {
		return nil, fmt.Errorf("live: %s embeds live.Layout, so it has a Children live.Node field, where the page goes", t.Name())
	}
	return ct, nil
}

// registered is a snapshot of the registry.
func registered() map[string]*componentType {
	registry.Lock()
	defer registry.Unlock()
	out := make(map[string]*componentType, len(registry.byTag))
	for k, v := range registry.byTag {
		out[k] = v
	}
	return out
}

// newInstance builds a component for one use: defaults, Init, then props.
func (ct *componentType) newInstance(ctx context.Context) (reflect.Value, error) {
	v := reflect.New(ct.typ)
	for _, d := range ct.defaults {
		if err := d(v.Elem()); err != nil {
			return v, err
		}
	}
	if f, ok := ctx.Value(injectKey{}).(func(context.Context, any)); ok {
		f(ctx, v.Interface())
	}
	u, _ := ctx.Value(addressKey{}).(*url.URL)
	injectFields(ctx, v, u)
	return v, callHook(v, "Init", ctx, nil)
}

// tagOf is t's tag: its name in kebab case, after its module's name when
// t comes from another module than the app's, such as a component kit's:
// the ui package's Dialog is live--dialog, so the app can have a Dialog too.
// Templates still name it Dialog, and its file is dialog.html.
func tagOf(t reflect.Type) string { return kitPrefix(t.PkgPath()) + kebab(t.Name()) }

// fileName is the component's template file without .html: dialog.
func (ct *componentType) fileName() string {
	return strings.ReplaceAll(kebab(ct.typ.Name()), "-", "_")
}

// buildModules are the main module's path and its dependencies'.
var buildModules = sync.OnceValues(func() (string, []string) {
	bi, ok := debug.ReadBuildInfo()
	if !ok {
		return "", nil
	}
	deps := make([]string, 0, len(bi.Deps))
	for _, d := range bi.Deps {
		deps = append(deps, d.Path)
	}
	return bi.Main.Path, deps
})

// kitPrefix is "kit--" for a package of the module github.com/acme/kit
// (and "live--" for liveview's ui) when the app is another module; ""
// for the app's own packages.
func kitPrefix(pkg string) string {
	if inModule(pkg, libModule+"/ui") {
		return "live--" // the library's kit, in any build, its own tests too
	}
	main, deps := buildModules()
	if main == "" || inModule(pkg, main) {
		return ""
	}
	mod := ""
	for _, d := range deps {
		if inModule(pkg, d) && len(d) > len(mod) {
			mod = d
		}
	}
	if mod == "" {
		return ""
	}
	return kitName(mod) + "--"
}

// kitName is a module's last element, as a tag: kit for
// github.com/acme/kit, or ui for example.com/ui/v2. liveview's own
// module is live: its ui package's Dialog is live--dialog.
func kitName(mod string) string {
	if mod == libModule {
		return "live"
	}
	parts := strings.Split(mod, "/")
	last := parts[len(parts)-1]
	if len(parts) > 1 && len(last) > 1 && last[0] == 'v' && strings.Trim(last[1:], "0123456789") == "" {
		last = parts[len(parts)-2]
	}
	var b strings.Builder
	for _, r := range strings.ToLower(last) {
		if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' {
			b.WriteRune(r)
		} else if b.Len() > 0 && !strings.HasSuffix(b.String(), "-") {
			b.WriteByte('-')
		}
	}
	return strings.TrimSuffix(b.String(), "-")
}

func inModule(pkg, mod string) bool { return pkg == mod || strings.HasPrefix(pkg, mod+"/") }

// kebab turns CartItem into cart-item and HTMLView into html-view.
func kebab(s string) string {
	var b strings.Builder
	rs := []rune(s)
	for i, r := range rs {
		if unicode.IsUpper(r) {
			if i > 0 && (unicode.IsLower(rs[i-1]) || i+1 < len(rs) && unicode.IsLower(rs[i+1])) {
				b.WriteByte('-')
			}
			r = unicode.ToLower(r)
		}
		b.WriteRune(r)
	}
	return b.String()
}

func sortedTags(m map[string]*componentType) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, "x-"+k)
	}
	sort.Strings(out)
	return out
}
