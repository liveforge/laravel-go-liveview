package live

import (
	"bytes"
	"cmp"
	"errors"
	"fmt"
	"html/template"
	"reflect"
	"slices"
	"strings"
	"sync"
	"text/template/parse"
)

// escapers are html/template's own functions, which it adds to a
// template's pipelines and gives no one: each is a template of one call of
// it, {{name .V}}, put in the place of one html/template has checked.
var escapers = sync.OnceValue(func() map[string]*template.Template {
	out := map[string]*template.Template{}
	for _, name := range []string{"_html_template_attrescaper", "_html_template_commentescaper", "_html_template_cssescaper",
		"_html_template_cssvaluefilter", "_html_template_htmlnamefilter", "_html_template_htmlescaper", "_html_template_jsregexpescaper",
		"_html_template_jsstrescaper", "_html_template_jstmpllitescaper", "_html_template_jsvalescaper", "_html_template_nospaceescaper",
		"_html_template_rcdataescaper", "_html_template_srcsetescaper", "_html_template_urlescaper", "_html_template_urlfilter",
		"_html_template_urlnormalizer", "_eval_args_"} {
		t := template.Must(template.New(name).Parse("{{.V}}"))
		var b bytes.Buffer
		if t.Execute(&b, escaped{}) != nil {
			continue
		}
		trees := map[string]*parse.Tree{}
		tree := parse.New(name)
		tree.Mode = parse.SkipFuncCheck
		if _, err := tree.Parse("{{"+name+" .V}}", "", "", trees); err != nil {
			continue
		}
		t.Tree.Root.Nodes = tree.Root.Nodes
		if t.Execute(&b, escaped{}) != nil {
			continue // this Go has none of that name
		}
		out[name] = t
	}
	return out
})

type escaped struct{ V any }

func (c *compiling) escaper(id *parse.IdentifierNode, node parse.Node, args []arg, piped bool) command {
	t := escapers()[id.Ident]
	return func(x *run, dot, final reflect.Value) reflect.Value {
		x.at = id
		if !piped {
			final = args[0].as(x, dot, anyType)
		}
		x.says(final)
		var b bytes.Buffer
		err := t.Execute(&b, escaped{anyOf(final)})
		return x.result(reflect.ValueOf(b.String()), errors.Unwrap(err), node, id.Ident)
	}
}

// builtin is one of text/template's own functions, which take values as
// they are.
func (c *compiling) builtin(id *parse.IdentifierNode, node parse.Node, nodes []parse.Node, piped bool) command {
	name := id.Ident
	n := len(nodes) + btoi(piped)
	args := c.args(nodes)
	if name == "and" || name == "or" {
		if n < 1 {
			panic(unknown{name + " of nothing"})
		}
		return func(x *run, dot, final reflect.Value) (v reflect.Value) {
			x.at = id
			for i := range args {
				v = args[i].raw(x, dot)
				if truth(v) == (name == "or") {
					return v
				}
			}
			if piped {
				return final
			}
			return v
		}
	}
	var fn func(in []reflect.Value) (reflect.Value, error)
	least, most := 1, 1
	switch name {
	case "not":
		fn = func(in []reflect.Value) (reflect.Value, error) { return reflect.ValueOf(!truth(in[0])), nil }
	case "len":
		fn = func(in []reflect.Value) (reflect.Value, error) { return length(in[0]) }
	case "index":
		fn, most = index, 1<<30
	case "slice":
		fn, most = slice, 1<<30
	case "eq":
		fn, most = func(in []reflect.Value) (reflect.Value, error) { return yes(same(in[0], in[1:])) }, 1<<30
	case "ne":
		fn, least, most = func(in []reflect.Value) (reflect.Value, error) {
			eq, err := same(in[0], in[1:])
			return yes(!eq, err)
		}, 2, 2
	case "lt":
		fn, least, most = func(in []reflect.Value) (reflect.Value, error) { return yes(less(in[0], in[1])) }, 2, 2
	case "ge":
		fn, least, most = func(in []reflect.Value) (reflect.Value, error) {
			lt, err := less(in[0], in[1])
			return yes(!lt && err == nil, err)
		}, 2, 2
	case "le":
		fn, least, most = func(in []reflect.Value) (reflect.Value, error) { return yes(lessOrSame(in[0], in[1])) }, 2, 2
	case "gt":
		fn, least, most = func(in []reflect.Value) (reflect.Value, error) {
			le, err := lessOrSame(in[0], in[1])
			return yes(!le && err == nil, err)
		}, 2, 2
	case "call":
		most = 1 << 30
		callee := ""
		if len(nodes) > 0 {
			callee = nodes[0].String()
		}
		fn = func(in []reflect.Value) (reflect.Value, error) {
			as := callee
			if as == "" {
				as = in[0].String()
			}
			return callValue(as, in[0], in[1:])
		}
	case "print", "println", "html", "js", "urlquery":
		of := map[string]func(...any) string{"print": fmt.Sprint, "println": fmt.Sprintln, "html": template.HTMLEscaper, "js": template.JSEscaper, "urlquery": template.URLQueryEscaper}[name]
		fn, least, most = func(in []reflect.Value) (reflect.Value, error) { return reflect.ValueOf(of(anys(in)...)), nil }, 0, 1<<30
	case "printf":
		if len(nodes) == 0 {
			panic(unknown{"printf without a format"})
		}
		most = 1 << 30
		fn = func(in []reflect.Value) (reflect.Value, error) {
			return reflect.ValueOf(fmt.Sprintf(in[0].String(), anys(in[1:])...)), nil
		}
	default:
		panic(unknown{"function " + name})
	}
	if n < least || n > most {
		panic(unknown{"arguments of " + name}) // an error text/template words
	}
	return func(x *run, dot, final reflect.Value) reflect.Value {
		x.at = id
		at := x.room(n)
		for i := range args {
			var v reflect.Value
			if i == 0 && name == "printf" {
				v = args[i].as(x, dot, stringType)
			} else {
				v = args[i].raw(x, dot)
			}
			x.args[at+i] = v
		}
		if piped {
			x.args[at+n-1] = final
		}
		in := x.args[at : at+n : at+n]
		if name == "call" {
			x.unsettled()
		}
		v, err := safely(func() (reflect.Value, error) { return fn(in) })
		x.drop(in)
		return x.result(v, err, node, name)
	}
}

func yes(b bool, err error) (reflect.Value, error) { return reflect.ValueOf(b), err }

func truth(v reflect.Value) bool {
	t, _ := isTrue(plainOf(v))
	return t
}

func length(v reflect.Value) (reflect.Value, error) {
	v, isNil := indirect(v)
	if isNil {
		return reflect.Value{}, errors.New("len of nil pointer")
	}
	switch v.Kind() {
	case reflect.Array, reflect.Chan, reflect.Map, reflect.Slice, reflect.String:
		return reflect.ValueOf(v.Len()), nil
	}
	return reflect.Value{}, fmt.Errorf("len of type %s", v.Type())
}

func indexOf(v reflect.Value, size int) (int, error) {
	var i int64
	switch {
	case !v.IsValid():
		return 0, errors.New("cannot index slice/array with nil")
	case v.CanInt():
		i = v.Int()
	case v.CanUint():
		i = int64(v.Uint())
	default:
		return 0, fmt.Errorf("cannot index slice/array with type %s", v.Type())
	}
	if i < 0 || int(i) < 0 || int(i) > size {
		return 0, fmt.Errorf("index out of range: %d", i)
	}
	return int(i), nil
}

func index(in []reflect.Value) (reflect.Value, error) {
	v := plainOf(in[0])
	if !v.IsValid() {
		return reflect.Value{}, errors.New("index of untyped nil")
	}
	for _, i := range in[1:] {
		i = plainOf(i)
		var isNil bool
		if v, isNil = indirect(v); isNil {
			return reflect.Value{}, errors.New("index of nil pointer")
		}
		switch v.Kind() {
		case reflect.Array, reflect.Slice, reflect.String:
			at, err := indexOf(i, v.Len())
			if err != nil {
				return reflect.Value{}, err
			}
			v = v.Index(at)
		case reflect.Map:
			key, err := given(i, v.Type().Key())
			if err != nil {
				return reflect.Value{}, err
			}
			if got := v.MapIndex(key); got.IsValid() {
				v = got
			} else {
				v = reflect.Zero(v.Type().Elem())
			}
		default:
			return reflect.Value{}, fmt.Errorf("can't index item of type %s", v.Type())
		}
	}
	return v, nil
}

// given is v as a typ, for index and call: an integer is made one of
// another size.
func given(v reflect.Value, typ reflect.Type) (reflect.Value, error) {
	if !v.IsValid() {
		if !canBeNil(typ) {
			return v, fmt.Errorf("value is nil; should be of type %s", typ)
		}
		v = reflect.Zero(typ)
	}
	if v.Type().AssignableTo(typ) {
		return v, nil
	}
	whole := func(k reflect.Kind) bool { return k >= reflect.Int && k <= reflect.Uintptr }
	if whole(v.Kind()) && whole(typ.Kind()) && v.Type().ConvertibleTo(typ) {
		return v.Convert(typ), nil
	}
	return v, fmt.Errorf("value has type %s; should be %s", v.Type(), typ)
}

func slice(in []reflect.Value) (reflect.Value, error) {
	none := reflect.Value{}
	v, at := plainOf(in[0]), in[1:]
	if !v.IsValid() {
		return none, errors.New("slice of untyped nil")
	}
	v, isNil := indirect(v)
	if isNil {
		return none, errors.New("slice of nil pointer")
	}
	if len(at) > 3 {
		return none, fmt.Errorf("too many slice indexes: %d", len(at))
	}
	size := 0
	switch v.Kind() {
	case reflect.String:
		if len(at) == 3 {
			return none, errors.New("cannot 3-index slice a string")
		}
		size = v.Len()
	case reflect.Array, reflect.Slice:
		size = v.Cap()
	default:
		return none, fmt.Errorf("can't slice item of type %s", v.Type())
	}
	idx := [3]int{0, v.Len()}
	for i, a := range at {
		n, err := indexOf(a, size)
		if err != nil {
			return none, err
		}
		idx[i] = n
	}
	if idx[0] > idx[1] {
		return none, fmt.Errorf("invalid slice index: %d > %d", idx[0], idx[1])
	}
	if len(at) < 3 {
		return v.Slice(idx[0], idx[1]), nil
	}
	if idx[1] > idx[2] {
		return none, fmt.Errorf("invalid slice index: %d > %d", idx[1], idx[2])
	}
	return v.Slice3(idx[0], idx[1], idx[2]), nil
}

func callValue(name string, fn reflect.Value, args []reflect.Value) (reflect.Value, error) {
	none := reflect.Value{}
	fn = plainOf(fn)
	if !fn.IsValid() {
		return none, errors.New("call of nil")
	}
	if fn.Kind() != reflect.Func {
		return none, fmt.Errorf("non-function %s of type %s", name, fn.Type())
	}
	sig := signatureOf(fn.Type())
	if sig.returns != "" {
		return none, fmt.Errorf(sig.returns, name)
	}
	if fixed := len(sig.in) - 1; sig.variadic && len(args) < fixed {
		return none, fmt.Errorf("wrong number of args for %s: got %d want at least %d", name, len(args), fixed)
	} else if !sig.variadic && len(args) != len(sig.in) {
		return none, fmt.Errorf("wrong number of args for %s: got %d want %d", name, len(args), len(sig.in))
	}
	in := make([]reflect.Value, len(args))
	for i, a := range args {
		v, err := given(plainOf(a), sig.in[min(i, len(sig.in)-1)])
		if err != nil {
			return none, fmt.Errorf("arg %d: %w", i, err)
		}
		in[i] = v
	}
	return results(fn.Call(in))
}

// class groups the kinds that compare with each other.
func class(v reflect.Value) reflect.Kind {
	switch {
	case !v.IsValid():
		return reflect.Invalid
	case v.Kind() == reflect.Bool || v.Kind() == reflect.String:
		return v.Kind()
	case v.CanInt():
		return reflect.Int
	case v.CanUint():
		return reflect.Uint
	case v.CanFloat():
		return reflect.Float64
	case v.CanComplex():
		return reflect.Complex128
	}
	return reflect.Invalid
}

func same(a reflect.Value, others []reflect.Value) (bool, error) {
	a = plainOf(a)
	if len(others) == 0 {
		return false, errors.New("missing argument for comparison")
	}
	ka := class(a)
	for _, b := range others {
		b = plainOf(b)
		kb := class(b)
		eq := false
		switch {
		case ka == reflect.Int && kb == reflect.Uint:
			eq = a.Int() >= 0 && uint64(a.Int()) == b.Uint()
		case ka == reflect.Uint && kb == reflect.Int:
			eq = b.Int() >= 0 && a.Uint() == uint64(b.Int())
		case ka != kb:
			if a.IsValid() && b.IsValid() {
				return false, fmt.Errorf("incompatible types for comparison: %v and %v", a.Type(), b.Type())
			}
		case ka == reflect.Bool:
			eq = a.Bool() == b.Bool()
		case ka == reflect.Int:
			eq = a.Int() == b.Int()
		case ka == reflect.Uint:
			eq = a.Uint() == b.Uint()
		case ka == reflect.Float64:
			eq = a.Float() == b.Float()
		case ka == reflect.Complex128:
			eq = a.Complex() == b.Complex()
		case ka == reflect.String:
			eq = a.String() == b.String()
		default:
			if a.Kind() != b.Kind() && a.IsValid() && b.IsValid() {
				return false, fmt.Errorf("non-comparable types %s: %v, %s: %v", a, a.Type(), b.Type(), b)
			}
			if nilValue(a) || nilValue(b) {
				eq = nilValue(a) == nilValue(b)
				break
			}
			if !b.Type().Comparable() {
				return false, fmt.Errorf("non-comparable type %s: %v", b, b.Type())
			}
			eq = a.Interface() == b.Interface()
		}
		if eq {
			return true, nil
		}
	}
	return false, nil
}

func nilValue(v reflect.Value) bool {
	switch v.Kind() {
	case reflect.Invalid:
		return true
	case reflect.Chan, reflect.Func, reflect.Interface, reflect.Map, reflect.Pointer, reflect.Slice:
		return v.IsNil()
	}
	return false
}

func less(a, b reflect.Value) (bool, error) {
	a, b = plainOf(a), plainOf(b)
	ka, kb := class(a), class(b)
	bad := errors.New("invalid type for comparison")
	switch {
	case ka == reflect.Invalid || kb == reflect.Invalid:
		return false, bad
	case ka == reflect.Int && kb == reflect.Uint:
		return a.Int() < 0 || uint64(a.Int()) < b.Uint(), nil
	case ka == reflect.Uint && kb == reflect.Int:
		return b.Int() >= 0 && a.Uint() < uint64(b.Int()), nil
	case ka != kb:
		return false, fmt.Errorf("incompatible types for comparison: %v and %v", a.Type(), b.Type())
	case ka == reflect.Int:
		return a.Int() < b.Int(), nil
	case ka == reflect.Uint:
		return a.Uint() < b.Uint(), nil
	case ka == reflect.Float64:
		return a.Float() < b.Float(), nil
	case ka == reflect.String:
		return a.String() < b.String(), nil
	}
	return false, bad
}

func lessOrSame(a, b reflect.Value) (bool, error) {
	if lt, err := less(a, b); lt || err != nil {
		return lt, err
	}
	return same(a, []reflect.Value{b})
}

// sortedMap is a map's keys and values in the order templates draw them.
func sortedMap(m reflect.Value) [][2]reflect.Value {
	out := make([][2]reflect.Value, 0, m.Len())
	for it := m.MapRange(); it.Next(); {
		out = append(out, [2]reflect.Value{it.Key(), it.Value()})
	}
	slices.SortStableFunc(out, func(a, b [2]reflect.Value) int { return order(a[0], b[0]) })
	return out
}

func order(a, b reflect.Value) int {
	if a.Type() != b.Type() {
		return -1
	}
	switch a.Kind() {
	case reflect.String:
		return strings.Compare(a.String(), b.String())
	case reflect.Bool:
		return btoi(a.Bool()) - btoi(b.Bool())
	case reflect.Complex64, reflect.Complex128:
		x, y := a.Complex(), b.Complex()
		return cmp.Or(cmp.Compare(real(x), real(y)), cmp.Compare(imag(x), imag(y)))
	case reflect.Pointer, reflect.UnsafePointer, reflect.Chan:
		return cmp.Compare(a.Pointer(), b.Pointer())
	case reflect.Struct:
		for i := range a.NumField() {
			if c := order(a.Field(i), b.Field(i)); c != 0 {
				return c
			}
		}
		return 0
	case reflect.Array:
		for i := range a.Len() {
			if c := order(a.Index(i), b.Index(i)); c != 0 {
				return c
			}
		}
		return 0
	case reflect.Interface:
		if a.IsNil() || b.IsNil() {
			return btoi(b.IsNil()) - btoi(a.IsNil())
		}
		if c := order(reflect.ValueOf(a.Elem().Type()), reflect.ValueOf(b.Elem().Type())); c != 0 {
			return c
		}
		return order(a.Elem(), b.Elem())
	}
	switch {
	case a.CanInt():
		return cmp.Compare(a.Int(), b.Int())
	case a.CanUint():
		return cmp.Compare(a.Uint(), b.Uint())
	}
	return cmp.Compare(a.Float(), b.Float())
}
