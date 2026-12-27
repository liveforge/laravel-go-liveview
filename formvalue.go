package live

import (
	"context"
	"fmt"
	"reflect"
	"regexp"
	"strings"
)

// What a form's inputs show. An input shows what its template says, and
// nothing by itself:
//
//	<Input name="name" value="{{old "name" .Name}}" />  as in any Laravel form
//	<Input name="name" :value="Name" />                 the field
//	<Input v-model="Name" />                            both: its name, and the field
//
// v-model names a field of the component whose form it is in. It gives the
// input that field's name, and shows what was typed when the last submit
// failed, else the field.

// modelInput writes an input's v-model: its name when it gives none, and
// what it shows. f is the field; raw is the tag as the source has it, at
// from.
func modelInput(in *componentType, tag *tagToken, raw string, from int, f reflect.StructField, fail func(string, ...any) error) (string, error) {
	kept := tag.attrs[:0:0]
	at := 0
	var out strings.Builder
	for _, a := range tag.attrs {
		if a.name == "v-model" {
			i := a.at - from
			end := i
			for end > 0 && isSpace(raw[end-1]) {
				end--
			}
			out.WriteString(raw[:end])
			at = a.to - from
			continue
		}
		kept = append(kept, a)
	}
	raw = out.String() + raw[at:]
	bare := &tagToken{name: tag.name, attrs: kept}
	add := ""
	name := attrOf(bare, "name")
	if name == "" {
		name = fieldInputName(f)
		add = ` name="` + name + `"`
	}
	typ := attrOf(bare, "type")
	arg := "$ `" + name + "` $." + f.Name
	switch {
	case has(bare, "value") && typ != "checkbox" && typ != "radio":
		return "", fail("v-model=%q shows %s already: drop its value", f.Name, f.Name)
	case has(bare, "checked"):
		return "", fail("v-model=%q ticks the box already: drop its checked", f.Name)
	case typ == "file":
		return "", fail("v-model=%q: a file input shows no value; use bind:file", f.Name)
	case typ == "password": // never written back
	case in != nil:
		value, hasValue := in.props["value"]
		checked, hasChecked := in.props["checked"]
		switch {
		case hasChecked && checked.typ.Kind() == reflect.Bool && f.Type.Kind() == reflect.Bool:
			add += ` :checked="lvModelOn ` + arg + `"`
		case hasValue && value.typ.Kind() == reflect.String:
			show := "lvModel "
			if _, list := in.props["options"]; list && (f.Type.Kind() >= reflect.Int && f.Type.Kind() <= reflect.Uint64) {
				show = "lvModelPick " // an id: 0 is none chosen
			}
			add += ` :value="` + show + arg + `"`
		case hasValue && (f.Type.AssignableTo(value.typ) || value.typ.Kind() == reflect.Interface):
			add += ` :value="$.` + f.Name + `"`
		default:
			return "", fail("v-model=%q: <%s> can't show %s, a %s", f.Name, in.typ.Name(), f.Name, f.Type)
		}
	case tag.name == "select":
		return "", fail("v-model=%q on a <select>: mark its options with selected, as in {{if selected %q \"a\" .%s}} selected{{end}}, or use <Combobox>", f.Name, name, f.Name)
	case tag.name == "textarea": // its content: see formOf
	case typ == "radio" || typ == "checkbox" && f.Type.Kind() != reflect.Bool:
		value := attrOf(bare, "value")
		if value == "" || strings.Contains(value, "{{") {
			return "", fail("v-model=%q: give the %s its value as text, or tick it with {{if checked %q …}} checked{{end}}", f.Name, typ, name)
		}
		add += " {{if lvModelIs " + arg + " `" + value + "`}}checked{{end}}"
	case typ == "checkbox":
		add += ` {{if lvModelOn ` + arg + `}}checked{{end}}`
	default:
		add += ` value="{{lvModel ` + arg + `}}"`
	}
	cut := 1 + len(tag.name)
	return raw[:cut] + add + raw[cut:], nil
}

// fieldInputName is the name an input gets from its field: its json name,
// else its own as region_id is of RegionID.
func fieldInputName(f reflect.StructField) string {
	name := ruleName(f)
	if name == f.Name {
		name = strings.ReplaceAll(kebab(f.Name), "-", "_")
	}
	if k := f.Type.Kind(); (k == reflect.Slice || k == reflect.Array) && f.Type.Elem().Kind() != reflect.Uint8 {
		name += "[]"
	}
	return name
}

// shownField is the field an input's value is, and nothing else, "" when
// it is worked out: the browser fills the input from it in a form it draws
// before the server does (ahead.go).
var shownField = regexp.MustCompile("^(?:\\{\\{-?\\s*)?\\(*(?:old\\s+[\"`'][^\"`']+[\"`']\\s+)?\\(*\\$?\\.?([A-Z]\\w*)\\)*\\s*(?:-?\\}\\})?$")

func shows(tag *tagToken) string {
	for _, a := range tag.attrs {
		switch a.name {
		case "value", ":value", ":checked":
			if a.name == "value" && !strings.HasPrefix(strings.TrimSpace(a.value), "{{") {
				continue
			}
			if m := shownField.FindStringSubmatch(strings.TrimSpace(a.value)); m != nil {
				return m[1]
			}
		}
	}
	return ""
}

// typedIn is what the last submit of target's form sent, when it failed;
// s.mu is held.
func (s *Session) typedIn(target any) map[string]any {
	if s == nil {
		return nil
	}
	if f := s.errs[s.lastForm]; f != nil && f.target == target {
		return f.input
	}
	for _, f := range s.errs {
		if f.target == target {
			return f.input
		}
	}
	return nil
}

// OldInput is what the user typed in field when the last submit of a live
// form failed, as a framework's old gives a form it redirected back to;
// false when none failed, or it didn't send the field. A password is
// never kept.
func OldInput(ctx context.Context, field string) (any, bool) {
	s, _ := ctx.Value(sessionKey{}).(*Session)
	if s == nil {
		return nil, false
	}
	f := s.errs[s.lastForm]
	if f == nil {
		for _, other := range s.errs {
			f = other
		}
	}
	if f == nil {
		return nil, false
	}
	return inputAt(f.input, field)
}

// inputAt reads a field, or one inside it by dots (address.city).
func inputAt(input map[string]any, field string) (any, bool) {
	head, rest, nested := strings.Cut(strings.TrimSuffix(field, "[]"), ".")
	v, ok := lookup(input, head)
	if !ok {
		v, ok = lookup(input, head+"[]")
	}
	if !ok || !nested {
		return v, ok
	}
	switch in := v.(type) {
	case map[string]any:
		return inputAt(in, rest)
	case []any:
		i, more, deeper := strings.Cut(rest, ".")
		n := 0
		if _, err := fmt.Sscan(i, &n); err != nil || n < 0 || n >= len(in) {
			return nil, false
		}
		if !deeper {
			return in[n], true
		}
		if m, ok := in[n].(map[string]any); ok {
			return inputAt(m, more)
		}
	}
	return nil, false
}

// typed is a failed submit's fields as they are kept: without passwords,
// at any depth, those of secret among them.
func typed(args map[string]any, secret map[string]bool) map[string]any {
	var clean func(v any) any
	clean = func(v any) any {
		switch v := v.(type) {
		case map[string]any:
			out := make(map[string]any, len(v))
			for k, x := range v {
				switch {
				case strings.HasPrefix(k, "$") || k == "_token" || secret[strings.TrimSuffix(k, "[]")]:
				case k == "password" || k == "password_confirmation" || k == "current_password":
				default:
					out[k] = clean(x)
				}
			}
			return out
		case []any:
			out := make([]any, len(v))
			for i, x := range v {
				out[i] = clean(x)
			}
			return out
		}
		return v
	}
	return clean(expandKeys(args)).(map[string]any)
}

// keepInput keeps what a form that failed sent; s.mu is held.
func (s *Session) keepInput(handler string, target any, args map[string]any) {
	f := s.errs[handler]
	if f == nil {
		return
	}
	var secret map[string]bool
	if en := s.entryOf(target); en != nil {
		secret = en.ct.secret
	}
	f.target, f.input = target, typed(args, secret)
}

// forgetInput drops what target's form sent: it is another record's now.
func (s *Session) forgetInput(target any) {
	if s == nil {
		return
	}
	for _, f := range s.errs {
		if f.target == target {
			f.input = nil
		}
	}
}

// typedFor is what root's form sent last, when it failed.
func typedFor(root any) (map[string]any, error) {
	f, err := frameOf(root)
	if err != nil {
		return nil, err
	}
	return f.r.s.typedIn(f.owner), nil
}

// lvModel is what an input with v-model shows.
func lvModel(root any, name string, field any) (string, error) {
	in, err := typedFor(root)
	if err != nil {
		return "", err
	}
	if v, ok := inputAt(in, name); ok {
		return formValue(v), nil
	}
	return formValue(field), nil
}

// lvModelPick is lvModel for a list of choices by id.
func lvModelPick(root any, name string, field any) (string, error) {
	v, err := lvModel(root, name, field)
	if v == "0" {
		v = ""
	}
	return v, err
}

// lvModelOn is whether a box of a bool field is ticked. The browser sends
// nothing for one that isn't.
func lvModelOn(root any, name string, field bool) (bool, error) {
	in, err := typedFor(root)
	if err != nil || in == nil {
		return field, err
	}
	v, ok := inputAt(in, name)
	if !ok {
		return false, nil
	}
	on, err := convert(reflect.TypeFor[bool](), v)
	return err != nil || on.Bool(), nil
}

// lvModelIs is whether a radio button or one box of several is ticked:
// its value is the field's, or one of them.
func lvModelIs(root any, name string, field any, value string) (bool, error) {
	in, err := typedFor(root)
	if err != nil {
		return false, err
	}
	if in != nil {
		field, _ = inputAt(in, name)
	}
	rv := reflect.ValueOf(field)
	if rv.IsValid() && rv.Kind() == reflect.Slice && rv.Type().Elem().Kind() != reflect.Uint8 {
		for i := range rv.Len() {
			if formValue(rv.Index(i).Interface()) == value {
				return true, nil
			}
		}
		return false, nil
	}
	return formValue(field) == value, nil
}
