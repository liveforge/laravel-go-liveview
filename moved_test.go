package live

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"strings"
	"sync/atomic"
	"testing"
	"testing/fstest"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
)

// mover moves itself to the address its event names.
type mover struct{ Count int }

func (p *mover) Template() string { return "counter" }

func (p *mover) HandleParams(u *url.URL) { p.Count = len(u.Query().Get("page")) }

func (p *mover) Go(ctx context.Context, in struct{ To string }) { PushPatch(ctx, in.To) }

func (p *mover) Twice(ctx context.Context) {
	PushPatch(ctx, "?page=x")
	PushNavigate(ctx, "/users")
}

// An event that moves the page within its path brings the page there in
// its own reply, when the browser says where it is.
func TestMovedInTheSameReply(t *testing.T) {
	e := engine(t)
	srv, sid, _ := liveServer(t, e, func() any { return &mover{} })
	join := postMsg(t, srv, sid, clientMsg{T: "join", S: sid})
	b := newBrowser()
	b.apply(t, join[0].Trees)
	ref := 0
	send := func(at, name, to string) []serverMsg {
		ref++
		return postMsg(t, srv, sid, clientMsg{T: "event", Ref: ref, At: at, Name: name, Args: map[string]any{"To": to}})
	}
	r := send("/", "Go", "?page=xx")
	if len(r) != 2 || len(r[0].JS) != 0 || r[0].Ref != 1 || r[1].Ref != 0 || r[1].URL != "/?page=xx" {
		t.Fatalf("moved: %+v", r)
	}
	for _, m := range r {
		b.apply(t, m.Trees)
	}
	if b.html("c0") != "<p>2</p>" {
		t.Fatalf("moved: %s", b.html("c0"))
	}
	// A retry gets both again, and moves nothing.
	ref--
	if again := send("/", "Go", "?page=xxxxx"); len(again) != 2 || again[1].URL != "/?page=xx" {
		t.Fatalf("retry: %+v", again)
	}
	for _, c := range []struct{ why, at, name, to, op string }{
		{"a browser that doesn't say", "", "Go", "?page=x", "patch"},
		{"a browser at another path", "/app/", "Go", "?page=x", "patch"},
		{"another path", "/", "Go", "/users", "patch"},
		{"another host", "/", "Go", "https://other.example/?page=x", "patch"},
		{"a hash", "/", "Go", "?page=x#row", "patch"},
	} {
		if r := send(c.at, c.name, c.to); len(r) != 1 || len(r[0].JS) != 1 || r[0].JS[0].Op != c.op || r[0].JS[0].Arg != c.to {
			t.Errorf("%s: the browser goes itself: %+v", c.why, r)
		}
	}
	if r := send("/", "Twice", ""); len(r) != 1 || len(r[0].JS) != 2 {
		t.Errorf("sent to two addresses: %+v", r)
	}
}

func TestMovedOverTheSocket(t *testing.T) {
	e, _ := New(Config{Templates: os.DirFS("testdata"), Transport: "websocket"})
	srv, sid, _ := liveServer(t, e, func() any { return &mover{} })
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	c, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(srv.URL, "http")+"/_live/ws", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer c.CloseNow()
	b := newBrowser()
	read := func() serverMsg {
		t.Helper()
		var m serverMsg
		if err := wsjson.Read(ctx, c, &m); err != nil {
			t.Fatal(err)
		}
		b.apply(t, m.Trees)
		return m
	}
	_ = wsjson.Write(ctx, c, clientMsg{T: "join", S: sid})
	read()
	_ = wsjson.Write(ctx, c, clientMsg{T: "event", Ref: 1, At: "/", Name: "Go", Args: map[string]any{"To": "/?page=xxx"}})
	if m := read(); m.Ref != 1 || len(m.JS) != 0 {
		t.Fatalf("the event's reply: %+v", m)
	}
	if m := read(); m.URL != "/?page=xxx" || b.html("c0") != "<p>3</p>" {
		t.Fatalf("moved: %+v %s", m, b.html("c0"))
	}
}

type movedPage struct{ Count int }

func (p *movedPage) HandleParams(u *url.URL) { p.Count = len(u.Query().Get("page")) }

func (p *movedPage) Next(ctx context.Context) { PushPatch(ctx, "?page=xx") }

// The browser shows the new page and its address from the one reply, and
// Back returns to the old one.
func TestMovedInBrowser(t *testing.T) {
	chrome := chromePath()
	if chrome == "" {
		t.Skip("no Chrome or Chromium")
	}
	const page = `<button @click="Next">Next</button><b>{{ Count }}</b>
<script inline>
window.addEventListener("load", () => {
 const shown = () => location.search + " " + document.querySelector("b").textContent;
 let back = false;
 const obs = new MutationObserver(() => setTimeout(() => {
   if (!back && shown() === "?page=xx 2") { back = true; history.back(); }
   else if (back && shown() === " 0") { obs.disconnect(); document.body.setAttribute("data-test", "passed"); }
 }));
 obs.observe(document.body, {subtree:true,childList:true,characterData:true});
 document.querySelector("button").click();
});
</script>`
	e, err := New(Config{Transport: "http", Templates: fstest.MapFS{"moved_page.html": {Data: []byte(page)}}})
	if err != nil {
		t.Fatal(err)
	}
	var events, patches atomic.Int32
	mux := http.NewServeMux()
	mux.Handle("/_live/", countMsgs(e.Runtime(), &events, &patches))
	mux.Handle("GET /{$}", e.Page(Proto(&movedPage{})))
	srv := httptest.NewServer(mux)
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, chrome, "--headless=new", "--disable-gpu", "--user-data-dir="+t.TempDir(), "--virtual-time-budget=5000", "--dump-dom", srv.URL).CombinedOutput()
	if err != nil || !strings.Contains(string(out), `data-test="passed"`) {
		t.Fatalf("Chrome: %v, events %d, patches %d\n%s", err, events.Load(), patches.Load(), out)
	}
	// Back is the browser's own move: the only patch it asks for.
	if events.Load() != 1 || patches.Load() != 1 {
		t.Errorf("events %d, patches %d, want 1 and 1", events.Load(), patches.Load())
	}
}

func countMsgs(h http.Handler, events, patches *atomic.Int32) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "POST" {
			b, _ := io.ReadAll(r.Body)
			r.Body = io.NopCloser(bytes.NewReader(b))
			events.Add(int32(strings.Count(string(b), `"t":"event"`)))
			patches.Add(int32(strings.Count(string(b), `"t":"patch"`)))
		}
		h.ServeHTTP(w, r)
	})
}
