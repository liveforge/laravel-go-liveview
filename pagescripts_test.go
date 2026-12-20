package live

import (
	"context"
	"strings"
	"testing"
	"testing/fstest"
)

type scriptPage struct {
	Notice string
	Open   bool
	Secret string `live:"-"`
	Rows   []Order
}

func (p *scriptPage) Template() string                           { return "script" }
func (p *scriptPage) Save(ctx context.Context, n int) error      { return nil }
func (p *scriptPage) Load(ctx context.Context) error             { return nil }
func (p *scriptPage) Count() int                                 { return len(p.Rows) }
func (p *scriptPage) Fail(ctx context.Context, x string) error   { return nil }
func (p *scriptPage) Unrelated(ctx context.Context) (int, error) { return 0, nil }

// loadScript loads a page with setup and body, and checks it against
// scriptPage, as Page does.
func loadScript(t *testing.T, setup, body string) (*Engine, error) {
	t.Helper()
	fsys := fstest.MapFS{"script.html": {Data: []byte("<script setup>\n" + setup + "\n</script>\n<main>" + body + "</main>")}}
	e, err := New(Config{Templates: fsys, Dev: true})
	if err != nil {
		return nil, err
	}
	if err := e.checkHandlers(&scriptPage{}); err != nil {
		return e, err
	}
	e.brokenMu.Lock()
	defer e.brokenMu.Unlock()
	return e, e.broken["script"]
}

func TestPageScriptMistakes(t *testing.T) {
	for _, c := range []struct{ setup, body, want string }{
		{`const n = ref(Count())`, ``, `const n = ref(Count()): the server draws the first paint with its value, so it starts as a literal`},
		{`const Open = ref(false)`, ``, `Open: a page script's names are lowercase`},
		{`const open = ref(false)`, ``, `open: scriptPage.Open holds it in Go now; drop the ref from the script and write Open in the template`},
		{`const busy = ref(false)`, `<p :else-if="busy">x</p>`, `:else-if reads a script value`},
		{`const busy = ref(false)`, `<input v-model="Notice">`, `v-model="Notice": name a ref of the script`},
		{`const busy = ref(false)`, `<button @click="sav">x</button>`, `the script has no function sav`},
		{`const busy = ref(false)`, `<button @click="busy = Notice">x</button>`, `reads Notice, which the browser doesn't have; write a function in the script, or call a Go method`},
		{`const busy = ref(false)` + "\n" + `const t = computed(() => { return busy.value })`, `<p>{{ t }}</p>`, `computed t has a block body, which the server can't draw`},
		{`const busy = ref(false)` + "\n" + `const t = computed(() => busy.value?.x)`, `<p>{{ t }}</p>`, `"?." isn't in the expressions the server draws`},
		{`const url = ref("")`, `<a :onclick="url">x</a>`, `:onclick: an event handler attribute isn't bound to a value`},
		{`const busy = ref(false)` + "\n" + `function f() { return Secret }`, ``, `the script reads scriptPage.Secret, which is live:"-" (kept from the browser)`},
		{`function f() { return Nope }`, ``, `the script reads Nope, which scriptPage has no field Nope for`},
		{`function f() { return Delete(1) }`, ``, `scriptPage has no method Delete`},
		{`function f() { return Count() }`, ``, `Count is not an event handler`}, // only handlers are the browser's to call
		{`const a = ref(1)` + "\n" + `const a = ref(2)`, ``, `a is declared twice`},
	} {
		_, err := loadScript(t, c.setup, c.body)
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s | %s:\n  want %q\n  got %v", c.setup, c.body, c.want, err)
		}
	}
}

// What the server draws first, and what it marks for the browser.
func TestPageScriptFirstPaint(t *testing.T) {
	e, err := loadScript(t, `
  const busy = ref(true)
  const n = ref(2)
  const items = ref(["a", 'b'])
  const label = computed(() => busy.value ? 'Saving' : "Save")
  function go(x) { console.log(x) }
  async function save() { await Save(n.value); console.log(Rows.length, Count) }`,
		`<p>{{ label }}|{{ n * 2 }}|{{ len(items) }}|{{ Notice }}</p>
<button @click="go(Notice)">g</button><button @click="busy = !busy">t</button>
<i :if="busy" :class="{ on: busy, big: n > 1 }" class="x">b</i><i :else>idle</i>
<a :href="label">l</a>`)
	if err != nil {
		t.Fatal(err)
	}
	page := &scriptPage{Notice: "hi", Rows: []Order{{1, "5"}}}
	s, _ := newSession(e, page)
	out, err := s.renderRoot(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		`data-lv-page="page:script"`,
		`data-lv-refs="{&#34;busy&#34;:true,&#34;items&#34;:[&#34;a&#34;,&#34;b&#34;],&#34;n&#34;:2}"`,
		`data-lv-fields="{&#34;Count&#34;:1,&#34;Rows&#34;:[{&#34;ID&#34;:1,&#34;Total&#34;:&#34;5&#34;}]}"`,
		`<lv-t n="0">Saving</lv-t>|<lv-t n="1">4</lv-t>|2|hi`, // len() and Notice: the server's
		`lv-click="$s:go" lv-click-args="[&#34;hi&#34;]"`,     // arguments the server works out
		`lv-click="$h:0"`,
		`data-lv-show="2"  class="x on big" data-lv-b="class*:3">b</i>`,
		`data-lv-show="4" hidden>idle</i>`,
		`href="Saving" data-lv-b="href:5"`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %s in\n%s", want, out)
		}
	}
	mod := e.bundle().modules["page:script"]
	for _, want := range []string{
		`let Rows = lv.field("Rows");`, `const Save = (...args) => lv.go("Save", args);`, `let Count = lv.field("Count");`,
		`return { busy, go, items, label, n, save };`,
		`(s, $event, lv) => { s.busy.value = !lv.u(s.busy); }`,
	} {
		if !strings.Contains(mod, want) {
			t.Errorf("module lacks %s:\n%s", want, mod)
		}
	}
}

// The mirror takes what the browser sends of the script's refs only,
// and what Go sets goes back with the reply.
func TestPageScriptMirror(t *testing.T) {
	e, err := loadScript(t, `const n = ref(1)`+"\n"+`const big = ref("")`, `<p>{{ n }}</p>`)
	if err != nil {
		t.Fatal(err)
	}
	page := &scriptPage{}
	s, _ := newSession(e, page)
	s.Render()
	if p := s.Event(context.Background(), refsEvent, map[string]any{"n": 5.0}); p.Error != "" {
		t.Fatal(p.Error)
	}
	if out, _ := s.renderRoot(context.Background()); !strings.Contains(out, `<lv-t n="0">5</lv-t>`) {
		t.Errorf("the mirror isn't drawn: %s", out)
	}
	for args, want := range map[string]map[string]any{
		`the page's script has no ref "Notice"`: {"Notice": "x"},
		`ref "big" is too big`:                  {"big": strings.Repeat("x", maxRefBytes)},
	} {
		if p := s.Event(context.Background(), refsEvent, want); !strings.Contains(p.Error, args) {
			t.Errorf("want %q, got %q", args, p.Error)
		}
	}
	if page.Notice != "" {
		t.Error("$refs wrote a field")
	}
	ctx := context.WithValue(context.Background(), sessionKey{}, s)
	if Ref[int](ctx, "n") != 5 {
		t.Errorf("Ref: %v", Ref[int](ctx, "n"))
	}
	SetRef(ctx, "n", 7)
	if out := s.takeRefsOut(); out["n"] != 7 {
		t.Errorf("refs out: %v", out)
	}
}
