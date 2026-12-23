package live

import (
	"fmt"
	"reflect"
	"regexp"
	"strings"

	"github.com/liveforge/laravel-go-liveview/internal/requestfield"
)

// A component is live, keeping its instance and handling its own events,
// when its template uses something of it that changes after it was drawn:
// an event naming one of its methods, a field the browser writes, a value
// that arrives later. live.LiveComponent says it is without looking.

var (
	eventUse  = regexp.MustCompile(`(?:^|\s)((?:@|lv:)[\w:.-]+|lv-success|lv-error)\s*=\s*(?:"([^"]*)"|'([^']*)')`)
	bindUses  = regexp.MustCompile(`(?:^|\s)((?:bind:[\w-]+|v-model[\w.]*))\s*=\s*(?:"([^"]*)"|'([^']*)')`)
	handles   = regexp.MustCompile(`\s+lv-handles\s*=\s*(?:"([^"]*)"|'([^']*)')`)
	startName = regexp.MustCompile(`^[A-Z]\w*`)
	fieldName = regexp.MustCompile(`^\.?([A-Z]\w*)`)
)

// takeHandles takes the lv-handles attributes off a template: the
// handlers a script the template can't show calls by name.
func takeHandles(file, src string) (string, []handlerUse) {
	var uses []handlerUse
	for _, m := range handles.FindAllStringSubmatchIndex(src, -1) {
		v := ""
		if m[2] >= 0 {
			v = src[m[2]:m[3]]
		} else {
			v = src[m[4]:m[5]]
		}
		for _, name := range strings.FieldsFunc(v, func(r rune) bool { return r == ' ' || r == ',' }) {
			uses = append(uses, handlerUse{name: name, nargs: -1, file: file, line: 1 + strings.Count(src[:m[0]], "\n")})
		}
	}
	if uses == nil {
		return src, nil
	}
	return handles.ReplaceAllString(src, ""), uses
}

// becomesLive is what in its template makes ct live, "" for nothing.
func becomesLive(ct *componentType, src string, cs *componentScript, handled []handlerUse) string {
	pt := reflect.PointerTo(ct.typ)
	own := func(name string) bool {
		m, ok := pt.MethodByName(name)
		return ok && !reservedMethods[name] && eventShape(m.Type)
	}
	for _, u := range handled {
		if own(u.name) {
			return fmt.Sprintf("lv-handles=%q", u.name)
		}
	}
	for _, m := range eventUse.FindAllStringSubmatch(src, -1) {
		for _, stmt := range strings.Split(m[2]+m[3], ";") {
			if name := startName.FindString(strings.TrimSpace(stmt)); name != "" && own(name) {
				return fmt.Sprintf("%s=%q", m[1], name)
			}
		}
	}
	for _, m := range bindUses.FindAllStringSubmatch(src, -1) {
		n := fieldName.FindStringSubmatch(strings.TrimSpace(m[2] + m[3]))
		if n == nil {
			continue
		}
		if f, ok := ct.typ.FieldByName(n[1]); ok && len(f.Index) == 1 && hasTagOption(f.Tag.Get("live"), "client") {
			return fmt.Sprintf("%s=%q", m[1], n[1])
		}
	}
	if cs != nil && cs.hasSetup {
		for _, m := range pushUse.FindAllStringSubmatch(stripJSComments(cs.setup), -1) {
			if own(m[1]) {
				return fmt.Sprintf("push(%q)", m[1])
			}
		}
	}
	live := reflect.TypeFor[Component]().PkgPath()
	for i := 0; i < ct.typ.NumField(); i++ {
		f := ct.typ.Field(i)
		if _, url := urlTag(f.Tag.Get("live")); url {
			return "its field " + f.Name + ", kept in the address"
		}
		if n := f.Type.Name(); f.Type.PkgPath() == live && (strings.HasPrefix(n, "Async[") || strings.HasPrefix(n, "Stream[")) {
			return "its field " + f.Name + ", which arrives later"
		}
	}
	if _, ok := pt.MethodByName("Update"); ok {
		return "its Update"
	}
	return ""
}

// because is ct.why for an error's text.
func because(ct *componentType) string {
	if ct.why == "" {
		return ""
	}
	return " (because of " + ct.why + ")"
}

// lead is how many of a method's arguments, from first on, the engine
// passes itself: a context.Context, a *web.Request, or both.
func lead(mt reflect.Type, first int) int {
	n := 0
	for i := first; i < mt.NumIn() && n < 2 && (mt.In(i) == ctxType || requestfield.Is(mt.In(i))); i++ {
		n++
	}
	return n
}

// eventShape reports whether a method can answer an event: it returns
// nothing, an error or a *web.Response.
func eventShape(mt reflect.Type) bool {
	return !mt.IsVariadic() && (mt.NumOut() == 0 || mt.NumOut() == 1 && mt.Out(0) == errType || answerOf(mt))
}

// opened are the handlers each template names, by "x-"+tag for a
// component's and by name for a page's.
type opened map[string]map[string]bool

func (o opened) add(template string, uses []handlerUse) {
	for _, u := range uses {
		if u.nargs <= bindUse || strings.HasPrefix(u.name, "{{") {
			continue
		}
		if o[template] == nil {
			o[template] = map[string]bool{}
		}
		o[template][u.name] = true
	}
}

// tagUse is a component's tag as compiled.
var tagUse = regexp.MustCompile(`"x-([\w-]+)"`)

// through writes to out what each template opens: the handlers it names,
// and those named by the components it uses that only draw, whose events
// are its own.
func (o opened) through(inside map[string][]string, comps map[string]*componentType, out opened) {
	if out == nil {
		return
	}
	add := func(at, from string) {
		for name := range o[from] {
			if out[at] == nil {
				out[at] = map[string]bool{}
			}
			out[at][name] = true
		}
	}
	for at := range inside {
		seen := map[string]bool{}
		var walk func(from string)
		walk = func(from string) {
			for _, tag := range inside[from] {
				if ct := comps[tag]; seen[tag] || ct == nil || ct.live {
					continue
				}
				seen[tag] = true
				add(at, "x-"+tag)
				walk("x-" + tag)
			}
		}
		walk(at)
	}
	for at := range o {
		add(at, at)
	}
}

// names reports whether target's own template names handler name: what
// opens to the browser a method that takes neither a context nor the
// request.
func (s *Session) names(target any, name string) bool {
	o := s.e.opened.Load()
	if o == nil {
		return false
	}
	if target != s.page {
		return (*o)["x-"+tagOf(reflect.TypeOf(target).Elem())][name]
	}
	t, err := s.e.templates()
	if err != nil {
		return false
	}
	at := s.e.templateOf(t, s.page)
	return (*o)[at][name] || (*o)[at[strings.LastIndexByte(at, '.')+1:]][name]
}
