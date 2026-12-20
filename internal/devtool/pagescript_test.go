package devtool

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A page script's names in the editor (#147): its refs are variables of
// the template's expressions, its functions the handlers of lowercase
// @events, with no false reports.
func TestLSPPageScript(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "resources", "views", "live")
	os.MkdirAll(dir, 0o755)
	os.WriteFile(filepath.Join(root, "go.mod"), []byte("module app\n"), 0o644)
	os.WriteFile(filepath.Join(dir, "levels.go"), []byte(`package live

import "context"

type Levels struct {
	Notice string
}

func (p *Levels) Save(ctx context.Context) error { return nil }
`), 0o644)
	c := start(t, root)
	uri := pathURI(filepath.Join(dir, "levels.html"))
	lines := []string{
		`<script setup>`, // 0
		`  const open = ref(false)`,
		`  const title = computed(() => open.value ? "Close" : "Open")`,
		`  function add() { open.value = true }`,
		`</script>`,                                           // 4
		`<p>{{ title }} {{ open }} {{ Notice }} {{ op }}</p>`, // 5
		`<button @click="add">a</button><button @click="open = !open">t</button><button @click="Save">s</button>`, // 6
		`<button @click="ad">x</button>`, // 7
	}
	text := strings.Join(lines, "\n")
	var notes []map[string]any
	c.notify("textDocument/didOpen", map[string]any{"textDocument": map[string]any{"uri": uri, "languageId": "html", "version": 1, "text": text}})
	at := func(line, col int) map[string]any {
		return map[string]any{"textDocument": map[string]any{"uri": uri}, "position": position{line, col}}
	}
	col := func(line int, s string) int { return strings.Index(lines[line], s) }

	res := string(c.call("textDocument/completion", at(5, col(5, "op }}")+2), &notes))
	if !strings.Contains(res, `"label":"open"`) {
		t.Errorf("completion of a ref: %s", res)
	}
	diags := fmt.Sprint(notes)
	if !strings.Contains(diags, "the script has no function ad (did you mean add?)") {
		t.Errorf("an unknown function isn't reported: %s", diags)
	}
	for _, bad := range []string{"no field or method open", "no field or method title", "no handler add", "no handler open", "no handler Save"} {
		if strings.Contains(diags, bad) {
			t.Errorf("a valid name is reported (%s): %s", bad, diags)
		}
	}
	res = string(c.call("textDocument/definition", at(5, col(5, "open }}")+1), nil))
	if !strings.Contains(res, "levels.html") || !strings.Contains(res, `"line":1`) {
		t.Errorf("definition of a ref: %s", res)
	}
	res = string(c.call("textDocument/completion", at(6, col(6, `add"`)+1), nil))
	if !strings.Contains(res, `"label":"add"`) || !strings.Contains(res, "the page script's function") {
		t.Errorf("handler completion: %s", res)
	}
}

// Inside a page's script (#147): what it has in scope, ctx's members
// in a function the template calls, a ref's .value, hover on a Go
// handler, and a ctx member that doesn't exist.
func TestLSPPageScriptBody(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "resources", "views", "live")
	os.MkdirAll(dir, 0o755)
	os.WriteFile(filepath.Join(root, "go.mod"), []byte("module app\n"), 0o644)
	os.WriteFile(filepath.Join(dir, "orders.go"), []byte(`package live

import "context"

type Orders struct {
	Notice string
	Secret string `+"`json:\"-\"`"+`
}

// Place places the order.
func (p *Orders) Place(ctx context.Context, f struct{ Product string }) error { return nil }
`), 0o644)
	c := start(t, root)
	uri := pathURI(filepath.Join(dir, "orders.html"))
	lines := []string{
		`<script setup>`, // 0
		`  const open = ref(false)`,
		`  async function place(ctx) { const r = await Place(ctx); ctx.form.reset(); ctx.fo; ctx.nope }`, // 2
		`  function pick(e) { e.target }`, // 3
		`  open.va`,                       // 4
		`  `,                              // 5
		`</script>`,
		`<form @submit="place"><button @click="pick">p</button></form>`,
	}
	text := strings.Join(lines, "\n")
	var notes []map[string]any
	c.notify("textDocument/didOpen", map[string]any{"textDocument": map[string]any{"uri": uri, "languageId": "html", "version": 1, "text": text}})
	at := func(line, col int) map[string]any {
		return map[string]any{"textDocument": map[string]any{"uri": uri}, "position": position{line, col}}
	}
	col := func(line int, s string) int { return strings.Index(lines[line], s) }

	res := string(c.call("textDocument/completion", at(2, col(2, "ctx.fo")+6), &notes))
	for _, want := range []string{`"label":"event"`, `"label":"form"`, `"label":"fields"`, `"label":"value"`, `"label":"el"`} {
		if !strings.Contains(res, want) {
			t.Errorf("ctx completion lacks %s: %s", want, res)
		}
	}
	res = string(c.call("textDocument/completion", at(5, 2), nil))
	for _, want := range []string{`"label":"ref"`, `"label":"computed"`, `"label":"Place"`, `"label":"Notice"`, `"label":"open"`, `"label":"place"`} {
		if !strings.Contains(res, want) {
			t.Errorf("scope completion lacks %s: %s", want, res)
		}
	}
	for _, bad := range []string{`"label":"Secret"`, `"label":"props"`, `"label":"push"`} {
		if strings.Contains(res, bad) {
			t.Errorf("scope completion has %s: %s", bad, res)
		}
	}
	if res = string(c.call("textDocument/completion", at(4, col(4, "va")+2), nil)); !strings.Contains(res, `"label":"value"`) {
		t.Errorf("a ref's .value: %s", res)
	}
	if res = string(c.call("textDocument/hover", at(2, col(2, "Place(")+1), nil)); !strings.Contains(res, "Place places the order") || !strings.Contains(res, "resolves to") {
		t.Errorf("hover on a Go handler: %s", res)
	}
	if res = string(c.call("textDocument/hover", at(2, col(2, "ctx.form")+5), nil)); !strings.Contains(res, "HTMLFormElement") {
		t.Errorf("hover on ctx.form: %s", res)
	}
	diags := fmt.Sprint(notes)
	for _, want := range []string{"ctx.nope: ctx has no nope", "e.target: ctx has no target"} {
		if !strings.Contains(diags, want) {
			t.Errorf("missing %q in %s", want, diags)
		}
	}
	if strings.Contains(diags, "ctx.form:") {
		t.Errorf("ctx.form reported: %s", diags)
	}
}

// A co-located page (a live component beside its Go file) whose setup is
// a browser script gets the page script's scope, not a component's.
func TestLSPColocatedPageScript(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "handlers", "pages", "basket")
	os.MkdirAll(dir, 0o755)
	os.WriteFile(filepath.Join(root, "go.mod"), []byte("module app\n\nrequire github.com/liveforge/laravel-go-liveview v0.21.1\n"), 0o644)
	os.WriteFile(filepath.Join(dir, "basket.go"), []byte(`package basket

import (
	"context"

	live "github.com/liveforge/laravel-go-liveview"
)

type Basket struct {
	live.LiveComponent
	Items []string
}

func (b *Basket) Place(ctx context.Context, f struct{ Item string }) error { return nil }

var _ = live.Register[Basket]()
`), 0o644)
	c := start(t, root)
	uri := pathURI(filepath.Join(dir, "basket.html"))
	lines := []string{
		`<script setup>`,
		`  const open = ref(false)`,
		`  `, // 2
		`</script>`,
		`<main><button @click="open = true">o</button></main>`,
	}
	c.notify("textDocument/didOpen", map[string]any{"textDocument": map[string]any{"uri": uri, "languageId": "html", "version": 1, "text": strings.Join(lines, "\n")}})
	res := string(c.call("textDocument/completion", map[string]any{"textDocument": map[string]any{"uri": uri}, "position": position{2, 2}}, nil))
	for _, want := range []string{`"label":"ref"`, `"label":"Place"`, `"label":"open"`} {
		if !strings.Contains(res, want) {
			t.Errorf("lacks %s: %s", want, res)
		}
	}
	if strings.Contains(res, `"label":"props"`) {
		t.Errorf("a component's scope: %s", res)
	}
}
