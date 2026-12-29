package live

import (
	"fmt"
	"html"
	"html/template"
	"reflect"
	"regexp"
	"sort"
	"strings"
)

// bindAttrs rewrites the bound attributes of plain elements, as Vue's:
//
//	<input :disabled="Hidden" :aria-describedby="Described">
//	<div class="field" :class='{"wide": Wide, SpanClass: Columns}'>
//	<input v-bind="Control()">
//
// :name sets the attribute from an expression: false, nil or "" leaves
// it out, true writes it bare (a boolean attribute) or as "true", and
// anything else is its value, escaped for where it stands (a URL in
// href is checked as one). :class merges into the element's class; its
// value is a string, a list, or a map of class to condition. v-bind
// spreads a map of attributes with the same rules. The values are
// already in template syntax here: translateGo ran first. Component,
// slot and island tags keep :prop for their props.
func bindAttrs(file, src string) (string, error) {
	if !strings.Contains(src, ":") && !strings.Contains(src, "v-bind") {
		return src, nil
	}
	var out strings.Builder
	for i := 0; i < len(src); {
		switch {
		case strings.HasPrefix(src[i:], "{{"):
			k := actionClose(src[i:])
			if k < 0 {
				out.WriteString(src[i:])
				return out.String(), nil
			}
			out.WriteString(src[i : i+k+2])
			i += k + 2
		case strings.HasPrefix(src[i:], "<!--"):
			k := strings.Index(src[i:], "-->")
			if k < 0 {
				out.WriteString(src[i:])
				return out.String(), nil
			}
			out.WriteString(src[i : i+k+3])
			i += k + 3
		case src[i] == '<' && i+1 < len(src) && src[i+1] >= 'a' && src[i+1] <= 'z':
			tag, err := readTag(src, i)
			if err != nil {
				out.WriteByte(src[i])
				i++
				continue
			}
			lower := strings.ToLower(tag.name)
			if lower == "script" || lower == "style" {
				end := strings.Index(strings.ToLower(src[tag.end:]), "</"+lower)
				if end < 0 {
					end = len(src) - tag.end
				}
				out.WriteString(src[i : tag.end+end])
				i = tag.end + end
				continue
			}
			if strings.Contains(tag.name, ":") || strings.HasPrefix(tag.name, "x-") || !hasBound(tag) {
				out.WriteString(src[i:tag.end])
				i = tag.end
				continue
			}
			s, err := boundTag(tag, src[i:tag.end])
			if err != nil {
				return "", fmt.Errorf("%s:%d: %v", file, line(src, i), err)
			}
			out.WriteString(s)
			i = tag.end
		default:
			out.WriteByte(src[i])
			i++
		}
	}
	return out.String(), nil
}

func hasBound(t *tagToken) bool {
	for _, a := range t.attrs {
		if a.name == "v-bind" || strings.HasPrefix(a.name, ":") && !strings.HasPrefix(a.name, "::") {
			return true
		}
	}
	return false
}

var attrName = regexp.MustCompile(`^[a-zA-Z_][-a-zA-Z0-9_:.]*$`)

// boundTag writes one start tag with its bound attributes rewritten.
// The tag's line breaks stay, before its end, so later lines keep their
// numbers.
func boundTag(t *tagToken, raw string) (string, error) {
	confirmAttrs(t, nil)
	classExpr, staticClass := "", -1
	for i, a := range t.attrs {
		switch {
		case a.name == ":class":
			classExpr = a.value
		case a.name == "class":
			staticClass = i
		}
	}
	var b strings.Builder
	b.WriteString("<" + t.name)
	for i, a := range t.attrs {
		var s string
		switch {
		case a.name == ":class":
			continue
		case a.name == "v-bind":
			e, err := boundExpr(t, a)
			if err != nil {
				return "", err
			}
			s = "{{lvSpread " + e + "}}"
		case strings.HasPrefix(a.name, ":") && !strings.HasPrefix(a.name, "::"):
			name := a.name[1:]
			if !attrName.MatchString(name) {
				return "", fmt.Errorf("<%s %s>: %q isn't an attribute name", t.name, a.name, name)
			}
			if strings.HasPrefix(strings.ToLower(name), "on") {
				return "", fmt.Errorf("<%s %s>: bind an event with @%s, not an attribute", t.name, a.name, strings.TrimPrefix(strings.ToLower(name), "on"))
			}
			e, err := boundExpr(t, a)
			if err != nil {
				return "", err
			}
			// A boolean attribute is there or not; any other has a value.
			// Each keeps to one form: html/template wants an {{if}}'s
			// branches to end where the other's does.
			if booleanAttrs[strings.ToLower(name)] {
				s = fmt.Sprintf(`{{if lvBind %q %s}}%s{{end}}`, name, e, name)
			} else {
				s = fmt.Sprintf(`{{with $lvb := lvBind %q %s}}%s="{{$lvb.Text}}"{{end}}`, name, e, name)
			}
		case i == staticClass && classExpr != "":
			e, err := boundExpr(t, tagAttr{name: ":class", value: classExpr, hasValue: true})
			if err != nil {
				return "", err
			}
			s = `class="` + a.value + `{{lvClass ` + e + ` ` + fmt.Sprint(strings.TrimSpace(a.value) != "") + `}}"`
		default:
			s = rawAttr(a)
		}
		b.WriteString(" " + s)
	}
	if classExpr != "" && staticClass < 0 {
		e, err := boundExpr(t, tagAttr{name: ":class", value: classExpr, hasValue: true})
		if err != nil {
			return "", err
		}
		b.WriteString(` class="{{lvClass ` + e + ` false}}"`)
	}
	b.WriteString(strings.Repeat("\n", strings.Count(raw, "\n")))
	if t.selfClosing {
		b.WriteString(" />")
	} else {
		b.WriteString(">")
	}
	return b.String(), nil
}

// boundExpr is a bound attribute's expression, as one template argument.
func boundExpr(t *tagToken, a tagAttr) (string, error) {
	v := strings.TrimSpace(a.value)
	if !a.hasValue || v == "" {
		return "", fmt.Errorf("<%s %s>: give it an expression, as %s=\"Name\"", t.name, a.name, a.name)
	}
	if strings.Contains(v, "{{") {
		return "", fmt.Errorf("<%s %s=%q>: the value is an expression already: drop the {{ }}", t.name, a.name, a.value)
	}
	return "(" + v + ")", nil
}

// boundAttr is a bound attribute to write: bare, or with its text.
type boundAttr struct {
	Bare bool
	Text string
}

// booleanAttrs are the HTML attributes whose presence is their value.
var booleanAttrs = map[string]bool{
	"allowfullscreen": true, "async": true, "autofocus": true, "autoplay": true, "checked": true,
	"controls": true, "default": true, "defer": true, "disabled": true, "formnovalidate": true,
	"hidden": true, "inert": true, "ismap": true, "itemscope": true, "loop": true, "multiple": true,
	"muted": true, "nomodule": true, "novalidate": true, "open": true, "playsinline": true,
	"readonly": true, "required": true, "reversed": true, "selected": true,
}

// lvBind is a bound attribute's value: nil to leave it out.
func lvBind(name string, v any) *boundAttr {
	v = plain(v)
	switch x := v.(type) {
	case nil:
		return nil
	case bool:
		if !x {
			return nil
		}
		if booleanAttrs[strings.ToLower(name)] {
			return &boundAttr{Bare: true}
		}
		return &boundAttr{Text: "true"}
	case string:
		if x == "" {
			return nil
		}
		return &boundAttr{Text: x}
	}
	return &boundAttr{Text: fmt.Sprint(v)}
}

// plain is v without the wrapping a template sees: a State's value, a
// pointer's target, nil for a nil pointer.
func plain(v any) any {
	if s, ok := v.(interface{ stateValue() any }); ok {
		v = s.stateValue()
	}
	rv := reflect.ValueOf(v)
	for rv.IsValid() && (rv.Kind() == reflect.Pointer || rv.Kind() == reflect.Interface) {
		if rv.IsNil() {
			return nil
		}
		rv = rv.Elem()
	}
	if !rv.IsValid() {
		return nil
	}
	return rv.Interface()
}

// lvClass is the classes :class adds: a string, a list of them, or a
// map of class to condition (its true ones, in order of name). lead puts
// a space before them, after the element's own class.
func lvClass(v any, lead bool) string {
	var classes []string
	var add func(v any)
	add = func(v any) {
		v = plain(v)
		switch x := v.(type) {
		case nil:
		case string:
			if s := strings.TrimSpace(x); s != "" {
				classes = append(classes, s)
			}
		case []string:
			for _, c := range x {
				add(c)
			}
		default:
			rv := reflect.ValueOf(v)
			switch rv.Kind() {
			case reflect.Slice, reflect.Array:
				for i := 0; i < rv.Len(); i++ {
					add(rv.Index(i).Interface())
				}
			case reflect.Map:
				var on []string
				for _, k := range rv.MapKeys() {
					if ok, _ := template.IsTrue(plain(rv.MapIndex(k).Interface())); ok {
						on = append(on, strings.TrimSpace(fmt.Sprint(k.Interface())))
					}
				}
				sort.Strings(on)
				for _, c := range on {
					add(c)
				}
			default:
				add(fmt.Sprint(v))
			}
		}
	}
	add(v)
	s := strings.Join(classes, " ")
	if lead && s != "" {
		s = " " + s
	}
	return s
}

// urlAttrs are the attributes that hold a URL: a spread value there is
// checked as html/template checks one.
var urlAttrs = map[string]bool{
	"href": true, "src": true, "action": true, "formaction": true, "poster": true, "cite": true,
	"background": true, "longdesc": true, "xlink:href": true, "data": true, "manifest": true, "ping": true,
}

// lvSpread writes v-bind's attributes: a map of name to value (live.Attrs
// included), each by lvBind's rules, escaped. An event attribute is an
// error: bind events with @.
func lvSpread(v any) (template.HTMLAttr, error) {
	v = plain(v)
	if v == nil {
		return "", nil
	}
	rv := reflect.ValueOf(v)
	if rv.Kind() != reflect.Map || rv.Type().Key().Kind() != reflect.String {
		return "", fmt.Errorf("v-bind takes a map of attribute names to values, not %T", v)
	}
	keys := rv.MapKeys()
	names := make([]string, 0, len(keys))
	for _, k := range keys {
		names = append(names, k.String())
	}
	sort.Strings(names)
	var b strings.Builder
	for _, name := range names {
		if !attrName.MatchString(name) {
			return "", fmt.Errorf("v-bind: %q isn't an attribute name", name)
		}
		if strings.HasPrefix(strings.ToLower(name), "on") {
			return "", fmt.Errorf("v-bind: %s is an event: bind it with @%s", name, strings.TrimPrefix(strings.ToLower(name), "on"))
		}
		a := lvBind(name, rv.MapIndex(reflect.ValueOf(name).Convert(rv.Type().Key())).Interface())
		if a == nil {
			continue
		}
		if b.Len() > 0 {
			b.WriteByte(' ')
		}
		b.WriteString(name)
		if a.Bare {
			continue
		}
		text := a.Text
		if urlAttrs[strings.ToLower(name)] && !safeURL(text) {
			text = "#ZgotmplZ"
		}
		b.WriteString(`="` + html.EscapeString(text) + `"`)
	}
	return template.HTMLAttr(b.String()), nil
}

// safeURL says u is relative or http, https, mailto or tel, as
// html/template allows in a URL attribute.
func safeURL(u string) bool {
	u = strings.TrimSpace(u)
	i := strings.IndexAny(u, ":/?#")
	if i < 0 || u[i] != ':' {
		return true
	}
	switch strings.ToLower(u[:i]) {
	case "http", "https", "mailto", "tel":
		return true
	}
	return false
}
