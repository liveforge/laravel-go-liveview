package live

import (
	"context"
	"fmt"
	"reflect"
	"strings"
	"time"
)

// A component with Rules or Authorize of its own is its form: a
// <form @submit="Save"> in its template fills the fields its inputs name,
// checked first on a copy, and then calls Save, which takes no form.
//
//	type LevelForm struct {
//		live.Component
//		ID   int64
//		Name string
//	}
//
//	func (f *LevelForm) Rules() validation.Rules { … }
//	func (f *LevelForm) Save(r *web.Request) *web.Response { … f.Name … }

// checksItself reports whether ct has rules of its own.
func checksItself(ct *componentType) bool {
	pt := reflect.PointerTo(ct.typ)
	_, rules := pt.MethodByName("Rules")
	_, auth := pt.MethodByName("Authorize")
	return rules || auth
}

// formOf reads the forms of a component's template: the handlers they
// submit to, and, when the component is their form, the field each input
// names. It returns the template with each v-model written out.
func formOf(ct *componentType, comps map[string]*componentType, file, src string) (string, map[string]map[string]int, *selfForm, error) {
	if !strings.Contains(src, "<form") {
		return src, nil, nil, nil
	}
	own := &selfForm{shown: map[string]string{}, secret: map[string]bool{}}
	self, pt := checksItself(ct), reflect.PointerTo(ct.typ)
	forms := map[string]map[string]int{}
	var out strings.Builder
	var fields map[string]int // the open form's, when the component is it
	for i := 0; i < len(src); {
		if strings.HasPrefix(src[i:], "{{") {
			k := actionClose(src[i:])
			if k < 0 {
				break
			}
			out.WriteString(src[i : i+k+2])
			i += k + 2
			continue
		}
		if strings.HasPrefix(src[i:], "</form") {
			fields = nil
		}
		if src[i] != '<' || i+1 >= len(src) || !isLetter(src[i+1]) {
			out.WriteByte(src[i])
			i++
			continue
		}
		tag, err := readTag(src, i)
		if err != nil {
			return "", nil, nil, fmt.Errorf("%s:%d: %v", file, line(src, i), err)
		}
		raw := src[i:tag.end]
		if tag.name == "form" {
			for _, a := range tag.attrs {
				event := strings.TrimPrefix(strings.TrimPrefix(a.name, "@"), "lv:")
				if !isEventAttr(a.name) || event != "submit" && !strings.HasPrefix(event, "submit.") {
					continue
				}
				name := strings.TrimSpace(a.value)
				m, ok := pt.MethodByName(name)
				if !ok || !eventShape(m.Type) {
					continue
				}
				if forms[name] == nil {
					forms[name] = map[string]int{}
				}
				if self && m.Type.NumIn() == 1+lead(m.Type, 1) {
					fields = forms[name]
				}
			}
		} else if fields != nil {
			if raw, err = inputField(ct, comps, tag, raw, i, fmt.Sprintf("%s:%d", file, line(src, i)), own, fields); err != nil {
				return "", nil, nil, err
			}
		} else if (tag.name == "input" || tag.name == "textarea" || tag.name == "select") && startName.MatchString(strings.TrimPrefix(attrOf(tag, "v-model"), ".")) {
			return "", nil, nil, fmt.Errorf("%s:%d: v-model=%q is for the form of a component with Rules or Authorize, submitted to a handler that takes no form", file, line(src, i), attrOf(tag, "v-model"))
		}
		out.WriteString(raw)
		i = tag.end
		if tag.name != "textarea" || fields == nil {
			continue
		}
		end := strings.Index(src[i:], "</textarea")
		if end < 0 {
			continue
		}
		body := strings.TrimSpace(src[i : i+end])
		if model := strings.TrimPrefix(attrOf(tag, "v-model"), "."); model != "" {
			if body != "" {
				return "", nil, nil, fmt.Errorf("%s:%d: v-model=%q shows %s already: leave the <textarea> empty", file, line(src, i), model, model)
			}
			f, _ := ct.typ.FieldByName(model)
			name := attrOf(tag, "name")
			if name == "" {
				name = fieldInputName(f)
			}
			out.WriteString("{{lvModel $ `" + name + "` $." + model + "}}")
			i += end
		} else if m := shownField.FindStringSubmatch(body); m != nil && strings.HasPrefix(body, "{{") {
			own.shown[attrOf(tag, "name")] = m[1]
		}
	}
	return out.String(), forms, own, nil
}

func has(tag *tagToken, name string) bool {
	for _, a := range tag.attrs {
		if a.name == name || a.name == ":"+name || a.name == "v-bind" || strings.HasPrefix(a.name, "bind:") || strings.HasPrefix(a.name, "v-model") {
			return true
		}
	}
	return false
}

func attrOf(tag *tagToken, name string) string {
	for _, a := range tag.attrs {
		if a.name == name {
			return a.value
		}
	}
	return ""
}

// named is ct's field an input's name stands for: by its json or live
// name, or its own, whatever the case and dashes.
func named(ct *componentType, tag *tagToken) (reflect.StructField, bool) {
	name := attrOf(tag, "name")
	if name == "" || strings.Contains(name, "{{") {
		return reflect.StructField{}, false
	}
	want := plainName(name)
	for i := 0; i < ct.typ.NumField(); i++ {
		f := ct.typ.Field(i)
		if !takesInput(f) {
			continue
		}
		if plainName(ruleName(f)) == want || plainName(f.Name) == want {
			return f, true
		}
	}
	return reflect.StructField{}, false
}

// takesInput reports whether a form may set field f.
func takesInput(f reflect.StructField) bool {
	return !(f.Anonymous || !f.IsExported() || keptFromBrowser(f.Tag) || injectedField(f) || isState(f.Type) || f.Type == slotT || f.Type == attrsT || f.Type == uploadType)
}

func plainName(s string) string {
	s = strings.TrimSuffix(s, "[]")
	return strings.ToLower(strings.NewReplacer("-", "", "_", "").Replace(s))
}

// ruleName is the name validation knows a field by.
func ruleName(f reflect.StructField) string {
	if j, _, _ := strings.Cut(f.Tag.Get("json"), ","); j != "" {
		return j
	}
	return f.Name
}

// inputField notes the field an input of the component's form is for, by
// its v-model or its name, and which it shows.
func inputField(ct *componentType, comps map[string]*componentType, tag *tagToken, raw string, from int, at string, own *selfForm, fields map[string]int) (string, error) {
	in := comps[strings.TrimPrefix(tag.name, "x-")]
	if in == nil && tag.name != "input" && tag.name != "textarea" && tag.name != "select" {
		return raw, nil
	}
	f, ok := named(ct, tag)
	shown := shows(tag)
	if model := attrOf(tag, "v-model"); model != "" {
		fail := func(format string, args ...any) error {
			return fmt.Errorf("%s: "+format, append([]any{at}, args...)...)
		}
		name := strings.TrimPrefix(strings.TrimPrefix(strings.TrimSpace(model), "$"), ".")
		if f, ok = ct.typ.FieldByName(name); !ok || len(f.Index) != 1 || !takesInput(f) {
			var names []string
			for i := 0; i < ct.typ.NumField(); i++ {
				if g := ct.typ.Field(i); takesInput(g) {
					names = append(names, g.Name)
				}
			}
			return "", fail("v-model=%q: %s has no field %s a form sets%s", model, ct.typ.Name(), name, didYouMean(name, names))
		}
		var err error
		if raw, err = modelInput(in, tag, raw, from, f, fail); err != nil {
			return "", err
		}
		shown = f.Name
	}
	if !ok {
		return raw, nil
	}
	name := strings.TrimSuffix(attrOf(tag, "name"), "[]")
	if name == "" {
		name = fieldInputName(f)
	}
	fields[name] = f.Index[0]
	if attrOf(tag, "type") == "password" {
		own.secret[name] = true
	} else if shown != "" {
		own.shown[name] = shown
	}
	return raw, nil
}

// selfForm is what the browser's early drawing and a failed submit need of
// a component's form: the field each input shows, by its name, and the
// passwords.
type selfForm struct {
	shown  map[string]string
	secret map[string]bool
}

// formValue is a value as an input shows it, as old does: a nil pointer
// and a time never set show nothing.
func formValue(v any) string {
	rv := reflect.ValueOf(v)
	for rv.Kind() == reflect.Pointer || rv.Kind() == reflect.Interface {
		if rv.IsNil() {
			return ""
		}
		rv = rv.Elem()
	}
	if !rv.IsValid() {
		return ""
	}
	if t, ok := rv.Interface().(time.Time); ok {
		if t.IsZero() {
			return ""
		}
		if t.Equal(time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, t.Location())) {
			return t.Format("2006-01-02")
		}
		return t.Format("2006-01-02T15:04")
	}
	return fmt.Sprint(rv.Interface())
}

// entryOf is target's entry; nil for the page. s.mu is held.
func (s *Session) entryOf(target any) *liveEntry {
	for _, en := range s.comps {
		if en.inst.Interface() == target {
			return en
		}
	}
	return nil
}

// ownForm is the fields handler name of target submits, when target is
// its own form.
func (s *Session) ownForm(target any, name string) (*liveEntry, map[string]int) {
	if s.e == nil || s.e.cfg.Validate == nil || target == s.page {
		return nil, nil
	}
	en := s.entryOf(target)
	if en == nil || len(en.ct.forms[name]) == 0 {
		return nil, nil
	}
	return en, en.ct.forms[name]
}

// checkOwn fills a copy of a component with what its form sent and checks
// it; the component itself is left as it was.
func (s *Session) checkOwn(ctx context.Context, en *liveEntry, fields map[string]int, args map[string]any) (reflect.Value, error) {
	filled := reflect.New(en.ct.typ)
	filled.Elem().Set(en.inst.Elem())
	args = expandKeys(args)
	data, bad := map[string]any{}, map[string][]string{}
	names := map[string]string{} // validation's name for a field → the input's
	for name, i := range fields {
		f, to := en.ct.typ.Field(i), filled.Elem().Field(i)
		names[ruleName(f)] = name
		raw, ok := lookup(args, name)
		if !ok {
			// The browser leaves out a box not ticked, and a list with
			// nothing chosen.
			if k := f.Type.Kind(); k == reflect.Bool || k == reflect.Slice {
				to.SetZero()
			}
			continue
		}
		data[ruleName(f)] = raw
		if str, ok := raw.(string); ok && strings.TrimSpace(str) == "" && f.Type.Kind() != reflect.String {
			to.SetZero()
			continue
		}
		if nestable(f.Type) {
			if v, ok := bindNested(f.Type, raw, name, true, &bad); ok {
				to.Set(v)
				continue
			}
		}
		if _, list := raw.([]any); !list && f.Type.Kind() == reflect.Slice {
			raw = []any{raw}
		}
		v, err := convert(f.Type, raw)
		if err != nil {
			bad[name] = []string{err.Error()}
			continue
		}
		to.Set(v)
	}
	failed, err := s.e.cfg.Validate(ctx, filled.Interface(), data)
	if err != nil {
		return reflect.Value{}, err
	}
	for k, msgs := range failed {
		head, rest, _ := strings.Cut(k, ".")
		if name, ok := names[head]; ok {
			k = name
			if rest != "" {
				k += "." + rest
			}
		}
		if bad[k] == nil {
			bad[k] = msgs // a value that didn't convert is reported as such
		}
	}
	if len(bad) > 0 {
		return reflect.Value{}, &InvalidError{Fields: bad}
	}
	return filled, nil
}

// keepOwn gives a component the fields its form sent, now checked.
func (en *liveEntry) keepOwn(filled reflect.Value, fields map[string]int) {
	for _, i := range fields {
		en.inst.Elem().Field(i).Set(filled.Elem().Field(i))
	}
}

// closeAround closes the nearest component around en that shows while a
// State is true and is told to close on a save (<Dialog close-on-save>).
func (s *Session) closeAround(en *liveEntry) {
	for at := en.within; at != ""; {
		around := s.comps[at]
		if around == nil {
			return
		}
		v := around.inst.Elem()
		if p, ok := around.ct.props["close-on-save"]; ok && around.ct.show != "" && v.Field(p.index).Kind() == reflect.Bool && v.Field(p.index).Bool() {
			if open, ok := v.Field(around.ct.props[around.ct.show].index).Addr().Interface().(*State[bool]); ok {
				open.Set(false)
			}
			return
		}
		at = around.within
	}
}

// bindProps spreads v-bind's value over the props it names, those the
// tag gives itself left alone.
func bindProps(ct *componentType, kv []any) ([]any, error) {
	for i := 0; i+1 < len(kv); i += 2 {
		if kv[i] != "$bind" {
			continue
		}
		val := kv[i+1]
		out := append(append([]any{}, kv[:i]...), kv[i+2:]...)
		if sv, ok := val.(stateValuer); ok {
			val = sv.stateValue()
		}
		given := map[string]bool{}
		for j := 0; j+1 < len(out); j += 2 {
			if k, ok := out[j].(string); ok {
				given[k] = true
			}
		}
		rv := reflect.ValueOf(val)
		for rv.Kind() == reflect.Pointer && !rv.IsNil() {
			rv = rv.Elem()
		}
		for _, name := range ct.order {
			if given[name] {
				continue
			}
			switch rv.Kind() {
			case reflect.Map:
				if rv.Type().Key().Kind() != reflect.String {
					return nil, fmt.Errorf("<%s v-bind>: a map of names to values, not %T", ct.typ.Name(), val)
				}
				for _, k := range rv.MapKeys() {
					if plainName(k.String()) == plainName(name) {
						out = append(out, name, rv.MapIndex(k).Interface())
						break
					}
				}
			case reflect.Struct:
				for i := 0; i < rv.NumField(); i++ {
					if f := rv.Type().Field(i); f.IsExported() && !f.Anonymous && plainName(f.Name) == plainName(name) {
						out = append(out, name, rv.Field(i).Interface())
						break
					}
				}
			case reflect.Invalid, reflect.Pointer:
			default:
				return nil, fmt.Errorf("<%s v-bind>: a struct or a map of names to values, not %T", ct.typ.Name(), val)
			}
		}
		return out, nil
	}
	return kv, nil
}
