package live

import (
	"fmt"
	"reflect"
	"strings"
	"sync"
)

// Option sets. A type with a Values method listing its values is an
// option set: a prop, field or argument of the type takes only those.
//
//	type InputType string
//
//	const (
//		Text  InputType = "text"
//		Email InputType = "email" // checked for an @ by the browser
//	)
//
//	func (InputType) Values() []InputType { return []InputType{Text, Email} }
//
// A template that passes another value fails when it loads, and the
// editor completes the values.

var optionSets sync.Map // reflect.Type -> []reflect.Value (nil: not a set)

// optionsOf is the values t lists, or nil when t isn't an option set:
// a method Values() []t on t's value.
func optionsOf(t reflect.Type) []reflect.Value {
	if v, ok := optionSets.Load(t); ok {
		return v.([]reflect.Value)
	}
	var out []reflect.Value
	if m, ok := t.MethodByName("Values"); ok && m.Type.NumIn() == 1 && m.Type.NumOut() == 1 &&
		m.Type.Out(0).Kind() == reflect.Slice && m.Type.Out(0).Elem() == t {
		list := m.Func.Call([]reflect.Value{reflect.Zero(t)})[0]
		out = make([]reflect.Value, list.Len())
		for i := range out {
			out[i] = list.Index(i)
		}
	}
	optionSets.Store(t, out)
	return out
}

// OptionNames are the values of the option set t as written in a
// template; nil when t isn't one.
func optionNames(t reflect.Type) []string {
	opts := optionsOf(t)
	if opts == nil {
		return nil
	}
	names := make([]string, len(opts))
	for i, o := range opts {
		names[i] = fmt.Sprint(o.Interface())
	}
	return names
}

// checkOption reports a value its option set doesn't list.
func checkOption(v reflect.Value) error {
	if !v.IsValid() {
		return nil
	}
	opts := optionsOf(v.Type())
	if opts == nil {
		return nil
	}
	for _, o := range opts {
		if o.Equal(v) {
			return nil
		}
	}
	names := optionNames(v.Type())
	got := fmt.Sprint(v.Interface())
	return fmt.Errorf("%q isn't %s: it is %s%s", got, article(v.Type().Name()), orList(names), didYouMean(got, names))
}

// orList joins names as "a, b or c".
func orList(names []string) string {
	switch len(names) {
	case 0:
		return "nothing"
	case 1:
		return names[0]
	}
	return strings.Join(names[:len(names)-1], ", ") + " or " + names[len(names)-1]
}

// article puts "a" or "an" before a type's name.
func article(name string) string {
	if name != "" && strings.ContainsRune("AEIOUaeiou", rune(name[0])) {
		return "an " + name
	}
	return "a " + name
}
