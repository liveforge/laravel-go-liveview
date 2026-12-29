package live

import (
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"

	"github.com/liveforge/laravel-go-liveview/internal/tmplcheck"
)

// A component's template may have another component as its root, as in
// Vue:
//
//	<!-- edit_form.html -->
//	<Dialog :open="Open">…</Dialog>
//
// The caller's extra attributes then fall through to that component: one
// of its props takes the attribute of that name, class adds to its class,
// and the rest land on its own root. A live component's id (and a script
// setup's mark) needs an element of its own, though, as the inner one may
// have an id too: the compiler puts <lv-c> around it, which has no box and
// takes none of the caller's attributes.

const (
	wrapperOpen  = `<lv-c `
	wrapperStyle = `lv-c{display:contents}`
	// fallAttr marks, for call, the tag that takes the extra attributes.
	fallAttr = "$fall"
)

// templateRoot is what injectRoot found at the root of a template: an
// element (tag) or a component (inner), or neither.
type templateRoot struct {
	tag, inner string
	wrapLine   int // the root's line, when it is wrapped in <lv-c>
}

func (r templateRoot) found() bool { return r.tag != "" || r.inner != "" }

// componentRoot marks the component tag at src[at:], the root of a
// template, to take the extra attributes, and wraps it when the component
// is live or has a script setup (own, the marks for its element).
func componentRoot(file, src string, at int, tag *tagToken, live bool, own []string) (string, templateRoot, error) {
	root := templateRoot{inner: strings.TrimPrefix(tag.name, "x-")}
	end := tag.end
	if !tag.selfClosing {
		_, after, err := findClose(src, tag.end, tag.name)
		if err != nil {
			return "", templateRoot{}, fmt.Errorf("%s:%d: <%s>: %v", file, line(src, at), tag.name, err)
		}
		end = after
	}
	open := src[at:tag.end]
	for _, a := range tag.attrs {
		if a.name == "attrs" { // the marker: this is the root, which it now says
			open = open[:a.at-at] + open[a.to-at:]
			break
		}
	}
	if root.inner != suspenseCT.tag { // <Suspense> takes no attributes
		n := 1 + len(tag.name)
		open = open[:n] + " " + fallAttr + open[n:]
	}
	out := open + src[tag.end:end]
	if live || len(own) > 0 {
		root.wrapLine = line(src, at)
		mark := "$.LiveMark"
		if len(own) > 0 {
			mark += " " + strings.Join(own, " ")
		}
		out = "<lv-c{{" + mark + "}}>" + out + "</lv-c>"
	}
	return src[:at] + out + src[end:], root, nil
}

// noWrap are the elements that stand only in a parent of their own kind,
// so <lv-c> can't come between: a browser moves it, or drops it.
var noWrap = tmplcheck.Set("tr", "td", "th", "thead", "tbody", "tfoot", "caption", "colgroup", "col", "li", "dt", "dd", "option", "optgroup", "summary", "legend")

// resolveRoots follows each component whose root is a component to the
// element the attributes land on in the end.
func resolveRoots(comps map[string]*componentFile, path func(tag string) string) error {
	land := map[*componentFile]string{}
	for _, tag := range slices.Sorted(maps.Keys(comps)) {
		cf := comps[tag]
		if cf.inner == "" {
			continue
		}
		seen := map[*componentFile]bool{cf: true}
		at := cf
		for at.inner != "" {
			next := comps[at.inner]
			if next == nil || seen[next] || next.ct == suspenseCT {
				break // an unknown one is reported where its tag compiles
			}
			seen[next] = true
			cf.falls = append(cf.falls, next)
			at = next
		}
		land[cf] = at.rootTag
		if cf.wrapLine > 0 && noWrap[at.rootTag] {
			return fmt.Errorf("%s:%d: %s's root is %s, a <%s>, which can't have an element around it, and %s needs one for its updates; write the <%s> in this template", path(tag), cf.wrapLine, cf.ct.typ.Name(), cf.falls[0].ct.typ.Name(), at.rootTag, cf.ct.typ.Name(), at.rootTag)
		}
	}
	for cf, tag := range land {
		cf.rootTag = tag
	}
	return nil
}

// takeFall removes the mark componentRoot left on a tag.
func takeFall(t *tagToken) (*tagToken, bool) {
	for i, a := range t.attrs {
		if a.name == fallAttr {
			c := *t
			c.attrs = append(append([]tagAttr{}, t.attrs[:i]...), t.attrs[i+1:]...)
			return &c, true
		}
	}
	return t, false
}

// fallsTo reports whether a component that cf's extra attributes go on to
// takes key, as a prop or in its live.Attrs.
func (cf *componentFile) fallsTo(key string, a tagAttr, dynamic bool) (bool, error) {
	for _, in := range cf.falls {
		p, ok := in.ct.props[key]
		if !ok {
			if in.ct.attrs >= 0 {
				return true, nil
			}
			continue
		}
		name := in.ct.typ.Name()
		switch {
		case isState(p.typ):
			return false, fmt.Errorf("%s is a State of %s, which %s's template holds: give %s a field for it and pass that on", key, name, cf.ct.typ.Name(), cf.ct.typ.Name())
		case !a.hasValue && p.typ.Kind() != reflect.Bool:
			return false, fmt.Errorf("give %s a value; it is a %s of %s", key, p.typ, name)
		case !dynamic && a.hasValue && !strings.Contains(a.value, "{{"):
			if _, err := convert(p.typ, a.value); err != nil {
				return false, err
			}
		}
		return true, nil
	}
	return false, nil
}

// checkFallEvents refuses a DOM event on a component whose root is a live
// component: it would go to that one's handlers, not the caller's.
func (c *compiler) checkFallEvents(cf *componentFile, tag *tagToken, ln int) error {
	for _, in := range cf.falls {
		if !in.ct.live {
			continue
		}
		for _, a := range tag.attrs {
			if isEventAttr(a.name) || strings.HasPrefix(a.name, "bind:") {
				return fmt.Errorf("%s:%d: <%s %s>: %s's root is %s, a live component, so its DOM events are its own: handle them in %s's template", c.file, ln, tag.name, a.name, cf.ct.typ.Name(), in.ct.typ.Name(), cf.ct.typ.Name())
			}
		}
		return nil
	}
	return nil
}

// spreadFall replaces a call's $fall, the extra attributes of the
// component whose root this one is, with what they are to it: props of
// ct, or extra attributes of its own. They come after what the template
// passes, so the caller's win.
func spreadFall(ct *componentType, kv []any) []any {
	for i := 0; i+1 < len(kv); i += 2 {
		if kv[i] != fallAttr {
			continue
		}
		extra, _ := kv[i+1].([]attrKV)
		out := append(append([]any{}, kv[:i]...), kv[i+2:]...)
		for _, a := range extra {
			if p, ok := ct.props[a.name]; ok && !isState(p.typ) {
				out = append(out, a.name, a.value)
			} else {
				out = append(out, "$extra:"+a.name, a.value)
			}
		}
		return out
	}
	return kv
}

// addExtra adds an extra attribute, and returns its value: one given twice
// (on the root of a template, and by its caller) takes the later value,
// and class both.
func (c *Component) addExtra(name string, val any) any {
	for i, a := range c.extra {
		if a.name != name {
			continue
		}
		if name == "class" && a.value != nil {
			if val == nil {
				val = ""
			}
			val = strings.TrimSpace(fmt.Sprint(a.value) + " " + fmt.Sprint(val))
		}
		c.extra[i].value = val
		return val
	}
	c.extra = append(c.extra, attrKV{name, val})
	return val
}
