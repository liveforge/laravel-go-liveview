package live

import (
	"context"
	"strings"
	"testing"
	"testing/fstest"
)

type boundPage struct {
	Hidden    bool
	Error     string
	Described string
	Link      string
	Wide      bool
	Layout    string
	SpanClass string
	Count     int
	Open      State[bool]
	Extra     Attrs
	Rows      []string
}

func (p *boundPage) Template() string { return "bound" }

// Control is a bundle of attributes for v-bind.
func (p *boundPage) Control() map[string]any {
	return map[string]any{"id": "f", "disabled": p.Hidden, "aria-invalid": p.Error != "", "href": p.Link, "data-n": p.Count}
}

func (p *boundPage) Flip(context.Context) error {
	p.Hidden, p.Wide, p.Error = !p.Hidden, !p.Wide, ""
	p.Open.Set(!p.Open.Get())
	return nil
}

type BoundBox struct {
	Component
	Busy bool
	Rows []string
}

var _ = Register[BoundBox]()

var boundFiles = fstest.MapFS{
	"components/bound_box.html": {Data: []byte(`<div class="box" :class='{"busy": Busy}' :aria-busy="Busy">box</div>`)},
	"bound.html": {Data: []byte(`<script setup>import BoundBox from "./components/bound_box"</script>
<main>
<input id="a" :disabled="Hidden" :aria-invalid="Error != ''" :aria-describedby="Described"
  :data-count="Count" :placeholder="Error">
<a :href="Link">link</a>
<div class="field" :class='{"sm:col-span-2": Layout == "grid" && Wide, SpanClass: Layout == "columns"}'>f</div>
<p :class='Wide ? "wide" : ""'>p</p>
<details :open="Open">d</details>
<span v-bind="Control()">s</span>
<b v-bind="Extra">x</b>
{{ for _, r := range Rows }}<i :title="r">{{ r }}</i>{{ end }}
<BoundBox :busy="Wide" />
<button @click="Flip" :disabled="Hidden">go</button>
</main>`)},
}

func TestBoundAttributes(t *testing.T) {
	e, err := New(Config{Templates: boundFiles})
	if err != nil {
		t.Fatal(err)
	}
	page := &boundPage{Error: "Required", Described: "a-help", Link: "javascript:alert(1)", Layout: "grid", Wide: true,
		SpanClass: "md:col-span-6", Extra: Attrs{"title": `say "hi"`, "role": ""}, Rows: []string{"r1"}}
	s, _ := newSession(e, page)
	out, err := s.renderRoot(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	s.Render()
	got := stripMarkers(out)
	for _, want := range []string{
		`aria-invalid="true" aria-describedby="a-help"`,
		`data-count="0"`, `placeholder="Required"`,
		`<a href="#ZgotmplZ">`,                                   // a javascript: URL is refused, as html/template does
		`<div class="field sm:col-span-2">f</div>`,               // :class merges into class
		`<p class="wide">p</p>`,                                  // :class alone
		`aria-invalid="true" data-n="0" href="#ZgotmplZ" id="f"`, // v-bind, sorted, URL checked, false left out
		`<b title="say &#34;hi&#34;">x</b>`,                      // live.Attrs, escaped, "" left out
		`<i title="r1">r1</i>`,
		`busy`, `aria-busy="true"`, // on a component's root
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %s in\n%s", want, got)
		}
	}
	for _, bad := range []string{":disabled", "v-bind", ":class", "disabled", "<details open"} {
		if strings.Contains(got, bad) {
			t.Errorf("%s in\n%s", bad, got)
		}
	}

	// After an event, the bound attributes follow (each update is checked
	// against a full render).
	if p := s.Event(context.Background(), "Flip", nil); p.Error != "" {
		t.Fatal(p.Error)
	}
	out, err = s.renderRoot(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	got = stripMarkers(out)
	for _, want := range []string{`disabled`, `<details open`, `<div class="field">f</div>`} {
		if !strings.Contains(got, want) {
			t.Errorf("after Flip, missing %s in\n%s", want, got)
		}
	}
}

func TestBoundAttributeMistakes(t *testing.T) {
	for src, want := range map[string]string{
		`<p :onclick="Busy">x</p>`:     `bind an event with @click`,
		`<p :title="">x</p>`:           `give it an expression`,
		`<p :title="{{ Busy }}">x</p>`: `drop the {{ }}`,
	} {
		_, err := New(Config{Templates: fstest.MapFS{"components/bound_box.html": {Data: []byte(src)}}})
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: error %v, want %s", src, err, want)
		}
	}
}

func TestLvClassAndSpread(t *testing.T) {
	if got := lvClass([]any{"a", "", map[string]bool{"c": true, "b": true, "x": false}}, true); got != " a b c" {
		t.Errorf("lvClass: %q", got)
	}
	if got := lvClass(nil, true); got != "" {
		t.Errorf("lvClass(nil): %q", got)
	}
	if _, err := lvSpread(map[string]any{"onclick": "x"}); err == nil {
		t.Error("v-bind took an event attribute")
	}
	if got, _ := lvSpread(map[string]any{"href": "/a?b=1", "src": "https://x/y.png", "checked": true}); got != `checked href="/a?b=1" src="https://x/y.png"` {
		t.Errorf("lvSpread: %q", got)
	}
}

// A component's {{define}} holding a Go-syntax loop ends at its own
// {{end}}, not the loop's.
func TestDefineWithAGoLoop(t *testing.T) {
	e, err := New(Config{Templates: fstest.MapFS{
		"components/bound_box.html": {Data: []byte(`<ul>{{template "items" .}}</ul>

{{define "items"}}
{{ for _, r := range Rows }}<li :class='{"busy": Busy}'>{{ r }}</li>{{ end }}
{{ if Busy }}<li>busy</li>{{ end }}
{{end}}

<script setup>
  onMount(() => {});
</script>`)},
		"bound.html": {Data: []byte(`<script setup>import BoundBox from "./components/bound_box"</script>
<main><BoundBox :busy="Wide" /></main>`)},
	}})
	if err != nil {
		t.Fatal(err)
	}
	s, _ := newSession(e, &boundPage{Wide: true})
	out, err := s.renderRoot(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if got := stripMarkers(out); !strings.Contains(got, "<li>busy</li>") {
		t.Errorf("missing the define's last block in\n%s", got)
	}
}
