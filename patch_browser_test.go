package live

import (
	"context"
	"fmt"
	"io"
	"math/rand"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
	"time"
)

type patchRow struct {
	ID   int
	Name string
	On   bool
	Tags []string
}

type patchesPage struct {
	N     int
	Title string
	Open  bool
	Kind  int
	Class string
	Rows  []patchRow // no ids in their markup
	Keyed []patchRow
	Box   string
	rnd   *rand.Rand
	next  int
}

type PatchBox struct {
	LiveComponent
	Label string
	Many  []patchRow
	Hits  int
}

func (b *PatchBox) Hit(ctx context.Context) { b.Hits++ }

var _ = Register[PatchBox]()

func (*patchesPage) Template() string { return "patches" }
func (p *patchesPage) Mount(ctx context.Context) error {
	p.rnd = rand.New(rand.NewSource(7))
	p.Title, p.Class, p.Box = "first", "a", "box"
	for range 12 {
		p.Rows, p.Keyed = append(p.Rows, p.row()), append(p.Keyed, p.row())
	}
	return nil
}

func (p *patchesPage) row() patchRow {
	p.next++
	return patchRow{ID: p.next, Name: fmt.Sprintf("row <%d> & \"co\"", p.next), On: p.rnd.Intn(2) == 0, Tags: make([]string, p.rnd.Intn(3))}
}

func (p *patchesPage) some(rows []patchRow) []patchRow {
	rows = slices.Clone(rows)
	at := p.rnd.Intn(len(rows) + 1)
	switch p.rnd.Intn(5) {
	case 0:
		return slices.Insert(rows, at, p.row())
	case 1:
		if len(rows) > 4 && at < len(rows) {
			return slices.Delete(rows, at, at+1)
		}
	case 2:
		if at < len(rows) {
			r := rows[at]
			return slices.Insert(slices.Delete(rows, at, at+1), p.rnd.Intn(len(rows)), r)
		}
	case 3:
		if at < len(rows) {
			rows[at].On = !rows[at].On
		}
	case 4:
		if at < len(rows) {
			rows[at].Name += "!"
		}
	}
	return rows
}

// Step changes one or two things on the page.
func (p *patchesPage) Step(ctx context.Context) error {
	p.N++
	for range 1 + p.rnd.Intn(2) {
		switch p.rnd.Intn(8) {
		case 0:
			p.Title = fmt.Sprint("title ", p.N, " <b>&</b>")
		case 1:
			p.Open = !p.Open
		case 2:
			p.Kind = p.rnd.Intn(3)
		case 3:
			p.Class = fmt.Sprint("c", p.rnd.Intn(5))
		case 4, 5:
			p.Rows = p.some(p.Rows)
		case 6:
			p.Keyed = p.some(p.Keyed)
		case 7:
			p.Box = fmt.Sprint("box ", p.N)
		}
	}
	return nil
}

// A smaller patch leaves the document as drawing the whole page again
// would: after each of many changes, with what scripts and the user did in
// between, it is the markup of the trees.
func TestSmallPatchesInABrowser(t *testing.T) {
	chrome := chromePath()
	if chrome == "" {
		t.Skip("no Chrome or Chromium")
	}
	pad := strings.Repeat(`<i class="pad">text</i>`, 20)
	fsys := fstest.MapFS{
		"components/patch_box.html": {Data: []byte(`<section><h2>{{ Label }}</h2><button class="hit" @click="Hit">{{ Hits }}</button><p :for="_, r := range Many">{{ r.Name }}` + pad + `</p></section>`)},
		"patches.html": {Data: []byte(`<script setup>import PatchBox from "./components/patch_box"</script>
<main class="{{ Class }} x" title="{{ Title }}">
text {{ Title }} more <b>{{ N }}</b> and <!-- a > comment --> {{ Class }}
<button id="step" @click="Step">step</button>
<div :if="Open">open {{ Title }}<input name="in" value="{{ Kind }}"></div>
<div class="still">after it<input id="typed" name="typed" value="v"><span>` + pad + `</span></div>
<table><tr :for="_, r := range Rows"><td>{{ r.Name }}</td><td class="{{ r.On ? "on" : "off" }}"><em :if="r.On">on</em> <s :for="range r.Tags">t</s></td><td>` + pad + `</td></tr></table>
<ul><li :for="_, r := range Keyed" id="k{{ r.ID }}">{{ r.Name }}<u :if="r.On">{{ Kind }}</u>` + pad + `</li></ul>
<p :if="Kind == 0">zero</p><h3 :else-if="Kind == 1">one {{ N }}</h3><svg :else viewBox="0 0 1 1"><path d="M0 0"/><g><path d="M1 1" class="{{ Class }}"/></g></svg>
<select name="sel"><option :for="_, r := range Rows" value="{{ r.ID }}">{{ r.Name }}</option></select>
<textarea name="ta">{{ Title }}</textarea>
<PatchBox :label="Box" :many="Keyed" />
tail {{ Kind }}
</main>
<script inline>
(async () => {
  const sleep = (ms) => new Promise((r) => setTimeout(r, ms));
  const out = [], q = (s) => document.querySelector(s);
  for (let i = 0; i < 50 && !q("[data-lv-root].lv-connected"); i++) await sleep(100);
  await sleep(200);
  const root = q("[data-lv-root]");
  // What the trees say, as live.js writes them.
  const html = (n) => {
    const st = root.lvTrees;
    if (typeof n === "string") return n;
    if (n.html != null) return n.html;
    if (n.ref != null) return html(st.trees[n.ref]);
    if (n.c) return n.c.map(html).join("");
    return n.s.map((s, i) => s + (i < n.d.length ? html(n.d[i]) : "")).join("");
  };
  let parsed = 0;
  const set = Object.getOwnPropertyDescriptor(Element.prototype, "innerHTML");
  Object.defineProperty(Element.prototype, "innerHTML", { ...set, set(v) { parsed += v.length; set.set.call(this, v); } });
  const check = (what) => {
    const t = document.createElement("template");
    const all = html({ ref: "c0" });
    set.set.call(t, all);
    const a = root.innerHTML, b = t.innerHTML;
    if (a !== b) {
      let i = 0;
      while (a[i] === b[i]) i++;
      out.push(what + ": page " + a.slice(i - 60, i + 60) + " WANT " + b.slice(i - 60, i + 60));
    }
    for (const f of root.querySelectorAll("input,textarea")) if (f.value !== f.defaultValue) out.push(what + ": " + f.name + " is " + f.value);
    return all.length;
  };
  // Scripts and the user change things in between.
  const meddle = [
    () => q("main .still").classList.add("mine"),
    () => q("table tr").remove(),
    () => q("ul").prepend(document.createElement("hr")),
    () => q("#typed").value = "typed",
    () => q("main").firstChild.nodeValue = "mine",
    () => q("ul li").title = "mine",
  ];
  check("first");
  let small = 0, first = 0;
  for (let i = 1; i <= 220 && out.length < 5; i++) {
    const bad = i % 9 === 0 && meddle[(i / 9) % meddle.length];
    if (bad) bad();
    const was = q("main > b").textContent;
    parsed = 0;
    q("#step").click();
    for (let j = 0; j < 400 && q("main > b").textContent === was; j++) await sleep(5);
    await sleep(0);
    const size = check("step " + i + (bad ? " after " + bad : ""));
    if (parsed < size / 2) small++;
    if (i % 20 === 0) {
      const hits = q(".hit").textContent;
      q(".hit").click();
      for (let j = 0; j < 400 && q(".hit").textContent === hits; j++) await sleep(5);
      await sleep(0);
      check("hit " + i);
    }
  }
  fetch("/result", { method: "POST", body: "small " + small + "\n" + out.join("\n") });
})();
</script>`)},
	}
	e, err := New(Config{Templates: fsys, EventRate: -1})
	if err != nil {
		t.Fatal(err)
	}
	result := make(chan string, 1)
	mux := http.NewServeMux()
	mux.HandleFunc("POST /result", func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		result <- string(b)
	})
	mux.Handle("/", e.Page(func() any { return &patchesPage{} }))
	mux.Handle("/_live/", e.Runtime())
	srv := httptest.NewServer(mux)
	defer srv.Close()
	got := ""
	for try := 0; try < 2 && got == ""; try++ { // Chrome itself doesn't always start
		ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
		dir, err := os.MkdirTemp("", "patches") // not TempDir, which fails the test when Chrome still writes in it
		if err != nil {
			t.Fatal(err)
		}
		cmd := exec.CommandContext(ctx, chrome, "--headless=new", "--disable-gpu", "--no-sandbox", "--no-first-run", "--user-data-dir="+dir, "--remote-debugging-port=0", srv.URL)
		if err := cmd.Start(); err != nil {
			cancel()
			t.Fatal(err)
		}
		select {
		case got = <-result:
		case <-ctx.Done():
		}
		cancel()
		cmd.Wait()
		for range 20 {
			if os.RemoveAll(dir) == nil {
				break
			}
			time.Sleep(100 * time.Millisecond)
		}
	}
	if got == "" {
		t.Fatal("no result")
	}
	var small int
	fmt.Sscanf(got, "small %d", &small)
	if _, bad, _ := strings.Cut(strings.TrimSpace(got), "\n"); bad != "" {
		t.Errorf("the page differs:\n%s", bad)
	}
	t.Logf("%d of 220 steps parsed less than half the page", small)
	if small < 100 {
		t.Errorf("only %d of 220 steps were small patches", small)
	}
}
