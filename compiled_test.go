package live

import (
	"bytes"
	"errors"
	"fmt"
	"html/template"
	"iter"
	"maps"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

type both struct {
	Name   string
	N      int
	U      uint8
	F      float64
	Neg0   float64
	Cx     complex128
	Yes    bool
	Nil    *both
	Ptr    *both
	Rows   []bothRow
	Ptrs   []*bothRow
	Map    map[string]int
	ByInt  map[int]string
	Any    any
	NilAny any
	Strs   fmt.Stringer
	NilStr fmt.Stringer
	HTML   template.HTML
	Attr   template.HTMLAttr
	JS     template.JS
	URL    template.URL
	CSS    template.CSS
	At     time.Time
	Dur    time.Duration
	Mine   bothName
	Fn     func(int) int
	NilFn  func()
	Ch     chan int
	Seq    iter.Seq[int]
	Seq2   iter.Seq2[string, int]
	Arr    [3]int
	Bytes  []byte
	Err    error
	hidden int
	bothIn
}

type bothIn struct{ Deep string }
type bothName string
type bothRow struct {
	ID   int
	Name string
	Kids []string
}

func (n bothName) String() string                       { return "<" + string(n) + ">" }
func (r *bothRow) Label() string                        { return "label " + r.Name }
func (r bothRow) Plain() string                         { return "plain " + r.Name }
func (b *both) Add(n int, more ...int) int              { return b.N + n + len(more) }
func (b *both) Fails() (string, error)                  { return "partly", errors.New("it's <broken>") }
func (b *both) Panics() string                          { panic("oh 100%") }
func (b *both) Index() int                              { var s []int; return s[b.N] }
func (b *both) Say(s fmt.Stringer) string               { return s.String() }
func (b *both) Of(r bothRow) string                     { return r.Name }
func (b *both) OfPtr(r *bothRow) string                 { return r.Name }
func (b *both) Wide(a int8, f float32, s string) string { return fmt.Sprint(a, f, s) }
func (b *both) Self() *both                             { return b }
func (b *both) Value() reflect.Value                    { return reflect.ValueOf(b.N) }
func (b *both) Two() (int, int)                         { return 1, 2 }
func (b *both) Nothing()                                {}

func bothData() *both {
	ch := make(chan int, 3)
	ch <- 1
	ch <- 2
	close(ch)
	negative := 0.0
	return &both{
		Name: `a <b> & "c" 'd' + ` + "\x00 é \xff", N: 3, U: 7, F: 1e21, Neg0: -negative, Cx: 1i, Yes: true,
		Ptr: &both{Name: "inner", N: 9}, Rows: []bothRow{{1, "one", []string{"x", "y"}}, {2, "two", nil}, {3, "<3>", []string{"z"}}},
		Ptrs: []*bothRow{{4, "four", nil}, nil}, Map: map[string]int{"b": 2, "a": 1, "c": 3}, ByInt: map[int]string{10: "ten", 2: "two"},
		Any: bothRow{5, "five", nil}, Strs: bothName("s"), HTML: "<i>h</i>", Attr: `title="x"`, JS: `{"a":1}`, URL: "javascript:x", CSS: "color:red",
		At: time.Date(2027, 1, 2, 3, 4, 5, 0, time.UTC), Dur: time.Second, Mine: "me", Fn: func(n int) int { return n * 2 }, Ch: ch,
		Seq: slices.Values([]int{4, 5}), Seq2: func(y func(string, int) bool) { _ = y("k", 1) && y("l", 2) },
		Arr: [3]int{7, 8, 9}, Bytes: []byte("by"), Err: errors.New("e"), bothIn: bothIn{"deep"},
	}
}

// runBoth runs a template compiled and by text/template.
func runBoth(t *testing.T, src string, data func() any) (compiled, plain string, cerr, perr error, ready bool) {
	t.Helper()
	fns := template.FuncMap{
		"double": func(n int) int { return n * 2 }, "join": func(sep string, v ...string) string { return strings.Join(v, sep) },
		"anything": func(v any) string { return fmt.Sprintf("%T", v) }, "fail": func() (int, error) { return 0, errors.New("no") },
		"list": func(v ...any) []any { return v }, "value": func(v reflect.Value) string { return v.Kind().String() },
		"boom": func(any) (any, error) { var m map[string]int; m["x"] = 1; return nil, nil }, "nothing": func() any { return nil },
	}
	tt, err := template.New("page").Funcs(fns).Parse(src)
	if err != nil {
		t.Fatalf("%s: %v", src, err)
	}
	called := map[string]reflect.Value{}
	for n, f := range fns {
		called[n] = reflect.ValueOf(f)
	}
	if _, err := prepare(tt, false, nil, nil, called); err != nil {
		return "", "", err, err, true
	}
	known, _ := dispatched.Load(tt)
	set := known.(*compiledSet)
	var a, b bytes.Buffer
	cerr = set.execute(&a, "page", data())
	perr = set.interpret(&b, "page", data())
	return a.String(), b.String(), cerr, perr, set.program("page").ready()
}

// A compiled template writes, and fails, as text/template does.
func TestCompiledIsTextTemplate(t *testing.T) {
	skip := map[string]bool{} // those text/template is left to run
	for _, src := range []string{"{{$x := 1}}{{$x 2}}", "{{eq}}", "{{printf}}", "{{len}}", "{{index}}", "{{lt 1}}", "{{not 1 2}}",
		"{{html .Name .N}} {{urlquery .Name .N}}", `{{define "u"}}{{.}}{{end}}<a href="{{template "u" .Name}}">x</a>{{template "u" .Name}}`} {
		skip[src] = true
	}
	tests := []string{
		"text", "{{.}}", "{{.Name}}", "{{.N}} {{.U}} {{.F}} {{.Neg0}} {{.Cx}} {{.Yes}}", "{{.Nil}}", "{{.Nil.Name}}", "{{.Ptr.Name}}", "{{.Ptr.Ptr.Name}}", "{{.Ptr.Nil.Nil}}",
		"{{.Nope}}", "{{.Ptr.Nope}}", "{{.Nil.Nope}}", "{{.hidden}}", "{{.Deep}}", "{{.Any.Name}}", "{{.Any.Nope}}", "{{.NilAny}}", "{{.NilAny.X}}", "{{.Strs}}", "{{.NilStr}}", "{{.NilStr.String}}", "{{.Strs.String}}",
		"{{.HTML}}<a title=\"{{.HTML}}\">{{.Attr}}{{.JS}}{{.URL}}{{.CSS}}</a>", "{{.At}} {{.At.Year}} {{.Dur}} {{.Mine}} {{.Err}}", "{{.Arr}} {{.Bytes}} {{.Map}} {{.Rows}}",
		`<a href="{{.Name}}">x</a><a href="/x?a={{.Name}}&b={{.N}}">x</a><a href="{{.URL}}" title="{{.Name}}" class={{.Name}}>x</a>`,
		`<script>var a = {{.Rows}}, b = "{{.Name}}", c = {{.N}}, d = {{.JS}}, e = ` + "`{{.Name}}`" + `;</script><style>p{color:{{.CSS}};x:{{.Name}}}</style>`,
		`<textarea>{{.Name}}{{.HTML}}</textarea><!-- {{.Name}} --><img srcset="{{.Name}}"><p {{.Attr}} {{.Name}}="x">`, `<p title="{{.JS}} {{.Yes}} {{.Mine}} {{.At}} {{.F}}">`,
		"{{.Fn}}", "{{call .Fn 4}}", "{{.Fn 4}}", "{{call .NilFn}}", "{{call .Name}}", "{{call .Nil}}", `{{call .Fn "x"}}`, "{{call .Fn}}", "{{4 | call .Fn}}", "{{.Ch}}",
		"{{.Add 1}} {{.Add 1 2 3}} {{5 | .Add}} {{5 | .Add 1}}", "{{.Add}}", `{{.Add "x"}}`, "{{.Add 1.5}}", "{{.Add nil}}", "{{.Fails}}", "a{{.Fails}}b", "{{.Panics}}", "{{.Index}}", "{{.Two}}", "{{.Nothing}}", "{{.Value}}",
		"{{.Say .Strs}}", "{{.Say .Mine}}", "{{.Say .Name}}", "{{.Say nil}}", "{{.Of (index .Rows 0)}}", "{{.Of (index .Ptrs 0)}}", "{{.Of (index .Ptrs 1)}}", "{{.OfPtr (index .Rows 0)}}", "{{.OfPtr .Any}}", "{{.Of .NilAny}}",
		`{{.Wide 1 2 "x"}}`, `{{.Wide 1 2.5 "x"}}`, `{{.Wide 1 "y" "x"}}`, `{{.Wide .N 2 "x"}}`, "{{.Self.Self.N}}", "{{(.Self).N}} {{(.Self.Add 1)}} {{(index .Rows 1).Label}} {{(index .Rows 1).Plain}} {{.Any.Plain}}", "{{.Any.Label}}",
		"{{(index .Ptrs 1).Label}}", "{{(index .Ptrs 1).Plain}}", "{{(nothing).X}}",
		"{{if .N}}y{{else}}n{{end}}{{if .Nil}}y{{else}}n{{end}}{{if .Rows}}y{{end}}{{if .NilAny}}{{else}}n{{end}}{{if .Neg0}}y{{else}}n{{end}}{{if .At}}y{{end}}{{if .Cx}}y{{end}}{{if .Fn}}y{{end}}",
		"{{with .Ptr}}{{.Name}}{{$.N}}{{else}}n{{end}}{{with .Nil}}y{{else}}{{.N}}{{end}}{{with $x := .N}}{{$x}}{{.}}{{end}}", "{{with .Nil}}{{else with .Ptr}}{{.N}}{{end}}",
		"{{range .Rows}}{{.ID}}{{.Label}}{{.Plain}},{{end}}", "{{range $r := .Rows}}{{$r.Name}}{{end}}", "{{range $i, $r := .Rows}}{{$i}}{{$r.Name}}{{range $j, $k := .Kids}}{{$i}}{{$j}}{{$k}}{{else}}-{{end}}{{end}}",
		"{{range .Nil}}{{end}}", "{{range .N}}{{.}}{{end}}", "{{range $i := .N}}{{$i}}{{end}}", "{{range $i, $x := .N}}{{$i}}{{end}}", "{{range .Map}}{{.}}{{end}}{{range $k, $v := .ByInt}}{{$k}}{{$v}}{{end}}", "{{range .Name}}{{end}}",
		"{{range .Ch}}{{.}}{{else}}none{{end}}", "{{range $i, $x := .Ch}}{{$i}}{{$x}}{{end}}", "{{range .Seq}}{{.}}{{end}}", "{{range $i, $x := .Seq}}{{end}}", "{{range $x := .Seq2}}{{$x}}{{end}}{{range $k, $v := .Seq2}}{{$k}}{{$v}}{{end}}", "{{range .Arr}}{{.}}{{end}}", "{{range .NilAny}}{{else}}none{{end}}", "{{range .Fn}}{{end}}",
		"{{range .Rows}}{{if eq .ID 2}}{{continue}}{{end}}{{.ID}}{{end}}|{{range .Rows}}{{if eq .ID 2}}{{break}}{{end}}{{.ID}}{{end}}|{{range .Rows}}{{range .Kids}}{{break}}{{end}}{{.ID}}{{end}}",
		"{{$x := 1}}{{range .Rows}}{{$x = .ID}}{{end}}{{$x}}{{$y := 0}}{{range $x = .Arr}}{{end}}{{$x}}{{range $y, $x = .Arr}}{{end}}{{$y}}{{$x}}", "{{$x := 1}}{{if true}}{{$x := 2}}{{$x}}{{end}}{{$x}}{{with 5}}{{$x = .}}{{end}}{{$x}}",
		"{{eq .N 3}} {{eq .N 1 2 3}} {{eq .U .N}} {{eq .Name nil}} {{eq .Nil nil}} {{eq .NilAny nil}} {{ne .N 3}} {{eq .Strs .Mine}} {{eq .Any .Any}}", `{{eq .N "3"}}`, "{{eq .Rows .Rows}}", "{{eq .Rows nil}}", "{{eq .Any .Rows}}", "{{eq .Map .Ptr}}", "{{eq 1.5 .F}} {{eq .Yes true}} {{eq .Cx .Cx}}",
		"{{lt 1 2}} {{le 2 2}} {{gt .U 3}} {{ge .N .U}} {{lt .Name `b`}} {{lt 1.5 .F}}", "{{lt .Yes true}}", "{{lt .N .Name}}", "{{lt .Nil 1}}", "{{ge .Rows 1}}", "{{gt 1 nil}}",
		"{{and .N .Name}} {{and .Nil .Nope}} {{or .Nil .N}} {{or .N .Nope}} {{not .N}} {{not .Nil}} {{.N | and 1}} {{.N | or 0}} {{or 0 nil}}", "{{and 1 .Nope}}",
		"{{len .Rows}} {{len .Name}} {{len .Map}}", "{{len .N}}", "{{len .Nil}}", "{{len .NilAny}}",
		"{{index .Rows 0}} {{index .Map `a`}} {{index .Map `z`}} {{index .ByInt 2}} {{index .Arr 1}} {{index .Name 0}} {{(index .Rows 0).Kids}} {{index .Rows}}", "{{index .Rows 9}}", "{{index .Rows -1}}", "{{index .Rows 3}}", "{{index .Rows `x`}}", "{{index .Map 1}}", "{{index .N 1}}", "{{index .NilAny 1}}", "{{index .Nil 1}}", "{{index .Rows nil}}", "{{index .Rows .U}}", "{{index .ByInt .U}}",
		"{{slice .Name 2}} {{slice .Arr 1 2}} {{slice .Rows 1}} {{slice .Name}}", "{{slice .Name 2 1}}", "{{slice .Name 1 2 3}}", "{{slice .N 1}}", "{{slice .Rows 0 1 2}}", "{{slice .Rows 0 2 1}}", "{{slice .Rows 1 2 3 4}}", "{{slice .Name 99}}",
		"{{print .N .Name nil}} {{printf `%d-%s` .N .Name}} {{println .N}} {{html .Name}} {{js .Name}} {{urlquery .Name}} {{.Name | html}} {{.Name | printf `%q`}} {{printf `%v` nil}}", "{{printf .N}}", "{{print}}", "{{.Name 1}}",
		"{{double 4}} {{4 | double}} {{.N | double | double}} {{double .N}}", "{{double .U}}", "{{double `x`}}", "{{double}}", "{{double 1 2}}", "{{join `,` `a` .Name}} {{join `,`}} {{`z` | join `,` `a`}}", "{{join}}", "{{join 1}}", "{{anything 1}} {{anything 1.0}} {{anything 'a'}} {{anything 0x1F}} {{anything nil}} {{anything .Strs}} {{anything .NilAny}} {{anything true}} {{anything 1i}} {{anything .Nil}} {{anything 1e3}}",
		"{{fail}}", "{{boom 1}}", "{{value .N}} {{value 1}} {{value `x`}}", "{{value nil}}", "{{range list 1 `a` nil .N}}{{.}},{{end}}", "{{nothing}}", "{{print (nothing)}}", "{{9223372036854775807}}",
		`{{define "a"}}{{.}}{{$}}{{end}}{{template "a" .N}}{{template "a"}}{{range .Arr}}{{template "a" .}}{{end}}`, `{{define "a"}}{{.Nope}}{{end}}x{{template "a" .}}`, `{{define "r"}}{{if .}}{{len .}}{{template "r" (slice . 1)}}{{end}}{{end}}{{template "r" .Arr}}{{template "r" .Kids}}`,
		`{{define "r"}}{{if .}}{{len .}}{{template "r" (slice . 1)}}{{end}}{{end}}{{template "r" .Bytes}}`,
		"{{range .Rows}}{{.Nope}}{{end}}", "{{range $i, $r := .Rows}}{{index $.Arr $i}}{{$.Add $i}}{{end}}", "{{/* c */}}{{- 1 -}} x", "{{.Name | len | printf `%05d` | anything}}",
	}
	tests = append(tests, slices.Sorted(maps.Keys(skip))...)
	for _, src := range tests {
		got, want, gerr, werr, ready := runBoth(t, src, func() any { return bothData() })
		if got != want && !(strings.Contains(want, "0x") || strings.Contains(got, "0x")) {
			t.Errorf("%s\n got %q\nwant %q", src, got, want)
		}
		if fmt.Sprint(gerr) != fmt.Sprint(werr) {
			t.Errorf("%s\n got error %v\nwant error %v", src, gerr, werr)
		}
		if ready == skip[src] {
			t.Errorf("%s: compiled is %v", src, ready)
		}
		if fmt.Sprintf("%T", gerr) != fmt.Sprintf("%T", werr) {
			t.Errorf("%s: error %T, want %T", src, gerr, werr)
		}
	}
}
