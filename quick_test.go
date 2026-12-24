package live

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"strings"
	"sync/atomic"
	"testing"
	"testing/fstest"
	"time"
)

type pickRow struct {
	ID    int
	Label string
}

type pick struct {
	Selected, Count int
	Kind            string
	Rows            []pickRow
}

func (p *pick) Select(ctx context.Context, id int) { p.Selected, p.Count = id, p.Count+1 }
func (p *pick) Add(ctx context.Context)            { p.Count++ }
func (p *pick) Name(ctx context.Context)           { p.Rows[1].Label, p.Selected = "renamed", 2 }

func newPick(n int) *pick {
	p := &pick{}
	for i := 1; i <= n; i++ {
		p.Rows = append(p.Rows, pickRow{i, fmt.Sprint("row ", i)})
	}
	return p
}

// A row that only asks whether it is the selected one is drawn again when
// its answer changes, not whenever the selection does.
func TestRowsComparedWithTheSelectedOne(t *testing.T) {
	defer func(v bool) { verifyTracking = v }(verifyTracking)
	for name, row := range map[string]string{
		"ternary":  `<li id="r{{ r.ID }}" class="{{ r.ID == Selected ? "sel" : "" }}">{{ drawn(r.Label) }}</li>`,
		"not":      `<li id="r{{ r.ID }}">{{ if r.ID != Selected }}-{{ end }}{{ drawn(r.Label) }}</li>`,
		"template": `<li id="r{{$r.ID}}">{{if eq $r.ID $.Selected}}sel{{end}}{{drawn $r.Label}}</li>`,
	} {
		t.Run(name, func(t *testing.T) {
			draws := 0
			src := `<ul>{{ for _, r := range Rows }}` + row + `{{ end }}</ul>`
			if name == "template" {
				src = `<ul>{{range $_, $r := .Rows}}` + row + `{{end}}</ul>`
			}
			src += `<b @click="Select(1)"></b><b @click="Name"></b>`
			e, err := New(Config{Templates: fstest.MapFS{"pick.html": {Data: []byte(src)}},
				PureFuncs: map[string]any{"drawn": func(s string) string { draws++; return s }}})
			if err != nil {
				t.Fatal(err)
			}
			s, _ := newSession(e, newPick(50))
			s.Render()
			choose := func(id, want int) {
				t.Helper()
				verifyTracking = false
				draws = 0
				if p := s.Event(context.Background(), "Select", map[string]any{"$args": []any{float64(id)}}); p.Error != "" {
					t.Fatal(p.Error)
				}
				if draws != want {
					t.Errorf("selecting %d drew %d rows, want %d", id, draws, want)
				}
				verifyTracking = true // and what is held is what a full render draws
				if p := s.Event(context.Background(), "Select", map[string]any{"$args": []any{float64(id)}}); p.Error != "" {
					t.Fatal(p.Error)
				}
			}
			choose(7, 1)
			choose(9, 2)
			choose(99, 1)
			if p := s.Event(context.Background(), "Name", nil); p.Error != "" || len(p.Trees) != 1 {
				t.Errorf("a changed label: %+v", p)
			}
		})
	}
}

// What eq can't tell from the values alone, their values decide.
func TestComparisonsOfOtherKinds(t *testing.T) {
	type odd struct {
		Any  any
		F, G float64
		N    int
	}
	e, err := New(Config{Templates: fstest.MapFS{"odd.html": {Data: []byte(
		`{{if eq .Any .N}}a{{end}}{{if eq .F .G}}f{{end}}{{if and (eq .F .G) (eq .N .N)}}n{{end}}`)}}})
	if err != nil {
		t.Fatal(err)
	}
	p := &odd{Any: 1, N: 1}
	s, _ := newSession(e, p)
	for i := range 4 { // verifyTracking checks each against a full render
		p.F, p.N, p.Any = float64(i%2), i%2, i%3
		if out := s.Render(); out.Error != "" {
			t.Fatal(out.Error)
		}
	}
}

// The first message doesn't wait for the join: whichever comes first joins.
func TestFirstMessageJoins(t *testing.T) {
	e, err := New(Config{Templates: fstest.MapFS{"pick.html": {Data: []byte(`<p>{{ Count }}</p><b @click="Add"></b>`)}}})
	if err != nil {
		t.Fatal(err)
	}
	join := clientMsg{T: "join", K: "key"}
	add := clientMsg{T: "event", Name: "Add", Ref: 1, K: "key", J: true}
	kinds := func(msgs []serverMsg) (s string) {
		for _, m := range msgs {
			s += fmt.Sprint(m.T, m.Ref, " ")
		}
		return s
	}

	srv, at, _ := liveServer(t, e, func() any { return &pick{} })
	if got := kinds(postMsg(t, srv, at, add)); got != "render0 ok1 " {
		t.Fatalf("an event before its join: %s", got)
	}
	if got := postMsg(t, srv, at, join); kinds(got) != "render0 " {
		t.Fatalf("the join after it: %s", kinds(got))
	}
	// Its reply was lost: it is sent again, and doesn't run again.
	if got := kinds(postMsg(t, srv, at, add)); got != "render0 ok1 " {
		t.Fatalf("the event again: %s", got)
	}
	b, _ := json.Marshal(postMsg(t, srv, at, join))
	if !strings.Contains(string(b), `"1"`) || strings.Contains(string(b), `"2"`) {
		t.Errorf("the count after one click: %s", b)
	}

	srv, at, _ = liveServer(t, e, func() any { return &pick{} })
	postMsg(t, srv, at, join)
	if got := kinds(postMsg(t, srv, at, add)); got != "ok1 " {
		t.Errorf("an event after its join: %s", got)
	}
}

// live.js comes first, and the page's script is fetched along with it.
func TestScriptsLoadWithThePage(t *testing.T) {
	e, err := New(Config{Templates: fstest.MapFS{"pick.html": {Data: []byte("<script setup>\nconst n = ref(0)\n</script>\n<p>{{ n }}</p>")}},
		Nonce: func(*http.Request) string { return "n0nce" }})
	if err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	e.Page(func() any { return &pick{} }).ServeHTTP(rec, httptest.NewRequest("GET", "/", nil))
	body := rec.Body.String()
	at := -1
	for _, want := range []string{`/_live/live.js?v=`, `/_live/components.js?v=`, `<link rel="modulepreload" href="/_live/c/page:pick.js?v=` + e.bundle().hashes["page:pick"] + `" nonce="n0nce">`} {
		i := strings.Index(body, want)
		if i < at {
			t.Fatalf("%s isn't there, or in its place:\n%s", want, body)
		}
		at = i
	}
}

// In a browser: a click made while the join is under way is sent at once
// and counted once, and choosing a row changes that row alone.
func TestQuickFirstClickAndRowsInBrowser(t *testing.T) {
	chrome := chromePath()
	if chrome == "" {
		t.Skip("no Chrome or Chromium")
	}
	const page = `<b id="add" @click="Add">{{ Count }}</b>
<ul>{{ for _, r := range Rows }}<li id="r{{ r.ID }}" class="{{ r.ID == Selected ? "sel" : "" }}"><i @click="Select(r.ID)">{{ r.Label }}</i></li>{{ end }}</ul>
<script inline>
const until = async (f) => { while (!f()) await new Promise(r => setTimeout(r, 5)); };
addEventListener("load", async () => {
  const add = document.querySelector("#add"), row = (n) => document.querySelector("#r" + n);
  add.click();
  await until(() => add.textContent === "1");
  row(3).setAttribute("data-mine", ""); // a patch of the whole list would take it off
  row(5).querySelector("i").click();
  await until(() => row(5).className === "sel");
  row(7).querySelector("i").click();
  await until(() => row(7).className === "sel");
  const ok = document.querySelectorAll(".sel").length === 1 && row(3).hasAttribute("data-mine") && add.textContent === "1";
  document.body.setAttribute("data-test", ok ? "passed" : "failed: " + document.querySelector("ul").outerHTML);
});
</script>`
	e, err := New(Config{Transport: "http", Templates: fstest.MapFS{"rows.html": {Data: []byte(page)}}})
	if err != nil {
		t.Fatal(err)
	}
	var joined, early atomic.Bool
	live := e.Runtime()
	mux := http.NewServeMux()
	mux.HandleFunc("/_live/", func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "POST" {
			b, _ := io.ReadAll(r.Body)
			r.Body = io.NopCloser(bytes.NewReader(b))
			var m clientMsg
			_ = json.Unmarshal(b, &m)
			if m.T == "join" {
				live.ServeHTTP(w, r)
				time.Sleep(300 * time.Millisecond) // its reply is slow
				joined.Store(true)
				return
			}
			if m.Name == "Add" && !joined.Load() {
				early.Store(true)
			}
		}
		live.ServeHTTP(w, r)
	})
	mux.Handle("GET /{$}", e.Page(func() any { return &rows{*newPick(200)} }))
	srv := httptest.NewServer(mux)
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, chrome, "--headless=new", "--disable-gpu", "--user-data-dir="+t.TempDir(), "--virtual-time-budget=8000", "--dump-dom", srv.URL).CombinedOutput()
	if err != nil || !strings.Contains(string(out), `data-test="passed"`) {
		t.Fatalf("Chrome: %v\n%s", err, out)
	}
	if !early.Load() {
		t.Error("the click waited for the join's reply")
	}
}

type rows struct{ pick }

func (p *rows) Select(ctx context.Context, id int) { p.Selected = id }
