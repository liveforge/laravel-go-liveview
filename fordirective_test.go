package live

import (
	"context"
	"strings"
	"testing"
	"testing/fstest"
)

type forCol struct {
	Label  string
	Prefix string
}

type forPage struct {
	Rows  []Order
	Cols  []forCol
	Show  bool
	Field string
}

func (p *forPage) Template() string { return "fors" }

func (p *forPage) Change(context.Context) error {
	p.Rows = append(p.Rows[1:], Order{3, "9"})
	p.Cols = append(p.Cols, forCol{"Again", "*"})
	p.Show = !p.Show
	return nil
}

var forFiles = fstest.MapFS{
	"components/table.html":   {Data: []byte(tableFiles["components/table.html"])},
	"components/if_card.html": ifFiles["components/if_card.html"],
	"fors.html": {Data: []byte(`<script setup>import Table from "./components/table"; import IfCard from "./components/if_card"</script>
<main>
<ul><li :for="i, r := range Rows" :key="r.ID">{{ i }}:{{ r.Total }}</li></ul>
<dl><template :for="_, r := range Rows"><dt>{{ r.ID }}</dt><dd>{{ r.Total }}</dd></template></dl>
<p :for="_, r := range Rows" :if="Show" class="shown">s{{ r.ID }}</p>
<p :else class="hidden">none</p>
<label :for="Field">name</label>
<IfCard :for="_, r := range Rows" :key="r.ID"><slot:title>T{{ r.ID }}</slot:title>card</IfCard>
{{ if Show || !Show }}<Table :rows="Rows">
  <slot:col label="ID" as="o">#{{ o.ID }}</slot:col>
  <slot:col :for="_, c := range Cols" :label="c.Label" as="o">{{ c.Prefix }}{{ o.Total }}</slot:col>
</Table>{{ end }}
</main>`)},
}

func TestForDirective(t *testing.T) {
	e, err := New(Config{Templates: forFiles, ReportUntracked: true})
	if err != nil {
		t.Fatal(err)
	}
	page := &forPage{Rows: []Order{{1, "5"}, {2, "7"}}, Cols: []forCol{{"Total", "$"}}, Field: "f-name"}
	s, _ := newSession(e, page)
	s.renderRoot(context.Background())
	b := newBrowser()
	b.apply(t, s.Render().Trees)
	check := func(when string, want, bad []string) {
		t.Helper()
		out, err := s.renderRoot(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		got := stripMarkers(out)
		for _, w := range want {
			if !strings.Contains(got, w) {
				t.Errorf("%s: missing %s in\n%s", when, w, got)
			}
		}
		for _, x := range bad {
			if strings.Contains(got, x) {
				t.Errorf("%s: %s in\n%s", when, x, got)
			}
		}
	}
	check("first", []string{
		`<li key="1">0:5</li><li key="2">1:7</li>`,
		`<dl><dt>1</dt><dd>5</dd><dt>2</dt><dd>7</dd></dl>`,
		`<p class="hidden">none</p>`,
		`<label for="f-name">name</label>`, // not a loop: the bound attribute
		`<h2>T1</h2>card`, `<h2>T2</h2>card`,
		`<tr><th>ID</th><th>Total</th></tr><tr><td>#1</td><td>$5</td></tr><tr><td>#2</td><td>$7</td></tr>`,
	}, []string{":for", "<template", "shown"})

	p := s.Event(context.Background(), "Change", nil)
	if p.Error != "" {
		t.Fatal(p.Error)
	}
	b.apply(t, p.Trees)
	b.same(t, s)
	check("after Change", []string{
		`<li key="2">0:7</li><li key="3">1:9</li>`,
		`<p class="shown">s2</p><p class="shown">s3</p>`,
		`<th>Total</th><th>Again</th>`, `<td>#3</td><td>$9</td><td>*9</td>`,
	}, []string{"none", "T1"})

	// The rows' gathering draws again, with the call that takes them
	// (a Slot[T] isn't followed anyway), and says so in the app's terms.
	if report := strings.Join(e.Untracked(), "\n"); !strings.Contains(report, "gathers the rows of a slot tag's :for") || strings.Contains(report, "lvSlot") {
		t.Errorf("report:\n%s", report)
	}
}

func TestForDirectiveMistakes(t *testing.T) {
	for src, want := range map[string]string{
		`<p :for="_, r := range Rows" :if="r.ID > 1">x</p>`:                          `it reads r, which the :for declares`,
		`<p v-for="r in Rows">x</p>`:                                                 `write :for`,
		`<IfCard><slot:title :for="_, c := range Cols">x</slot:title></IfCard>`:      `a :for repeats a slot whose field is a slice of rows`,
		`<Table><slot:col :for="_, c := range Cols" :if="Show">x</slot:col></Table>`: `a slot tag takes :for or :if, not both`,
		`<Table><slot:col :for="range Cols">x</slot:col></Table>`:                    `name the :for's item`,
	} {
		files := map[string]string{
			"components/table.html":   tableFiles["components/table.html"],
			"components/if_card.html": string(ifFiles["components/if_card.html"].Data),
		}
		var imports []string
		if strings.Contains(src, "<Table") {
			imports = append(imports, `import Table from "./components/table"`)
		}
		if strings.Contains(src, "<IfCard") {
			imports = append(imports, `import IfCard from "./components/if_card"`)
		}
		script := ""
		if len(imports) > 0 {
			script = "<script setup>" + strings.Join(imports, "; ") + "</script>"
		}
		files["fors.html"] = script + "\n" + src
		_, err := engineWith(t, files)
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: want %q, got %v", src, want, err)
		}
	}
	// A live component in a :for needs a key, as in a {{ for }}.
	files := map[string]string{"board.html": `<script setup>import Stepper from "./components/stepper"</script><div :for="_, r := range Rows"><Stepper label="x" /></div>`, "components/stepper.html": stepperFiles["components/stepper.html"]}
	if _, err := engineWith(t, files); err == nil || !strings.Contains(err.Error(), `inside {{range}}: give it key=`) {
		t.Errorf("live component without a key: %v", err)
	}
}

// Lines stay where they were, for the errors that come after.
func TestForDirectiveKeepsLines(t *testing.T) {
	src := "<li\n :for=\"_, r := range\n Rows\" class=\"x\">{{ r }}</li>\n<template\n :for=\"range N\">z</template>"
	out, err := forDirectives("f.html", src)
	if err != nil {
		t.Fatal(err)
	}
	if a, b := strings.Count(src, "\n"), strings.Count(out, "\n"); a != b {
		t.Fatalf("%d lines, then %d:\n%s", a, b, out)
	}
	if !strings.Contains(out, `{{ for _, r := range Rows }}<li`) || !strings.Contains(out, `{{ for range N }}`) {
		t.Fatalf("got\n%s", out)
	}
}
