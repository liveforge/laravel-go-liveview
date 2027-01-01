package live

import (
	"fmt"
	"html/template"
	"reflect"
	"regexp"
	"strings"
)

// Slot is a slot that takes a value: content the caller writes once and
// the component renders for each item it has, as a table's cells:
//
//	type Table struct {
//		live.Component
//		Rows []Order
//		Cols []Col
//	}
//
//	type Col struct {
//		Label string
//		Cell  live.Slot[Order]
//	}
//
//	<!-- table.html -->
//	{{range $row := .Rows}}<tr>{{range $.Cols}}<td>{{.Cell.Render $row}}</td>{{end}}</tr>{{end}}
//
//	<!-- the caller -->
//	<Table :rows="Orders">
//	  <slot:col label="ID" v-slot="o">{{ o.ID }}</slot:col>
//	  <slot:col label="Total" v-slot="o">{{ o.Total }}</slot:col>
//	</Table>
//
// A Slot[T] field is a slot of its own name (<slot:cell>); a slice of
// structs holding one is a repeated slot, named for the field in the
// singular (Cols is <slot:col>), whose other fields take the slot tag's
// attributes. v-slot names the value in the content ($it when left
// out); the rest of the caller's data reads as in any slot. T's fields
// tagged live:"name" are props the content takes by name, as Vue's
// scoped slots: v-slot="{ row, index }" (scopedslot.go).
type Slot[T any] struct {
	fn func(v any) (template.HTML, error)
}

// Render renders the slot's content with v.
func (s Slot[T]) Render(v T) (template.HTML, error) {
	if s.fn == nil {
		return "", nil
	}
	return s.fn(v)
}

// Given reports whether the caller wrote the slot.
func (s Slot[T]) Given() bool { return s.fn != nil }

func (s *Slot[T]) setSlot(fn func(any) (template.HTML, error)) { s.fn = fn }
func (Slot[T]) slotValue() reflect.Type                        { return reflect.TypeFor[T]() }

type valueSlot interface {
	setSlot(fn func(any) (template.HTML, error))
	slotValue() reflect.Type
}

var valueSlotT = reflect.TypeFor[valueSlot]()

func isValueSlot(t reflect.Type) bool { return reflect.PointerTo(t).Implements(valueSlotT) }

// argSlot is a component's Slot[T] field, alone or in a slice's rows.
type argSlot struct {
	index    int            // the field
	repeated bool           // a slice of rows
	slot     int            // repeated: the Slot field in a row
	attrs    map[string]int // repeated: the row's other fields, by attribute name
	order    []string
	elem     reflect.Type // T
	props    []slotProp   // what its content may name in v-slot
}

// slotProp is a value a slot passes its content, which the caller takes
// by name with v-slot="{ row, index }", as Vue's <slot :row :index>: a
// field of T tagged live:"row", or, for a T without such fields, T
// itself, named by the Slot field's own live tag.
type slotProp struct {
	name  string
	field string       // T's field; "" for T itself
	typ   reflect.Type // its type
	// of names the component's prop whose elements it is (of:"Rows"):
	// its type is then that of what the caller passes as :rows.
	of string
}

// slotPropsOf are the props of a slot whose value is elem, the Slot
// field's live tag being tag.
func slotPropsOf(elem reflect.Type, tag string) []slotProp {
	var out []slotProp
	if elem.Kind() == reflect.Struct {
		for i := 0; i < elem.NumField(); i++ {
			f := elem.Field(i)
			name, _, _ := strings.Cut(f.Tag.Get("live"), ",")
			if f.IsExported() && name != "" && name != "-" {
				out = append(out, slotProp{name: name, field: f.Name, typ: f.Type, of: f.Tag.Get("of")})
			}
		}
	}
	if name, _, _ := strings.Cut(tag, ","); len(out) == 0 && name != "" && name != "-" {
		out = append(out, slotProp{name: name, typ: elem})
	}
	return out
}

func (as *argSlot) prop(name string) *slotProp {
	for i := range as.props {
		if as.props[i].name == name {
			return &as.props[i]
		}
	}
	return nil
}

// describeSlot reports the slot a field is, if any.
func describeSlot(f reflect.StructField) (string, *argSlot) {
	if isValueSlot(f.Type) {
		elem := reflect.Zero(f.Type).Interface().(interface{ slotValue() reflect.Type }).slotValue()
		return kebab(f.Name), &argSlot{index: f.Index[0], elem: elem, props: slotPropsOf(elem, f.Tag.Get("live"))}
	}
	if f.Type.Kind() != reflect.Slice || f.Type.Elem().Kind() != reflect.Struct {
		return "", nil
	}
	row := f.Type.Elem()
	as := &argSlot{index: f.Index[0], repeated: true, slot: -1, attrs: map[string]int{}}
	for j := 0; j < row.NumField(); j++ {
		rf := row.Field(j)
		if !rf.IsExported() {
			continue
		}
		if isValueSlot(rf.Type) {
			if as.slot >= 0 {
				return "", nil // two slots in a row: not a slot's rows
			}
			as.slot = j
			as.elem = reflect.Zero(rf.Type).Interface().(interface{ slotValue() reflect.Type }).slotValue()
			as.props = slotPropsOf(as.elem, rf.Tag.Get("live"))
			continue
		}
		name := kebab(rf.Name)
		as.attrs[name] = j
		as.order = append(as.order, name)
	}
	if as.slot < 0 {
		return "", nil
	}
	return singular(kebab(f.Name)), as
}

// singular is a slice field's slot name: cols is col, entries entry.
func singular(name string) string {
	switch {
	case strings.HasSuffix(name, "ies"):
		return strings.TrimSuffix(name, "ies") + "y"
	case strings.HasSuffix(name, "s") && !strings.HasSuffix(name, "ss"):
		return strings.TrimSuffix(name, "s")
	}
	return name
}

// slotEntry is one <slot:name> tag of a slot that takes a value: its
// content's template and its attributes' values.
type slotEntry struct {
	tmpl  string
	attrs []any          // name, value pairs
	vars  map[string]any // a :for's variables, which its content reads
}

// lvSlotEntry is one entry: "$var:name" pairs among kv are the
// variables of the :for that made it (<slot:col :for="_, c := range Cols">).
func lvSlotEntry(tmpl string, kv ...any) slotEntry {
	e := slotEntry{tmpl: tmpl}
	for i := 0; i+1 < len(kv); i += 2 {
		if k, _ := kv[i].(string); strings.HasPrefix(k, "$var:") {
			if e.vars == nil {
				e.vars = map[string]any{}
			}
			e.vars[strings.TrimPrefix(k, "$var:")] = kv[i+1]
			continue
		}
		e.attrs = append(e.attrs, kv[i], kv[i+1])
	}
	return e
}

// lvSlotList and lvSlotAppend gather a slot tag's :for entries, before
// the component call that takes them ("$aslots:name").
func lvSlotList() []slotEntry { return nil }

func lvSlotAppend(l []slotEntry, e slotEntry) []slotEntry { return append(l, e) }

// setArgSlot gives a component's field the slot an entry describes; it
// renders the entry's template later, with the caller's data and a
// value, whenever the component's template calls Render.
func (s *templateSet) setArgSlot(sv reflect.Value, as *argSlot, e slotEntry, r *renderPass, root, dot any, live bool) error {
	if e.vars != nil {
		// The entry's own variables, beside the ones the call passed.
		sc := slotScope{dot: dot, vars: map[string]any{}}
		if base, ok := dot.(slotScope); ok {
			sc.dot = base.dot
			for k, v := range base.vars {
				sc.vars[k] = v
			}
		}
		for k, v := range e.vars {
			sc.vars[k] = v
		}
		dot = sc
	}
	plain := func(v any) (string, error) {
		r.dots = append(r.dots, dot)
		r.slotArgs = append(r.slotArgs, v)
		r.slotLive = append(r.slotLive, live)
		html, err := draw(s.t, e.tmpl, root)
		r.dots = r.dots[:len(r.dots)-1]
		r.slotArgs = r.slotArgs[:len(r.slotArgs)-1]
		r.slotLive = r.slotLive[:len(r.slotLive)-1]
		return html, err
	}
	var key reuseKey
	known, ok := false, false
	fn := func(v any) (template.HTML, error) {
		if _, told := s.slotReads[e.tmpl]; told && s.reuses(r, e.tmpl) {
			if !known {
				key, ok = s.slotKey(r, e, root, dot, live)
				known = true
			}
			if k, hashed := key.with(v); ok && hashed {
				html, _, err := s.reusing(r, root, k, e.tmpl, true, func() (string, error) { return plain(v) })
				return template.HTML(html), err
			}
		}
		html, err := plain(v)
		return template.HTML(html), err
	}
	f := sv.Field(as.index)
	if !as.repeated {
		f.Addr().Interface().(valueSlot).setSlot(fn)
		return nil
	}
	row := reflect.New(f.Type().Elem()).Elem()
	row.Field(as.slot).Addr().Interface().(valueSlot).setSlot(fn)
	for i := 0; i+1 < len(e.attrs); i += 2 {
		name := e.attrs[i].(string)
		rf := row.Field(as.attrs[name])
		val := e.attrs[i+1]
		if val == nil {
			continue
		}
		rv := reflect.ValueOf(val)
		if rv.Type().AssignableTo(rf.Type()) {
			rf.Set(rv)
			continue
		}
		cv, err := convert(rf.Type(), val)
		if err != nil {
			return fmt.Errorf("live: <slot:%s %s>: %v", singular(kebab(sv.Type().Field(as.index).Name)), name, err)
		}
		rf.Set(cv)
	}
	f.Set(reflect.Append(f, row))
	return nil
}

// checkSlotReads checks the fields a slot's content reads from its
// value ($o.Totl) against T, at load time.
func checkSlotReads(t reflect.Type, name, body string) error {
	base := t
	for base.Kind() == reflect.Pointer {
		base = base.Elem()
	}
	if base.Kind() != reflect.Struct {
		return nil
	}
	re := regexp.MustCompile(regexp.QuoteMeta(name) + `\.([A-Za-z_]\w*)`)
	for _, m := range re.FindAllStringSubmatch(body, -1) {
		field := m[1]
		if _, ok := base.FieldByName(field); ok {
			continue
		}
		if _, ok := reflect.PointerTo(base).MethodByName(field); ok {
			continue
		}
		var names []string
		for i := 0; i < base.NumField(); i++ {
			if base.Field(i).IsExported() {
				names = append(names, base.Field(i).Name)
			}
		}
		return fmt.Errorf("%s.%s: %s has no field or method %s%s", name, field, base.Name(), field, didYouMean(field, names))
	}
	return nil
}
