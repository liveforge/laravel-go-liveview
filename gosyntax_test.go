package live

import (
	"context"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"testing/fstest"
)

type gsRow struct {
	ID    int
	Name  string
	Price float64
	Tags  []string
}

func (r gsRow) Label(prefix string) string { return prefix + r.Name }

type gsPage struct {
	Title  string
	Mode   string
	Rows   []gsRow
	Scores map[string]int
	Note   *string
	N      int
	Open   State[bool]
}

func (p *gsPage) Template() string { return "gs" }
func (p *gsPage) Double(n int) int { return 2 * n }
func (p *gsPage) Bump(context.Context) error {
	p.N++
	p.Rows[0].Name = "uno"
	p.Open.Set(!p.Open.Get())
	return nil
}
func (p *gsPage) Pick(_ context.Context, id int) error {
	p.Mode = "picked"
	p.N = id
	return nil
}

type GsCard struct {
	Component
	Title    string
	Count    int
	Children Node
	Footer   Node
}

var _ = Register[GsCard]()

func TestTranslateGo(t *testing.T) {
	root := reflect.TypeOf(gsPage{})
	funcs := map[string]bool{"route": true, "printf": true, "len": true, "icon": true}
	for _, c := range []struct{ in, want string }{
		// The template language is left as it is.
		{`{{.Title}}{{ .Title }}{{icon "x" ""}}{{eq .A 1}}{{len .Rows}}{{$x := 1}}{{$x}}{{/* a }} */}}`, `{{.Title}}{{ .Title }}{{icon "x" ""}}{{eq .A 1}}{{len .Rows}}{{$x := 1}}{{$x}}{{/* a }} */}}`},
		{`<a :href=".URL" :x='options "a"' @click="Act(.ID, $x, 'js')">`, `<a :href=".URL" :x='options "a"' @click="Act(.ID, $x, 'js')">`},
		// Bare names are the data's; lowercase ones are functions.
		{`{{ Title }}`, `{{$.Title}}`},
		{`{{- Title -}}`, `{{- $.Title -}}`},
		{`{{ Mode == "add" && N > 1 || !Open }}`, `{{or (and (eq $.Mode "add") (gt $.N 1)) (not $.Open)}}`},
		{`{{ a && b && c }}`, `{{and (a) (b) (c)}}`},
		{`{{ route("posts.show", "post", N) }}`, `{{route "posts.show" "post" $.N}}`},
		// Function calls, as Go writes them.
		{`{{ icon("view", "size-4") }}{{ printf("%d/%s", N, Title) }}{{ user() }}{{ user().Name }}`, `{{icon "view" "size-4"}}{{printf "%d/%s" $.N $.Title}}{{user}}{{(user).Name}}`},
		{`{{ printf("%s", route("a", "id", Double(len(Rows)))) }}`, `{{printf "%s" (route "a" "id" ($.Double (len $.Rows)))}}`},
		{`{{ for _, r := range Rows }}{{ r.Label(printf("%d:", r.ID)) }}{{ end }}`, `{{range $r := $.Rows}}{{$r.Label (printf "%d:" $r.ID)}}{{ end }}`},
		{`{{ Double(2) }}`, `{{$.Double 2}}`},
		{`{{ Double(N + 1) * 2 }}`, `{{lvMul ($.Double (lvAdd $.N 1)) 2}}`},
		{`{{ -N }}{{ Title + "!" }}{{ N % 3 }}`, `{{lvNeg $.N}}{{lvAdd $.Title "!"}}{{lvMod $.N 3}}`},
		{`{{ Scores["a"] }}{{ Rows[0].Name }}{{ Title[1:3] }}{{ len(Rows) }}`, `{{index $.Scores "a"}}{{(index $.Rows 0).Name}}{{slice $.Title 1 3}}{{len $.Rows}}`},
		{`{{ Title | printf("%q") }}`, `{{$.Title | printf "%q"}}`},
		{`{{ Note != nil ? *Note : "none" }}`, `{{if ne $.Note nil}}{{$.Note}}{{else}}{{"none"}}{{end}}`},
		{`<b :x='N > 1 ? "big" : "small"'>`, `<b :x='lvIf (gt $.N 1) "big" "small"'>`},
		// Statements.
		{`{{ if Mode == "add" }}a{{ else if Open }}b{{ else }}c{{ end }}`, `{{if eq $.Mode "add"}}a{{else if $.Open}}b{{ else }}c{{ end }}`},
		{`{{ for _, r := range Rows }}{{ r.Name }}{{ r.Label(Title) }}{{ end }}`, `{{range $r := $.Rows}}{{$r.Name}}{{$r.Label $.Title}}{{ end }}`},
		{`{{ for i := range Rows }}{{ i }}{{ end }}{{ for i := range 3 }}{{ i }}{{ end }}`, `{{range $i, $_ := $.Rows}}{{$i}}{{ end }}{{range $i := 3}}{{$i}}{{ end }}`},
		{`{{ for k, v := range Scores }}{{ k }}{{ v }}{{ end }}{{ for range Rows }}x{{ end }}`, `{{range $k, $v := $.Scores}}{{$k}}{{$v}}{{ end }}{{range $.Rows}}x{{ end }}`},
		{`{{ for _, r := range Rows }}<i @click="Pick(r.ID)" :n="r.Name">{{ end }}`, `{{range $r := $.Rows}}<i @click="Pick($r.ID)" :n="$r.Name">{{ end }}`},
		{`{{ with n := Note }}{{ n }}{{ end }}{{ x := N }}{{ x = x + 1 }}{{ x }}`, `{{with $n := $.Note}}{{$n}}{{ end }}{{$x := $.N}}{{$x = lvAdd $x 1}}{{$x}}`},
		// A variable the template language declared is read by name too.
		{`{{range $i, $r := .Rows}}{{ r.Name }}{{end}}`, `{{range $i, $r := .Rows}}{{$r.Name}}{{end}}`},
		// An action's quotes don't end the attribute it is in.
		{`<b class="{{ N > 1 ? "big" : "small" }}" :t="Title">{{ Mode }}`, `<b class="{{if gt $.N 1}}{{"big"}}{{else}}{{"small"}}{{end}}" :t="$.Title">{{$.Mode}}`},
		// A slot's as= names a variable for its content, with or without $.
		{`<T><slot:col as="o">{{ o.Name }}{{ o.Label(Title) }}</slot:col><slot:col as="$p">{{ p.Name }}</slot:col><slot:x>{{ Title }}</slot:x><x-slot:col as="r">{{ r.Name }}</x-slot:col></T>{{ Mode }}`, `<T><slot:col as="$o">{{$o.Name}}{{$o.Label $.Title}}</slot:col><slot:col as="$p">{{$p.Name}}</slot:col><slot:x>{{$.Title}}</slot:x><x-slot:col as="$r">{{$r.Name}}</x-slot:col></T>{{$.Mode}}`},
		// Scripts and styles are text.
		{`<script>if (a<b) { x = ":y" }</script><p :t="Title">`, `<script>if (a<b) { x = ":y" }</script><p :t="$.Title">`},
	} {
		got, err := translateGo("t.html", c.in, root, funcs, true)
		if err != nil {
			t.Errorf("%s: %v", c.in, err)
			continue
		}
		if got != c.want {
			t.Errorf("%s\n got %s\nwant %s", c.in, got, c.want)
		}
	}
	for in, want := range map[string]string{
		"<p>\n{{ func() {} }}":    "t.html:2: {{func() {}}}: a function literal isn't supported in a template",
		"{{ x = 1 }}":             "t.html:1: {{x = 1}}: x isn't a variable declared with :=",
		"{{ for i := 0; i < 3 }}": "t.html:1: {{for i := 0; i < 3}}: a template loop is for k, v := range x",
		"{{ Title | Mode }}":      "Mode isn't a template function",
	} {
		_, err := translateGo("t.html", in, root, funcs, true)
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: error %v, want %s", in, err, want)
		}
	}
}

var gsFiles = fstest.MapFS{
	"components/gs_card.html": {Data: []byte(`<section><h3>{{ Title }} ({{ Count * 10 }})</h3>{{ Children }}{{ if Footer != nil }}<footer>{{ Footer }}</footer>{{ end }}</section>`)},
	"gs.html": {Data: []byte(`<script setup>import GsCard from "./components/gs_card"</script>
<main>
<h1>{{ Title }}{{ Mode == "" ? "" : " · " + Mode }}</h1>
<p>{{ Note != nil ? *Note : "no note" }} {{ len(Rows) }} {{ Double(N) + 1 }} {{ Scores["a"] }}</p>
{{ for i, r := range Rows }}
  <GsCard :title="r.Name" :count="i + 1">
    {{ r.Label(Title + ":") }} {{ printf("%.2f", r.Price) }}{{ for _, t := range r.Tags }}#{{ t }}{{ end }}
    <slot:footer>{{ i % 2 == 0 ? "even" : "odd" }}</slot:footer>
  </GsCard>
  <button @click="Pick(r.ID)">{{ r.Name }}</button>
{{ end }}
{{ if Open }}<em>open</em>{{ else }}<em>shut</em>{{ end }}
<button @click="Bump">{{ N }}</button>
</main>`)},
}

func TestGoSyntaxRenders(t *testing.T) {
	e, err := New(Config{Templates: gsFiles})
	if err != nil {
		t.Fatal(err)
	}
	page := &gsPage{Title: "T", Scores: map[string]int{"a": 7},
		Rows: []gsRow{{ID: 1, Name: "one", Price: 2, Tags: []string{"x", "y"}}, {ID: 2, Name: "two", Price: 3.5}}}
	s, _ := newSession(e, page)
	out, err := s.renderRoot(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	s.Render()
	check := func(out string, wants ...string) {
		t.Helper()
		got := stripMarkers(out)
		for _, want := range wants {
			if !strings.Contains(got, want) {
				t.Errorf("missing %s in\n%s", want, got)
			}
		}
	}
	check(out,
		`<h1>T</h1>`,
		`<p>no note 2 1 7</p>`,
		`<h3>one (10)</h3>`, `T:one 2.00#x#y`, `<footer>even</footer>`,
		`<h3>two (20)</h3>`, `T:two 3.50`, `<footer>odd</footer>`,
		`<button lv-click="Pick" lv-click-args="[2]">two</button>`,
		`<em>shut</em>`,
	)
	// Events update it as they do the template language's (each update is
	// checked against a full render).
	for _, ev := range []struct {
		name string
		args map[string]any
	}{{"Bump", nil}, {"Pick", map[string]any{"$args": []any{float64(2)}}}} {
		if p := s.Event(context.Background(), ev.name, ev.args); p.Error != "" {
			t.Fatal(p.Error)
		}
	}
	out, err = s.renderRoot(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	check(out, `<h1>T · picked</h1>`, `<h3>uno (10)</h3>`, `<em>open</em>`, `<p>no note 2 5 7</p>`)
}

// A Go-syntax typo is the field check's, as the template language's:
// in development the render fails with it, else it is a warning.
func TestGoSyntaxFieldTypos(t *testing.T) {
	files := fstest.MapFS{
		"components/gs_card.html": {Data: []byte(`<section>{{ Titel }}</section>`)},
		"gs.html":                 {Data: []byte(`<script setup>import GsCard from "./components/gs_card"</script><main><GsCard /></main>`)},
	}
	if _, err := New(Config{Templates: files}); err != nil {
		t.Fatalf("outside development: %v", err)
	}
	e, err := New(Config{Templates: files, Dev: true})
	if err != nil {
		t.Fatal(err)
	}
	s, _ := newSession(e, &gsPage{})
	if _, err := s.renderRoot(context.Background()); err == nil || !strings.Contains(err.Error(), "GsCard has no field or method Titel (did you mean Title?)") {
		t.Fatalf("render = %v", err)
	}
}

// A component's children and slots read the variables around its tag,
// in the template language too.
func TestSlotsReadTheCallersVariables(t *testing.T) {
	files := fstest.MapFS{
		"components/gs_card.html": gsFiles["components/gs_card.html"],
		"gs.html": {Data: []byte(`<script setup>import GsCard from "./components/gs_card"</script><main>` +
			`{{range $i, $r := .Rows}}<GsCard :title="$r.Name">{{$r.Name}}{{range $t := $r.Tags}}#{{$t}}{{end}}<slot:footer>{{$i}}/{{.ID}}/{{$.Title}}</slot:footer></GsCard>{{end}}</main>`)},
	}
	e, err := New(Config{Templates: files})
	if err != nil {
		t.Fatal(err)
	}
	s, _ := newSession(e, &gsPage{Title: "T", Rows: []gsRow{{ID: 5, Name: "one", Tags: []string{"x"}}, {ID: 6, Name: "two"}}})
	out, err := s.renderRoot(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	got := stripMarkers(out)
	for _, want := range []string{`<h3>one (0)</h3>one#x<footer>0/5/T</footer>`, `<h3>two (0)</h3>two<footer>1/6/T</footer>`} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %s in\n%s", want, got)
		}
	}
}

// In development a broken template doesn't stop the engine: a render
// fails with the error, for the host's error page, until it is fixed.
func TestADevEngineStartsWithABrokenTemplate(t *testing.T) {
	files := fstest.MapFS{
		"components/gs_card.html": {Data: []byte(`<section>{{ Titel }}</section>`)},
		"gs.html":                 {Data: []byte(`<script setup>import GsCard from "./components/gs_card"</script><main><GsCard :title="Title" /></main>`)},
	}
	broken := fstest.MapFS{"components/gs_card.html": {Data: []byte(`<section>{{ if }}</section>`)}}
	if _, err := New(Config{Templates: broken}); err == nil {
		t.Fatal("outside development a template that doesn't parse stops the engine")
	}
	e, err := New(Config{Templates: files, Dev: true})
	if err != nil {
		t.Fatalf("dev engine: %v", err)
	}
	s, _ := newSession(e, &gsPage{Title: "T"})
	if _, err := s.renderRoot(context.Background()); err == nil || !strings.Contains(err.Error(), "did you mean Title?") {
		t.Fatalf("render = %v, want the template's error", err)
	}
	files["components/gs_card.html"] = &fstest.MapFile{Data: []byte(`<section>{{ Title }}</section>`)}
	out, err := s.renderRoot(context.Background())
	if err != nil || !strings.Contains(stripMarkers(out), "<section>T</section>") {
		t.Fatalf("after the fix: %v %s", err, out)
	}
}

type GsModal struct {
	Component
	Size  string
	Title string
}

func (m *GsModal) Width() string { return "w-" + m.Size }

var _ = Register[GsModal]()

type gsModalPage struct{}

func (gsModalPage) Template() string { return "gs_modal_page" }

// A component with a script has its root tag's attributes moved into
// one action as it loads; Go syntax in them is read first.
func TestGoSyntaxOnAScriptedComponentsRoot(t *testing.T) {
	e, err := New(Config{Templates: fstest.MapFS{
		"components/gs_modal.html": {Data: []byte("<dialog\n  class=\"modal {{ Width() }} {{ Size == \"lg\" ? \"big\" : \"small\" }}\"\n  data-title=\"{{ Title }}\"\n>{{ Title }}</dialog>\n<script>\n  const shared = 1;\n</script>\n")},
		"gs_modal_page.html":       {Data: []byte(`<script setup>import GsModal from "./components/gs_modal"</script><main><GsModal size="lg" title="Hi" /></main>`)},
	}})
	if err != nil {
		t.Fatal(err)
	}
	html, err := e.render(&gsModalPage{})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(html, `class="modal w-lg big"`) || !strings.Contains(html, `data-title="Hi"`) {
		t.Fatalf("root attributes: %s", html)
	}
}

// An action that is neither Go nor the template language says why, as
// Go reads it: a formatter that wraps a string inside one breaks it.
func TestGoSyntaxThatIsNeitherSaysWhy(t *testing.T) {
	_, err := translateGo("t.html", "<b class=\"x {{ N > 1 ? \"\" : \"\n  big\" }}\">", nil, map[string]bool{}, true)
	if err == nil || !strings.Contains(err.Error(), "t.html:1:") || !strings.Contains(err.Error(), "string") || !strings.Contains(err.Error(), "formatter") {
		t.Fatalf("err = %v", err)
	}
	for _, ok := range []string{`{{ N > 1 ? "a" : "b" }}`, `{{if eq .A 1}}{{end}}`, `{{ Title }}`} {
		if _, err := translateGo("t.html", ok, nil, map[string]bool{}, true); err != nil {
			t.Errorf("%s: %v", ok, err)
		}
	}
}

type gsLaidOutPage struct{}

func (gsLaidOutPage) Template() string { return "gs" }
func (gsLaidOutPage) Layout() string   { return "GsShell" }

type GsShell struct {
	Layout
	Children Node
}

var _ = Register[GsShell]()

// A page with its own layout registers in development even when the
// templates are broken; its render reports the error.
func TestADevPageWithALayoutRegistersWithABrokenTemplate(t *testing.T) {
	e, err := New(Config{Dev: true, Templates: fstest.MapFS{
		"gs.html":               {Data: []byte(`<main>{{ if }}</main>`)},
		"layouts/gs_shell.html": {Data: []byte(`<body>{{ Children }}</body>`)},
	}})
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if r := recover(); r != nil {
			t.Fatalf("Page panicked: %v", r)
		}
	}()
	h := e.Page(func() any { return &gsLaidOutPage{} })
	res := httptest.NewRecorder()
	h.ServeHTTP(res, httptest.NewRequest("GET", "/", nil))
	if res.Code < 500 {
		t.Fatalf("render answered %d", res.Code)
	}
}

// A loop variable that a component's children use only in a tag's
// :prop reaches them too.
func TestChildrenReadACallersVariableInAProp(t *testing.T) {
	files := fstest.MapFS{
		"components/gs_card.html": gsFiles["components/gs_card.html"],
		"gs.html": {Data: []byte(`<script setup>import GsCard from "./components/gs_card"</script><main>` +
			`{{ for _, r := range Rows }}<GsCard :title="Title"><GsCard :title="r.Name" /></GsCard>{{ end }}</main>`)},
	}
	e, err := New(Config{Templates: files})
	if err != nil {
		t.Fatal(err)
	}
	s, _ := newSession(e, &gsPage{Title: "T", Rows: []gsRow{{ID: 5, Name: "one"}, {ID: 6, Name: "two"}}})
	out, err := s.renderRoot(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	got := stripMarkers(out)
	for _, want := range []string{`<h3>one (0)</h3>`, `<h3>two (0)</h3>`} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %s in\n%s", want, got)
		}
	}
}
