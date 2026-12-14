package live

import (
	"fmt"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"
)

// Nested forms. A form's rows are a slice in its struct, and its inputs
// name them by index, as Go does:
//
//	type OrderForm struct{ Items []LineItem `json:"items"` }
//
//	<input name="items[0].name">   (or items.0.name, items[0][name])
//
// expandKeys turns those names into nested values, and bindStruct binds
// a slice of structs (or a struct) from them, reporting a value that
// doesn't convert by its dotted path: items.0.qty.

// pathSegments splits items[0].name, items.0.name and items[0][name]
// into items, 0, name.
func pathSegments(key string) []string {
	var out []string
	var b strings.Builder
	flush := func() {
		if b.Len() > 0 {
			out = append(out, b.String())
			b.Reset()
		}
	}
	for _, r := range key {
		switch r {
		case '.', '[', ']':
			flush()
		default:
			b.WriteRune(r)
		}
	}
	flush()
	return out
}

// expandKeys nests the keys of a form that name paths; other keys stay
// as they are. A path's value lands in maps, keyed by segment.
func expandKeys(args map[string]any) map[string]any {
	nested := false
	for k := range args {
		if strings.ContainsAny(k, ".[") {
			nested = true
			break
		}
	}
	if !nested {
		return args
	}
	out := make(map[string]any, len(args))
	defer func() {
		for k, v := range out {
			out[k] = listsOf(v)
		}
	}()
	for k, v := range args {
		segs := pathSegments(k)
		if len(segs) <= 1 {
			out[k] = v
			continue
		}
		m := out
		for i, s := range segs {
			if i == len(segs)-1 {
				m[s] = v
				break
			}
			next, ok := m[s].(map[string]any)
			if !ok {
				next = map[string]any{}
				m[s] = next
			}
			m = next
		}
	}
	return out
}

// listsOf turns the maps expandKeys made whose keys are all indexes
// into lists, as the validator reads rows.
func listsOf(v any) any {
	m, ok := v.(map[string]any)
	if !ok {
		return v
	}
	for k, sub := range m {
		m[k] = listsOf(sub)
	}
	if l, ok := listOf(m); ok && len(m) > 0 {
		return l
	}
	return m
}

// nestable reports whether a field binds from nested values: a struct
// other than time.Time, or a slice or array of them.
func nestable(t reflect.Type) bool {
	if t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	switch t.Kind() {
	case reflect.Struct:
		return t != reflect.TypeFor[time.Time]()
	case reflect.Slice, reflect.Array:
		return nestable(t.Elem())
	}
	return false
}

// bindNested binds raw (a map, or a list) into a value of type t; the
// values that don't convert are added to bad under prefix.
func bindNested(t reflect.Type, raw any, prefix string, lenient bool, bad *map[string][]string) (reflect.Value, bool) {
	base := t
	if base.Kind() == reflect.Pointer {
		base = base.Elem()
	}
	switch base.Kind() {
	case reflect.Struct:
		m, ok := raw.(map[string]any)
		if !ok {
			return reflect.Value{}, false
		}
		v, sub := bindStruct(t, m, lenient)
		for k, msgs := range sub {
			addBad(bad, prefix+"."+k, msgs)
		}
		return v, true
	case reflect.Slice, reflect.Array:
		items, ok := listOf(raw)
		if !ok {
			return reflect.Value{}, false
		}
		var v reflect.Value
		if base.Kind() == reflect.Slice {
			v = reflect.MakeSlice(base, len(items), len(items))
		} else {
			v = reflect.New(base).Elem()
		}
		for i, item := range items {
			if i >= v.Len() {
				addBad(bad, prefix, []string{fmt.Sprintf("has room for %d", v.Len())})
				break
			}
			ev, ok := bindNested(base.Elem(), item, prefix+"."+strconv.Itoa(i), lenient, bad)
			if !ok {
				addBad(bad, prefix+"."+strconv.Itoa(i), []string{"is not a row"})
				continue
			}
			v.Index(i).Set(ev)
		}
		if t.Kind() == reflect.Pointer {
			p := reflect.New(base)
			p.Elem().Set(v)
			return p, true
		}
		return v, true
	}
	return reflect.Value{}, false
}

// listOf is a list's items: from a JSON array, or from a map keyed by
// index (what expandKeys makes of items[0], items[1]) in index order.
func listOf(raw any) ([]any, bool) {
	switch r := raw.(type) {
	case []any:
		return r, true
	case map[string]any:
		idx := make([]int, 0, len(r))
		for k := range r {
			n, err := strconv.Atoi(k)
			if err != nil || n < 0 {
				return nil, false
			}
			idx = append(idx, n)
		}
		sort.Ints(idx)
		out := make([]any, len(idx))
		for i, n := range idx {
			out[i] = r[strconv.Itoa(n)]
		}
		return out, true
	}
	return nil, false
}

func addBad(bad *map[string][]string, key string, msgs []string) {
	if *bad == nil {
		*bad = map[string][]string{}
	}
	(*bad)[key] = msgs
}

// A bind path: Form.Items[$i].Name. The first segment is a field of the
// page, tagged live:"client"; the rest are fields and indexes inside it.
type bindSeg struct {
	field string // a field name, or
	index string // an index: a $variable or a whole number
}

// parseBindPath parses a bind path; ok is false for a plain field name.
func parseBindPath(s string) ([]bindSeg, error) {
	if strings.HasPrefix(s, ".") || strings.HasPrefix(s, "$") {
		return nil, fmt.Errorf("name a field of the page, like Form.Items[$i].Name")
	}
	var segs []bindSeg
	rest := s
	for rest != "" {
		switch {
		case rest[0] == '[':
			end := strings.IndexByte(rest, ']')
			if end < 0 {
				return nil, fmt.Errorf("an index has no ]")
			}
			ix := strings.TrimSpace(rest[1:end])
			if !validIndex(ix) {
				return nil, fmt.Errorf("index %q: use a $variable or a whole number", ix)
			}
			segs = append(segs, bindSeg{index: ix})
			rest = rest[end+1:]
		case rest[0] == '.':
			rest = rest[1:]
		default:
			end := strings.IndexAny(rest, ".[")
			if end < 0 {
				end = len(rest)
			}
			name := rest[:end]
			for i, r := range name {
				if !(unicode.IsLetter(r) || r == '_' || i > 0 && unicode.IsDigit(r)) {
					return nil, fmt.Errorf("%q is not a field name", name)
				}
			}
			if !unicode.IsUpper(rune(name[0])) {
				return nil, fmt.Errorf("%s is not exported", name)
			}
			segs = append(segs, bindSeg{field: name})
			rest = rest[end:]
		}
	}
	if len(segs) == 0 || segs[0].field == "" {
		return nil, fmt.Errorf("start with a field of the page")
	}
	return segs, nil
}

func validIndex(ix string) bool {
	if strings.HasPrefix(ix, "$") && len(ix) > 1 {
		for i, r := range ix[1:] {
			if !(unicode.IsLetter(r) || r == '_' || i > 0 && unicode.IsDigit(r)) {
				return false
			}
		}
		return true
	}
	_, err := strconv.Atoi(ix)
	return err == nil
}

// bindTemplate is the path as the rendered address the browser sends
// back (Form.Items[{{$i}}].Name), and as the template expression of its
// value ((index $.Form.Items $i).Name).
func bindTemplate(segs []bindSeg) (addr, expr string) {
	var a strings.Builder
	expr = "$"
	for i, s := range segs {
		if s.field != "" {
			if i > 0 {
				a.WriteByte('.')
			}
			a.WriteString(s.field)
			expr += "." + s.field
			continue
		}
		ix := s.index
		if strings.HasPrefix(ix, "$") {
			a.WriteString("[{{" + ix + "}}]")
		} else {
			a.WriteString("[" + ix + "]")
		}
		expr = "(index " + expr + " " + ix + ")"
	}
	return a.String(), expr
}

// checkBindPath checks a path against the page's type at load time.
func checkBindPath(pt reflect.Type, path string) error {
	segs, err := parseBindPath(path)
	if err != nil {
		return err
	}
	t := pt
	for i, s := range segs {
		for t.Kind() == reflect.Pointer {
			t = t.Elem()
		}
		if s.field != "" {
			if t.Kind() != reflect.Struct {
				return fmt.Errorf("%s is a %s, which has no field %s", joinSegs(segs[:i]), t, s.field)
			}
			f, ok := t.FieldByName(s.field)
			if !ok || !f.IsExported() {
				var names []string
				for j := 0; j < t.NumField(); j++ {
					if t.Field(j).IsExported() {
						names = append(names, t.Field(j).Name)
					}
				}
				return fmt.Errorf("%s has no field %s%s", t, s.field, didYouMean(s.field, names))
			}
			if i == 0 && !hasTagOption(f.Tag.Get("live"), "client") {
				return fmt.Errorf("%s is not writable from the browser; tag it `live:\"client\"`", s.field)
			}
			t = f.Type
			continue
		}
		if t.Kind() != reflect.Slice && t.Kind() != reflect.Array {
			return fmt.Errorf("%s is a %s, not a slice to index", joinSegs(segs[:i]), t)
		}
		t = t.Elem()
	}
	return nil
}

func joinSegs(segs []bindSeg) string {
	var b strings.Builder
	for i, s := range segs {
		if s.field != "" {
			if i > 0 {
				b.WriteByte('.')
			}
			b.WriteString(s.field)
		} else {
			b.WriteString("[" + s.index + "]")
		}
	}
	return b.String()
}

// setPath writes a bound path the browser sent: Form.Items[2].Name. The
// page's field at its root must be tagged live:"client"; an index past
// the slice's end is refused.
func setPath(page any, path string, raw any) error {
	segs, err := parseBindPath(path)
	if err != nil {
		return &PublicError{Msg: fmt.Sprintf("live: %s: %v", path, err)}
	}
	v := reflect.ValueOf(page).Elem()
	f, ok := v.Type().FieldByName(segs[0].field)
	if !ok || !f.IsExported() || len(f.Index) != 1 || !hasTagOption(f.Tag.Get("live"), "client") {
		return &PublicError{Msg: fmt.Sprintf("live: %s is not writable from the browser (tag it `live:\"client\"`)", segs[0].field)}
	}
	v = v.FieldByIndex(f.Index)
	for _, s := range segs[1:] {
		for v.Kind() == reflect.Pointer {
			if v.IsNil() {
				return &PublicError{Msg: fmt.Sprintf("live: %s: a nil pointer on the way", path)}
			}
			v = v.Elem()
		}
		if s.field != "" {
			if v.Kind() != reflect.Struct {
				return &PublicError{Msg: fmt.Sprintf("live: %s: no field %s", path, s.field)}
			}
			sf, ok := v.Type().FieldByName(s.field)
			if !ok || !sf.IsExported() {
				return &PublicError{Msg: fmt.Sprintf("live: %s: no field %s", path, s.field)}
			}
			v = v.FieldByIndex(sf.Index)
			continue
		}
		n, err := strconv.Atoi(s.index)
		if err != nil || (v.Kind() != reflect.Slice && v.Kind() != reflect.Array) || n < 0 || n >= v.Len() {
			return &PublicError{Msg: fmt.Sprintf("live: %s: no row %s", path, s.index)}
		}
		v = v.Index(n)
	}
	val, err := convert(v.Type(), raw)
	if err != nil {
		return &PublicError{Msg: fmt.Sprintf("live: %s: %v", path, err)}
	}
	v.Set(val)
	return nil
}
