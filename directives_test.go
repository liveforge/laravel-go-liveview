package live

import (
	"context"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"testing/fstest"
	"text/template/parse"
)

type IfCard struct {
	Component
	Title    Node
	Children Node
}

var _ = Register[IfCard]()

type ifPage struct {
	Mode   string
	Notice string
	Busy   bool
	Admin  bool
	Orders []Order
}

func (p *ifPage) Template() string { return "ifs" }

func (p *ifPage) Flip(context.Context) error {
	p.Busy, p.Admin, p.Notice = !p.Busy, !p.Admin, ""
	switch p.Mode {
	case "":
		p.Mode = "edit"
	case "edit":
		p.Mode = "view"
	default:
		p.Mode = ""
	}
	return nil
}

var ifFiles = fstest.MapFS{
	"components/table.html":   {Data: []byte(tableFiles["components/table.html"])},
	"components/if_card.html": {Data: []byte(`<div class="card"><h2>{{if .Title}}{{.Title}}{{else}}Untitled{{end}}</h2>{{.Children}}</div>`)},
	"ifs.html": {Data: []byte(`<script setup>import Table from "./components/table"; import IfCard from "./components/if_card"</script>
<main>
<p :if='Notice != ""' role="status">{{ Notice }}</p>
<p :else-if="Busy" class="busy">Saving</p>
<!-- between -->
<p :else class="idle">Ready</p>
<template :if="Busy"><b>spin</b> working</template>
<input :if="Admin" name="admin">
<IfCard :if="Admin">admin card</IfCard>
{{ if Busy || !Busy }}<IfCard id="chain">
  <slot:title :if='Mode == "edit"'>Edit level</slot:title>
  <slot:title :else-if='Mode == "view"'>View level</slot:title>
  <slot:title :else>Add level</slot:title>
  body
</IfCard>{{ end }}
{{ if Busy || !Busy }}<Table :rows="Orders"><slot:col label="X" as="o">x</slot:col></Table>{{ end }}
<IfCard id="lone"><slot:title :if='Mode == "edit"'>Only edit</slot:title>b2</IfCard>
<Table :rows="Orders">
  <slot:col label="ID" as="o">#{{ o.ID }}</slot:col>
  <slot:col label="Total" as="o" :if="Admin">{{ o.Total }}</slot:col>
</Table>
</main>`)},
}

func TestIfDirectives(t *testing.T) {
	e, err := New(Config{Templates: ifFiles, ReportUntracked: true})
	if err != nil {
		t.Fatal(err)
	}
	page := &ifPage{Notice: "Saved", Orders: []Order{{1, "5"}}}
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
		for _, b := range bad {
			if strings.Contains(got, b) {
				t.Errorf("%s: %s in\n%s", when, b, got)
			}
		}
	}
	check("first", []string{
		`<p role="status">Saved</p>`,
		`<h2>Add level</h2>`,  // the chain's :else
		`<h2>Untitled</h2>b2`, // no branch true: the slot isn't given
		`<th>ID</th></tr>`,    // the Total column left out
	}, []string{"Saving", "Ready", "spin", "admin", ":if", ":else", "<template", `<th>Total</th>`})

	if p := s.Event(context.Background(), "Flip", nil); p.Error != "" {
		t.Fatal(p.Error)
	} else {
		b.apply(t, p.Trees)
		b.same(t, s)
	}
	check("after Flip", []string{
		`<p class="busy">Saving</p>`,
		`<b>spin</b> working`,
		`<input name="admin">`,
		`admin card`,
		`<h2>Edit level</h2>`,
		`<h2>Only edit</h2>b2`,
		`<th>Total</th>`, `<td>5</td>`,
	}, []string{"Ready", "Saved", "Add level"})

	if p := s.Event(context.Background(), "Flip", nil); p.Error != "" {
		t.Fatal(p.Error)
	} else {
		b.apply(t, p.Trees)
		b.same(t, s)
	}
	check("after a second Flip", []string{`<p class="idle">Ready</p>`, `<h2>View level</h2>`, `<h2>Untitled</h2>b2`}, []string{"admin", "spin"})

	// A slot chosen by an :if chain is followed, as a slot named outright:
	// of the two calls in a {{ if }} block (where the report reads calls),
	// only <Table>'s isn't, as its columns are slots that take a value.
	report := strings.Join(e.Untracked(), "\n")
	if !strings.Contains(report, "<Table>") || strings.Contains(report, "<IfCard>") {
		t.Errorf("report:\n%s", report)
	}
}

func TestIfDirectiveMistakes(t *testing.T) {
	for src, want := range map[string]string{
		`<p :else>x</p>`: `ifs.html:2: <p :else>: no :if before it`,
		`<p :if="Busy">a</p><b>b</b><p :else>c</p>`:         `<p :else>: no :if before it`,
		`<p :if="Busy" :else>x</p>`:                         `:if and :else on one tag`,
		`<p :if="">x</p>`:                                   `give it a condition`,
		`<p :if="Busy">a</p><p :else="Busy">b</p>`:          `:else takes no value`,
		`<p v-if="Busy">a</p>`:                              `write :if`,
		`<IfCard><slot:title :else>a</slot:title></IfCard>`: `<x-slot:title :else>: no :if before it`,
		`<IfCard><slot:title :if="Busy">a</slot:title>x<slot:title :else>b</slot:title></IfCard>`:               `no :if before it`,
		`<Table :rows="Orders"><slot:caption :if="Busy">a</slot:caption><slot:caption>b</slot:caption></Table>`: `caption takes one`,
	} {
		fsys := fstest.MapFS{}
		for k, v := range ifFiles {
			fsys[k] = v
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
		fsys["ifs.html"] = &fstest.MapFile{Data: []byte(script + "\n" + src)}
		files := map[string]string{}
		for k, v := range fsys {
			files[k] = string(v.Data)
		}
		_, err := engineWith(t, files)
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: want %q, got %v", src, want, err)
		}
	}
}

type ifProp struct {
	Component
	If bool
}

func TestIfIsNotAProp(t *testing.T) {
	_, err := describe(reflect.TypeFor[ifProp]())
	if err == nil || !strings.Contains(err.Error(), `the prop "if" would be written :if`) {
		t.Fatalf("got %v", err)
	}
}

// Lines stay where they were, for the errors that come after.
func TestIfDirectivesKeepLines(t *testing.T) {
	src := "<p :if=\"A\n && B\">x</p>\n<!--\n-->\n<p :else>y</p>\n<template\n :if=\"C\">z</template>"
	out, err := ifDirectives("f.html", src)
	if err != nil {
		t.Fatal(err)
	}
	if a, b := strings.Count(src, "\n"), strings.Count(out, "\n"); a != b {
		t.Fatalf("%d lines, then %d:\n%s", a, b, out)
	}
	if !strings.HasPrefix(out, "{{if A  && B}}<p\n>x</p>") || !strings.Contains(out, "{{else}}") || !strings.Contains(out, "{{if C}}") {
		t.Fatalf("got\n%s", out)
	}
}

func TestSlotChoice(t *testing.T) {
	tr, err := parse.Parse("t", `{{x (or (and (.A) "t1") (and (eq .B 1) "t2") "t3")}}`, "{{", "}}", map[string]any{"x": fmt.Sprint, "or": fmt.Sprint, "and": fmt.Sprint, "eq": fmt.Sprint})
	if err != nil {
		t.Fatal(err)
	}
	arg := tr["t"].Root.Nodes[0].(*parse.ActionNode).Pipe.Cmds[0].Args[1]
	conds, names, ok := slotChoice(arg)
	if !ok || len(conds) != 2 || strings.Join(names, ",") != "t1,t2,t3" {
		t.Fatalf("got %v %v %v", conds, names, ok)
	}
	if _, _, ok := slotChoice(&parse.StringNode{Text: "t"}); !ok {
		t.Fatal("a name alone")
	}
}
