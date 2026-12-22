package live

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"reflect"
	"regexp"
	"strings"
	"testing"
	"time"
)

// ShellLayout is a live layout: its own state and events, a live
// component inside it, a message it listens for, a form.
type ShellLayout struct {
	LiveComponent
	Open     State[bool]
	Unread   int
	Mounts   int
	Moves    int
	Query    string
	URL      *url.URL
	Children Node
}

type shellPing struct{ N int }

func (l *ShellLayout) Mount(context.Context) error { l.Mounts++; return nil }
func (l *ShellLayout) Update(context.Context)      { l.Moves++ }
func (l *ShellLayout) Connected(ctx context.Context) error {
	l.Unread = 1
	Listen(ctx, "shell", func(ctx context.Context, p shellPing) error { l.Unread += p.N; return nil })
	return nil
}
func (l *ShellLayout) Toggle(context.Context) error { l.Open.Set(!l.Open.Get()); return nil }
func (l *ShellLayout) Break(context.Context) error  { return errors.New("broken") }
func (l *ShellLayout) Search(ctx context.Context, f struct{ Q string }) error {
	if f.Q == "" {
		return Invalid("q", "Type something")
	}
	l.Query = f.Q
	return nil
}

// ShellBell is a live component inside the layout.
type ShellBell struct {
	LiveComponent
	N int
}

func (b *ShellBell) Ring(context.Context) error { b.N++; return nil }

// OtherLayout is another live layout.
type OtherLayout struct {
	LiveComponent
	On bool
}

func (l *OtherLayout) Toggle(context.Context) error { l.On = !l.On; return nil }

var (
	_ = Register[ShellLayout]()
	_ = Register[ShellBell]()
	_ = Register[OtherLayout]()
)

type shellPage struct{ N int }

func (*shellPage) Template() string            { return "shell_one" }
func (*shellPage) Title() string               { return "One" }
func (p *shellPage) Add(context.Context) error { p.N++; return nil }

type shellNext struct{ N int }

func (*shellNext) Template() string { return "shell_two" }

type shellOther struct{ N int }

func (*shellOther) Template() string { return "shell_other" }

// shellPlain is a page with no connection of its own.
type shellPlain struct{ Component }

func (*shellPlain) Template() string { return "shell_plain" }

var shellFiles = map[string]string{
	"shell_layout.html": `<script setup>import ShellBell from "./shell_bell"</script>
<!doctype html><html><head><title>{{ Title }} · Shell</title></head><body class="desk">
<nav class='{{ Open ? "open" : "shut" }}'><button id="toggle" @click="Toggle">menu</button><i id="unread">{{ Unread }}</i><b id="at">{{ URL.Path }}</b></nav>
<form id="find" @submit="Search"><input name="q"><em>{{ error("q") }}</em></form><u id="found">{{ Query }}</u><s id="counts">{{ Mounts }}/{{ Moves }}</s>
<ShellBell />
<main>{{ Children }}</main></body></html>`,
	"shell_bell.html":   `<button id="bell" @click="Ring">{{ N }}</button>`,
	"other_layout.html": `<!doctype html><html><head><title>{{ Title }}</title></head><body><aside>{{ On }}</aside>{{ Children }}</body></html>`,
	"shell_one.html":    `<script setup>import ShellLayout from "./shell_layout"</script><ShellLayout><button id="add" @click="Add">{{ N }}</button><form @submit="Add"><input name="draft"></form></ShellLayout>`,
	"shell_two.html":    `<script setup>import ShellLayout from "./shell_layout"</script><ShellLayout title="Two"><p>two</p></ShellLayout>`,
	"shell_other.html":  `<script setup>import OtherLayout from "./other_layout"</script><OtherLayout><p>other</p></OtherLayout>`,
	"shell_plain.html":  `<script setup>import ShellLayout from "./shell_layout"</script><ShellLayout title="Plain"><p>plain</p></ShellLayout>`,
}

// shell is a browser on the test app: the page's session, and the layout
// text it holds.
type shell struct {
	t    *testing.T
	e    *Engine
	mux  *http.ServeMux
	seen *httptest.ResponseRecorder
	doc  string
	s    *Session
	key  string
	text string
}

func openShell(t *testing.T, path string) *shell {
	t.Helper()
	e, err := engineWith(t, shellFiles)
	if err != nil {
		t.Fatal(err)
	}
	b := &shell{t: t, e: e, mux: shellMux(e)}
	b.seen = httptest.NewRecorder()
	b.mux.ServeHTTP(b.seen, httptest.NewRequest("GET", path, nil))
	b.doc = b.seen.Body.String()
	m := regexp.MustCompile(`data-lv-session="([^"]+)"`).FindStringSubmatch(b.doc)
	if m == nil {
		t.Fatalf("no session: %d %s", b.seen.Code, b.doc)
	}
	b.s = pendingOf(e, m[1])
	b.s.Render()
	// As a joining browser does, before anything is clicked.
	p, ok := b.s.connected(context.Background())
	if !ok || p.Layout == nil || p.Layout.Text == "" || len(p.Layout.Was) == 0 {
		t.Fatalf("Connected: %v %+v", ok, p)
	}
	b.take(p)
	t.Cleanup(func() { hub.drop(b.s, nil) })
	return b
}

func shellMux(e *Engine) *http.ServeMux {
	mux := http.NewServeMux()
	mux.Handle("/_live/", e.Runtime())
	mux.Handle("GET /{$}", e.Page(Proto(&shellPage{})))
	mux.Handle("GET /two", e.Page(Proto(&shellNext{})))
	mux.Handle("GET /other", e.Page(Proto(&shellOther{})))
	mux.Handle("GET /plain", e.Page(Proto(&shellPlain{})))
	return mux
}

func (b *shell) take(p Patch) Patch {
	b.t.Helper()
	if c := p.Layout; c != nil {
		switch {
		case c.Text != "":
			b.text = c.Text
		case c.Base != b.key:
			b.t.Fatalf("a change to %q, the browser holds %q", c.Base, b.key)
		default:
			b.text = applySteps(b.text, c.Ops)
		}
		b.key = c.Key
	}
	return p
}

func (b *shell) event(cid, name string, args map[string]any) Patch {
	b.t.Helper()
	p := b.take(b.s.ComponentEvent(context.Background(), cid, name, args))
	if p.Error != "" {
		b.t.Fatalf("%s: %s", name, p.Error)
	}
	return p
}

func (b *shell) goTo(path string) navReply {
	b.t.Helper()
	r := sameBrowser(httptest.NewRequest("GET", path, nil), b.seen)
	r.Header.Set("X-Live-Navigate", "1")
	r.Header.Set("X-Live-Session", b.s.id)
	r.Header.Set("X-Live-Layout", b.key)
	w := httptest.NewRecorder()
	b.mux.ServeHTTP(w, r)
	var nav navReply
	if err := json.Unmarshal(w.Body.Bytes(), &nav); err != nil {
		b.t.Fatal(err, w.Body)
	}
	if nav.Text != "" {
		b.text = nav.Text
	} else if nav.Ops != nil {
		b.text = applySteps(b.text, nav.Ops)
	}
	b.key = nav.Layout
	return nav
}

func (b *shell) shows(want ...string) {
	b.t.Helper()
	for _, w := range want {
		if !strings.Contains(b.text, w) {
			b.t.Fatalf("the layout lacks %q:\n%s", w, b.text)
		}
	}
}

// A layout's event draws the layout alone, keeps its state from page to
// page, and leaves the page's trees as they were.
func TestLiveLayout(t *testing.T) {
	b := openShell(t, "/")
	for _, want := range []string{`<body data-lv-layout="layout1" class="desk">`, "<title>One · Shell</title>", `<nav class='shut'>`, `<b id="at">/</b>`, `data-lv-c="l2"`} {
		if strings.Count(b.doc, want) != 1 {
			t.Fatalf("want %q once in %s", want, b.doc)
		}
	}
	first := b.event("layout1", "Toggle", nil)
	if len(first.Trees) != 0 || first.Layout == nil || first.Layout.Base == "" {
		t.Fatalf("%+v", first)
	}
	b.shows(`<nav class='open'>`, "\x00")
	b.event("", "Add", nil)
	if p := b.event("l2", "Ring", nil); p.Layout == nil || p.Layout.Base == "" || size(p.Layout.Ops) > 400 {
		t.Fatalf("a small change: %+v", p.Layout)
	}
	b.shows(`>1</button>`, `<nav class='open'>`)
	if b.s.page.(*shellPage).N != 1 {
		t.Fatal("the page's event")
	}

	nav := b.goTo("/two")
	if nav.Patch == nil || nav.Title != "Two" {
		t.Fatalf("%+v", nav)
	}
	b.shows("<title>Two · Shell</title>", `<nav class='open'>`, `<b id="at">/two</b>`, `>1</button>`, `<s id="counts">1/1</s>`)
	b.event("layout1", "Toggle", nil)
	b.shows(`<nav class='shut'>`, "<title>Two · Shell</title>")

	// A page without a connection of its own is in the session too.
	if nav = b.goTo("/plain"); nav.Patch == nil {
		t.Fatalf("%+v", nav)
	}
	b.shows("<title>Plain · Shell</title>", `<s id="counts">1/2</s>`)
	b.goTo("/")
	b.shows("<title>One · Shell</title>") // not the last page's

	// Another layout: a fresh instance; the old one's events are gone.
	b.goTo("/other")
	b.shows(`data-lv-layout="layout3"`, "<aside>false</aside>")
	if p := b.s.ComponentEvent(context.Background(), "layout1", "Toggle", nil); p.Error == "" {
		t.Fatal("an event reached the layout left behind")
	}
	b.event("layout3", "Toggle", nil)
	b.shows("<aside>true</aside>")
	if len(b.s.comps) != 1 {
		t.Fatalf("left behind: %v", b.s.comps)
	}
	b.goTo("/")
	b.shows(`<nav class='shut'>`, `<s id="counts">1/0</s>`)
}

// The layout's errors, its listeners and its Connected.
func TestLiveLayoutLifecycle(t *testing.T) {
	b := openShell(t, "/")
	b.shows(`<i id="unread">1</i>`)
	p := b.event("layout1", "Search", map[string]any{"q": ""})
	if p.Errors["q"] == nil {
		t.Fatalf("%+v", p)
	}
	b.shows("<em>Type something</em>")
	b.event("", "Add", nil) // the page's draw doesn't drop them
	b.event("layout1", "Toggle", nil)
	b.shows("<em>Type something</em>")
	b.event("layout1", "Search", map[string]any{"q": "tote"})
	b.shows("<em></em>", `<u id="found">tote</u>`)

	wait := func(want string) {
		t.Helper()
		for range 200 {
			b.take(b.s.Render())
			if strings.Contains(b.text, want) {
				return
			}
			time.Sleep(5 * time.Millisecond)
		}
		t.Fatalf("no %q in %s", want, b.text)
	}
	Publish(context.Background(), "shell", shellPing{N: 4})
	wait(`<i id="unread">5</i>`)

	// It listens on after a move to a page that shares it, and its
	// Connected doesn't run again.
	b.goTo("/two")
	if c, ok := b.s.connected(context.Background()); ok {
		t.Fatalf("Connected ran again: %+v", c)
	}
	Publish(context.Background(), "shell", shellPing{N: 1})
	wait(`<i id="unread">6</i>`)
	b.goTo("/other")
	if hub.count(b.s) != 0 {
		t.Fatal("the layout left behind still listens")
	}
}

// A failed event leaves the layout as it was; a browser that asks for
// everything gets the layout whole.
func TestLiveLayoutResync(t *testing.T) {
	b := openShell(t, "/")
	b.event("layout1", "Toggle", nil)
	if p := b.s.ComponentEvent(context.Background(), "layout1", "Break", nil); p.Error == "" || p.Layout != nil {
		t.Fatalf("%+v", p)
	}
	p := b.take(b.s.Render())
	if p.Layout == nil || p.Layout.Text == "" || p.Layout.Base != "" {
		t.Fatalf("%+v", p.Layout)
	}
	b.shows(`<nav class='open'>`)
	b.event("layout1", "Toggle", nil)
	b.shows(`<nav class='shut'>`)
}

// Event middleware sees the layout as the target, as its guards do.
func TestLiveLayoutGuards(t *testing.T) {
	refuse := errors.New("not yours")
	e, err := engineWith(t, shellFiles)
	if err != nil {
		t.Fatal(err)
	}
	var target any
	e.cfg.Middleware = []func(HandlerFunc) HandlerFunc{func(next HandlerFunc) HandlerFunc {
		return func(ctx context.Context, ev Event) error {
			target = ev.Target
			if _, ok := ev.Target.(*ShellLayout); ok {
				return refuse
			}
			return next(ctx, ev)
		}
	}}
	w := httptest.NewRecorder()
	mux := shellMux(e)
	mux.ServeHTTP(w, httptest.NewRequest("GET", "/", nil))
	s := pendingOf(e, regexp.MustCompile(`data-lv-session="([^"]+)"`).FindStringSubmatch(w.Body.String())[1])
	s.Render()
	if p := s.ComponentEvent(context.Background(), "layout1", "Toggle", nil); p.Error == "" {
		t.Fatal("the middleware didn't stop the layout's event")
	}
	if l, ok := target.(*ShellLayout); !ok || l.Open.Get() {
		t.Fatalf("%T", target)
	}
	if p := s.Event(context.Background(), "Add", nil); p.Error != "" {
		t.Fatal(p.Error)
	}
}

type deafLayout struct{ LiveComponent }

func (*deafLayout) Connected(n int) {}

func TestLiveLayoutMistakes(t *testing.T) {
	err := checkLiveLayout(&componentType{typ: reflect.TypeFor[deafLayout](), live: true})
	if err == nil || !strings.Contains(err.Error(), "Connected would never run") {
		t.Fatal(err)
	}
	files := maps.Clone(shellFiles)
	files["other_layout.html"] = `<!doctype html><html><head></head>{{ Children }}</html>`
	e, err := engineWith(t, files)
	if err != nil {
		t.Fatal(err)
	}
	e.cfg.Dev = true // the visitor sees the error's text
	w := httptest.NewRecorder()
	shellMux(e).ServeHTTP(w, httptest.NewRequest("GET", "/other", nil))
	if w.Code != 500 || !strings.Contains(w.Body.String(), "needs a &lt;body&gt;") && !strings.Contains(w.Body.String(), "needs a <body>") {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
}

// In the browser: the layout's buttons, a form field typed in the page
// while the layout changes, what a script did around the page, a move.
func TestLiveLayoutInBrowser(t *testing.T) {
	chrome := chromePath()
	if chrome == "" {
		t.Skip("no Chrome or Chromium")
	}
	files := maps.Clone(shellFiles)
	files["shell_one.html"] = strings.Replace(files["shell_one.html"], "</ShellLayout>", `<script inline>
 window.addEventListener("load", async () => {
   const q = s => document.querySelector(s);
   const step = n => fetch("/done?at=" + n);
   const stop = why => { step("stop: " + why); throw Error(why); };
   const wait = async f => {
     for (let n = 0; n < 400; n++) { if (f()) return; await new Promise(r => setTimeout(r, 10)); }
     stop("timed out waiting for " + f);
   };
   await wait(() => q("[data-lv-root].lv-connected"));
   // Pinned to http, nothing is pushed: the next event brings it.
   const http = q("[data-lv-root]").getAttribute("data-lv-transport") === "http";
   if (!http) await wait(() => q("#unread").textContent === "1");
   step(1);
   const root = q("[data-lv-root]"), draft = q("[name=draft]");
   draft.value = "typed"; draft.focus();
   q("main").classList.add("from-script");
   q("#toggle").click();
   await wait(() => q("nav").className === "open");
   step(2);
   if (q("[data-lv-root]") !== root || draft.value !== "typed" || document.activeElement !== draft || !http && !q("main").classList.contains("from-script")) stop("the page was touched");
   q("#add").click();
   await wait(() => q("#add").textContent === "1");
   q("#bell").click();
   await wait(() => q("#bell").textContent === "1");
   step(3);
   q("#find").requestSubmit();
   await wait(() => q("#find em").textContent === "Type something" && q("#find [name=q]").getAttribute("aria-invalid") === "true");
   q("#find [name=q]").value = "tote";
   q("#find").requestSubmit();
   await wait(() => q("#found").textContent === "tote");
   step(4);
   Live.navigate("/two");
   await wait(() => document.title === "Two · Shell" && root.textContent.includes("two"));
   if (q("nav").className !== "open" || q("#bell").textContent !== "1" || q("#at").textContent !== "/two") stop("the layout did not stay: " + q("nav").className + " bell " + q("#bell").textContent + " at " + q("#at").textContent + " found " + q("#found").textContent + " counts " + q("#counts").textContent);
   step(5);
   q("#toggle").click();
   await wait(() => q("nav").className === "shut");
   Live.navigate("/other");
   await wait(() => q("aside"));
   if (q("nav") || document.querySelectorAll("[data-lv-root]").length !== 1) stop("the old layout is left");
   step("passed");
 });
</script></ShellLayout>`, 1)
	for _, transport := range []string{"websocket", "sse", "http"} {
		t.Run(transport, func(t *testing.T) {
			files := maps.Clone(files)
			if transport == "sse" {
				// The layout's form posts over HTTP (componentpost.go).
				files["shell_layout.html"] = strings.Replace(files["shell_layout.html"], `id="find"`, `id="find" method="post"`, 1)
			}
			e, err := engineWith(t, files)
			if err != nil {
				t.Fatal(err)
			}
			e.cfg.Transport = transport
			steps := make(chan string, 32)
			mux := shellMux(e)
			mux.HandleFunc("GET /done", func(w http.ResponseWriter, r *http.Request) { steps <- r.FormValue("at") })
			srv := httptest.NewServer(mux)
			defer srv.Close()
			// Not t.TempDir, which fails the test when Chrome's helpers still
			// write there as they end.
			profile, err := os.MkdirTemp("", "live-layout-")
			if err != nil {
				t.Fatal(err)
			}
			defer os.RemoveAll(profile)
			// A page whose socket is open never settles for --dump-dom: it
			// reports each step instead.
			cmd := exec.Command(chrome, "--headless=new", "--disable-gpu", "--no-first-run", "--user-data-dir="+profile, "--remote-debugging-port=0", srv.URL)
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			defer func() { cmd.Process.Kill(); cmd.Wait() }()
			last := "start"
			for {
				select {
				case at := <-steps:
					if at == "passed" {
						return
					}
					if strings.HasPrefix(at, "stop") {
						t.Fatalf("after step %s: %s", last, at)
					}
					last = at
				case <-time.After(30 * time.Second):
					t.Fatalf("no news after step %s", last)
				}
			}
		})
	}
}

// A layout's HTTP form and the page's are drawn apart: each keeps its
// action while the other changes.
func TestLiveLayoutPosts(t *testing.T) {
	files := maps.Clone(shellFiles)
	files["shell_layout.html"] = strings.Replace(files["shell_layout.html"], `id="find"`, `method="post"`, 1)
	files["shell_one.html"] = strings.Replace(files["shell_one.html"], `<form @submit`, `<form method="post" @submit`, 1)
	e, err := engineWith(t, files)
	if err != nil {
		t.Fatal(err)
	}
	mux := shellMux(e)
	seen := httptest.NewRecorder()
	mux.ServeHTTP(seen, httptest.NewRequest("GET", "/", nil))
	doc := seen.Body.String()
	around, page := readPost(t, doc), readPost(t, doc[strings.Index(doc, "data-lv-root"):])
	s := pendingOf(e, strings.Split(page.Action, "/")[3])
	s.Render()
	s.Event(context.Background(), "Add", nil)
	s.ComponentEvent(context.Background(), "layout1", "Toggle", nil)
	post := func(b postBinding, accept string) *httptest.ResponseRecorder {
		r := sameBrowser(httptest.NewRequest("POST", b.Action, strings.NewReader(url.Values{"_lv_token": {b.Token}, "q": {"tote"}}.Encode())), seen)
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.Header.Set("Accept", accept)
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		return w
	}
	if w := post(around, "application/json"); w.Code != 200 || !strings.Contains(w.Body.String(), "tote") {
		t.Fatalf("the layout's: %d %s", w.Code, w.Body)
	}
	if w := post(page, "text/html"); w.Code != 303 || s.page.(*shellPage).N != 2 {
		t.Fatalf("the page's: %d %s", w.Code, w.Body)
	}
}
