// Package errortest checks that a template's error, and the debug page,
// point at the line of the file that has it.
package errortest

import (
	"fmt"
	"strings"
	"testing"
	"testing/fstest"

	"go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/laraveltest"
	"go.laravel.com/routing"
	"go.laravel.com/web"
	"go.laravel.com/webtest"

	live "github.com/liveforge/laravel-go-liveview"
	livelaravel "github.com/liveforge/laravel-go-liveview/laravel"
	"github.com/liveforge/laravel-go-liveview/laravel/livetest"
	"github.com/liveforge/laravel-go-liveview/ui"
)

type row struct{ Name string }

type Form struct {
	live.Component
	Name string
	Late bool `live:"-"`
}

func (f *Form) Bad() (string, error) { return "", fmt.Errorf("no such thing") }
func (f *Form) Break()               { f.Late = true }

var _ = live.Register[Form]()

type Home struct{ live.Component }

func (*Home) Rows(r *web.Request) (ui.Rows[row], error) {
	return ui.Rows[row]{Items: []row{{"one"}}, Total: 1, Query: ui.QueryOf(r.URL.Query())}, nil
}
func (*Home) Bad(name string) (string, error) { return "", fmt.Errorf("no such thing") }

func open(t *testing.T, change map[string]string) *webtest.Client {
	t.Helper()
	files := fstest.MapFS{
		"home.html":            {Data: []byte("<script setup>\nimport Form from \"./components/form\"\n</script>\n<main><Form /></main>")},
		"components/form.html": {Data: []byte("<form>ok</form>")},
	}
	for name, src := range change {
		files[name] = &fstest.MapFile{Data: []byte(src)}
	}
	cfg := laraveltest.Config()
	cfg.App.Debug = true
	a, err := laravel.New(laravel.Options{
		Config: cfg, Env: config.NewEnv(nil), Packages: []laravel.Package{livelaravel.New(livelaravel.Config{Templates: files, Dev: true})},
		Routes: laravel.Routes{Web: func(route *routing.Router, _ *config.Config) { livelaravel.Live("/", &Home{}) }},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { a.Close() })
	return webtest.New(t, a)
}

// HERE marks the line an error must point at.
func here(src string) (string, int) {
	i := strings.Index(src, "HERE")
	return strings.Replace(src, "HERE", "", 1), 1 + strings.Count(src[:i], "\n")
}

const page = `<script setup>
  import Form from "./components/form"
  import { DataTable, Card, Button } from "live/ui"
</script>

<main>
  <Card title="First">
    <p>a card</p>
    <p>of two lines</p>
  </Card>
  <Button
    variant="outline"
    size="sm">Several lines</Button>
  AFTER
  <Card title="Second">
    <slot:action>
      <Button size="sm">x</Button>
      ACTION
    </slot:action>
    <DataTable :rows="Rows" noun="row">
      <slot:column key="n" label="N" v-slot="{ index }">{{ index }}</slot:column>
      <slot:column key="name" label="Name" v-slot="{ row }">
        CELL
      </slot:column>
    </DataTable>
    BODY
  </Card>
  END
  <Form />
</main>
`

func TestAnErrorPointsAtItsLine(t *testing.T) {
	form := func(line string) map[string]string {
		return map[string]string{"components/form.html": "<script setup>\n  import { Input } from \"live/ui\"\n</script>\n\n<form id=\"form\"\n  class=\"flex\">\n  <Input name=\"name\" label=\"Name\"\n    required />\n  " + line + "\n</form>\n"}
	}
	at := func(spot, bad string) map[string]string {
		src := strings.Replace(page, spot, bad, 1)
		for _, s := range []string{"AFTER", "ACTION", "CELL", "BODY", "END"} {
			src = strings.Replace(src, s, "", 1)
		}
		return map[string]string{"home.html": src}
	}
	for name, c := range map[string]struct {
		files map[string]string
		want  string
	}{
		"single quotes":            {form(`HERE<Input name="x" value="{{old 'name' .Name }}" />`), `a template's text takes double quotes or backticks: "name", not 'name'`},
		"a function there isn't":   {form(`HERE<b>{{nofunc .Name}}</b>`), `function "nofunc" not defined`},
		"a method that fails":      {form(`HERE<b>{{ Bad }}</b>`), "no such thing"},
		"after component tags":     {at("AFTER", `HERE{{ Bad("x") }}`), "no such thing"},
		"in a named slot":          {at("ACTION", `HERE{{ Bad("x") }}`), "no such thing"},
		"in a table's cell":        {at("CELL", `HERE{{ Bad(row.Name) }}`), "no such thing"},
		"after a table, in a card": {at("BODY", `HERE{{ Bad("x") }}`), "no such thing"},
		"at the end":               {at("END", `HERE{{ Bad("x") }}`), "no such thing"},
		"a check of live's":        {at("AFTER", `HERE<Form nope="1" :name="Rows" />`), ""},
	} {
		t.Run(name, func(t *testing.T) {
			var file string
			var line int
			for f, src := range c.files {
				file = f
				c.files[f], line = here(src)
			}
			code := strings.TrimSpace(strings.Split(c.files[file], "\n")[line-1])
			res := open(t, c.files).Get("/").AssertInternalServerError()
			if c.want != "" {
				res.AssertSee(c.want)
			}
			res.AssertSee(fmt.Sprintf("%s:%d", file, line)).
				AssertSeeHTML(fmt.Sprintf(`aria-current="true"><span class="line-number">%d</span>`, line)).
				AssertSee(code).AssertDontSee("lvBroken").AssertDontSee("placedError").AssertDontSee("lvBody").AssertDontSee("$lvd")
		})
	}
}

// The error page of a failed event shows its template too.
func TestAnEventsErrorShowsItsTemplate(t *testing.T) {
	client := open(t, map[string]string{"components/form.html": "<script setup>\n  import { Card } from \"live/ui\"\n</script>\n<form><button type=\"button\" @click=\"Break\">b</button>\n<Card>\n  x\n</Card>\n{{ if Late }}\n  {{ Bad }}\n{{ end }}</form>"})
	page := livetest.Visit(t, client, "/")
	page.Find("button").Click().AssertStatus(500)
	page.ErrorPage().AssertSee("components/form.html:9").AssertDontSee("lvBody").AssertDontSee("$lvd").
		AssertSeeHTML(`aria-current="true"><span class="line-number">9</span>`)
}
