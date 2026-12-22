package live

import (
	"fmt"
	"net/url"
	"reflect"
	"strconv"
	"strings"
	"sync"
)

// URL state. A page's or live component's field tagged `live:"url"` is
// kept in the page's address: it is read from the query string before
// Mount (and on a patch, such as the browser's back button), and after
// each event that changes it the browser's address is replaced to match,
// without a new history entry.
//
//	type Users struct {
//		live.LiveComponent
//		Query Query `live:"url"`  // ?search=…&sort=…&page=…
//	}
//	type Query struct {
//		Search string
//		Sort   string
//		Page   int
//	}
//
// A struct field keeps each of its exported fields of a plain type
// (string, bool, a number) under its kebab-case name, or the name its
// `url:"…"` tag gives; a plain field under its own name. `live:"url=u"`
// puts them under u.search, u.sort… (a plain field: under u), for two
// tables on one page. A zero value leaves the address; a key the
// address doesn't have leaves the field as it is.

// urlKey is one value a url field keeps in the address.
type urlKey struct {
	index []int // from the struct holding the field
	key   string
}

var urlKeysOf sync.Map // reflect.Type -> []urlKey

// urlKeys are t's url-kept values; t is a struct type.
func urlKeys(t reflect.Type) []urlKey {
	if v, ok := urlKeysOf.Load(t); ok {
		return v.([]urlKey)
	}
	var keys []urlKey
	for i := 0; i < t.NumField(); i++ {
		f := t.Field(i)
		prefix, ok := urlTag(f.Tag.Get("live"))
		if !ok || !f.IsExported() {
			continue
		}
		if f.Type.Kind() == reflect.Struct {
			if prefix != "" {
				prefix += "."
			}
			for j := 0; j < f.Type.NumField(); j++ {
				sf := f.Type.Field(j)
				if !sf.IsExported() || !plainKind(sf.Type.Kind()) {
					continue
				}
				name := sf.Tag.Get("url")
				if name == "-" {
					continue
				}
				if name == "" {
					name = kebab(sf.Name)
				}
				keys = append(keys, urlKey{index: []int{i, j}, key: prefix + name})
			}
			continue
		}
		if !plainKind(f.Type.Kind()) {
			continue
		}
		if prefix == "" {
			prefix = kebab(f.Name)
		}
		keys = append(keys, urlKey{index: []int{i}, key: prefix})
	}
	urlKeysOf.Store(t, keys)
	return keys
}

// urlTag reads a `live` tag: "url" or "url=prefix".
func urlTag(tag string) (prefix string, ok bool) {
	for _, p := range strings.Split(tag, ",") {
		p = strings.TrimSpace(p)
		if p == "url" {
			return "", true
		}
		if v, found := strings.CutPrefix(p, "url="); found {
			return v, true
		}
	}
	return "", false
}

func plainKind(k reflect.Kind) bool {
	switch k {
	case reflect.String, reflect.Bool,
		reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64,
		reflect.Float32, reflect.Float64:
		return true
	}
	return false
}

// structOf is v's struct, through a pointer; false when there's none.
func structOf(v reflect.Value) (reflect.Value, bool) {
	for v.IsValid() && (v.Kind() == reflect.Pointer || v.Kind() == reflect.Interface) {
		if v.IsNil() {
			return reflect.Value{}, false
		}
		v = v.Elem()
	}
	return v, v.IsValid() && v.Kind() == reflect.Struct
}

// fillURL sets v's url fields from q: the keys q has, as their types
// read them; a value that doesn't fit is left out.
func fillURL(v reflect.Value, q url.Values) {
	sv, ok := structOf(v)
	if !ok {
		return
	}
	for _, k := range urlKeys(sv.Type()) {
		raw, ok := q[k.key]
		if !ok || len(raw) == 0 {
			continue
		}
		f := sv.FieldByIndex(k.index)
		if cv, err := convert(f.Type(), raw[0]); err == nil {
			f.Set(cv)
		}
	}
}

// writeURL sets in q what v's url fields hold; reports whether v has any.
func writeURL(v reflect.Value, q url.Values) bool {
	sv, ok := structOf(v)
	if !ok {
		return false
	}
	keys := urlKeys(sv.Type())
	for _, k := range keys {
		f := sv.FieldByIndex(k.index)
		if f.IsZero() {
			q.Del(k.key)
			continue
		}
		switch f.Kind() {
		case reflect.Bool:
			q.Set(k.key, strconv.FormatBool(f.Bool()))
		default:
			q.Set(k.key, fmt.Sprint(f.Interface()))
		}
	}
	return len(keys) > 0
}

// hasURLFields reports whether the page or a live component keeps url
// fields; s.mu is held.
func (s *Session) hasURLFields() bool {
	if sv, ok := structOf(reflect.ValueOf(s.page)); ok && len(urlKeys(sv.Type())) > 0 {
		return true
	}
	for _, en := range s.comps {
		if sv, ok := structOf(en.inst); ok && len(urlKeys(sv.Type())) > 0 {
			return true
		}
	}
	return false
}

// fillAllURL applies the proposed address and returns a rollback for
// rejected patches. A key missing from the old URL may still have held
// an application default, so save the fields themselves.
func (s *Session) fillAllURL(q url.Values) func() {
	type saved struct{ field, value reflect.Value }
	var old []saved
	fill := func(v reflect.Value) {
		sv, ok := structOf(v)
		if !ok {
			return
		}
		for _, k := range urlKeys(sv.Type()) {
			f := sv.FieldByIndex(k.index)
			old = append(old, saved{f, reflect.ValueOf(f.Interface())})
		}
		fillURL(v, q)
	}
	fill(reflect.ValueOf(s.page))
	for _, en := range s.comps {
		fill(en.inst)
	}
	return func() {
		for _, f := range old {
			f.field.Set(f.value)
		}
	}
}

// syncURL replaces the browser's address when the url fields changed
// it; s.mu is held.
func (s *Session) syncURL() bool {
	if s.req == nil || s.req.URL == nil {
		return false
	}
	q := s.req.URL.Query()
	any := writeURL(reflect.ValueOf(s.page), q)
	for _, en := range s.comps {
		any = writeURL(en.inst, q) || any
	}
	if !any {
		return false
	}
	raw := q.Encode()
	if raw == s.req.URL.Query().Encode() {
		return false
	}
	u := *s.req.URL
	u.RawQuery = raw
	s.req.URL = &u
	s.req.RequestURI = u.RequestURI()
	s.js = append(s.js, Command{Op: "url", Arg: u.RequestURI()})
	return true
}
