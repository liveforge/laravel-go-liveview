package live

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
)

// render serves one page from e and returns its status and session id.
func render(t *testing.T, e *Engine, h http.Handler) (int, string) {
	t.Helper()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/", nil))
	m := regexp.MustCompile(`data-lv-session="([^"]+)"`).FindStringSubmatch(rec.Body.String())
	if m == nil {
		return rec.Code, ""
	}
	return rec.Code, m[1]
}

func TestMaxSessions(t *testing.T) {
	e, _ := New(Config{Templates: os.DirFS("testdata"), MaxSessions: 3, NoOwnerCookie: true}) // borrowed below without the page's cookie
	h := e.Page(func() any { return &counter{} })
	var ids []string
	for range 3 {
		_, id := render(t, e, h)
		ids = append(ids, id)
	}
	// Full: the oldest page no browser has reached makes room.
	code, id := render(t, e, h)
	if code != 200 || id == "" {
		t.Fatalf("4th page: %d", code)
	}
	if _, ok := e.pending.Load(ids[0]); ok {
		t.Fatal("the oldest unreached session stays")
	}
	ids = append(ids[1:], id)
	for _, id := range ids {
		if e.borrow(id, httptest.NewRequest("POST", "/", nil)) == nil {
			t.Fatalf("session %s gone", id)
		}
	}
	// Every session reached by its browser: a new page is refused.
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/", nil))
	if rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Retry-After") == "" {
		t.Fatalf("over the cap: %d", rec.Code)
	}
	if n := e.live.Load(); n != 3 {
		t.Fatalf("live = %d, want 3", n)
	}
	// An expired one makes room again.
	v, _ := e.pending.Load(ids[0])
	p := *v.(*pendingSession)
	p.expires = time.Now().Add(-time.Second)
	e.pending.Store(ids[0], &p)
	if code, _ := render(t, e, h); code != 200 {
		t.Fatalf("after expiry: %d", code)
	}

	// Negative: no cap.
	e2, _ := New(Config{Templates: os.DirFS("testdata"), MaxSessions: -1})
	h2 := e2.Page(func() any { return &counter{} })
	for range 20 {
		if code, _ := render(t, e2, h2); code != 200 {
			t.Fatalf("no cap: %d", code)
		}
	}
}

func rawPost(t *testing.T, srv *httptest.Server, sid, body string) (int, []serverMsg) {
	t.Helper()
	req, _ := http.NewRequest("POST", srv.URL+"/_live/s/"+sid, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Origin", srv.URL)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	var msgs []serverMsg
	if res.StatusCode == 200 {
		_ = json.NewDecoder(res.Body).Decode(&msgs)
	}
	return res.StatusCode, msgs
}

func TestEventRate(t *testing.T) {
	e, _ := New(Config{Templates: os.DirFS("testdata"), EventRate: 0.001, EventBurst: 2})
	srv, sid, _ := liveServer(t, e, func() any { return &counter{} })
	postMsg(t, srv, sid, clientMsg{T: "join", S: sid})
	for ref := 1; ref <= 2; ref++ {
		if r := postMsg(t, srv, sid, clientMsg{T: "event", Ref: ref, Name: "Add", Args: map[string]any{"n": "1"}}); r[0].Error != "" {
			t.Fatalf("event %d: %+v", ref, r)
		}
	}
	// Over the rate: refused, the handler doesn't run.
	r := postMsg(t, srv, sid, clientMsg{T: "event", Ref: 3, Name: "Add", Args: map[string]any{"n": "1"}})
	if r[0].Ref != 3 || r[0].Error != "Too many events." || r[0].Status != 429 || len(r[0].Trees) != 0 {
		t.Fatalf("over the rate: %+v", r)
	}
	// Flooding on: 429.
	code := 200
	for ref := 4; ref < 10 && code == 200; ref++ {
		code, _ = rawPost(t, srv, sid, `{"t":"event","ref":`+strconv.Itoa(ref)+`,"name":"Add","args":{"n":"1"}}`)
	}
	if code != http.StatusTooManyRequests {
		t.Fatalf("flood: %d", code)
	}
	v, _ := e.pending.Load(sid)
	if c := v.(*pendingSession).s.page.(*counter); c.Count != 2 {
		t.Fatalf("count %d, want 2", c.Count)
	}

	// The bucket refills.
	s := v.(*pendingSession).s
	s.e = &Engine{cfg: Config{EventRate: 1000, EventBurst: 1}}
	s.limit = eventLimit{}
	if ok, _ := s.allow(); !ok {
		t.Fatal("first")
	}
	if ok, _ := s.allow(); ok {
		t.Fatal("over the burst")
	}
	time.Sleep(5 * time.Millisecond)
	if ok, _ := s.allow(); !ok {
		t.Fatal("refilled")
	}
	s.e = &Engine{cfg: Config{EventRate: -1}}
	for range 1000 {
		if ok, _ := s.allow(); !ok {
			t.Fatal("no limit")
		}
	}
}

func TestEventRateSocket(t *testing.T) {
	e, _ := New(Config{Templates: os.DirFS("testdata"), Transport: "websocket", EventRate: 0.001, EventBurst: 2})
	srv, sid, _ := liveServer(t, e, func() any { return &counter{} })
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	c, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(srv.URL, "http")+"/_live/ws", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer c.CloseNow()
	wsjson.Write(ctx, c, clientMsg{T: "join", S: sid})
	var m serverMsg
	if err := wsjson.Read(ctx, c, &m); err != nil || m.T != "render" {
		t.Fatalf("join: %v %+v", err, m)
	}
	var refused bool
	for ref := 1; ; ref++ {
		if err := wsjson.Write(ctx, c, clientMsg{T: "event", Ref: ref, Name: "Add", Args: map[string]any{"n": "1"}}); err != nil {
			break
		}
		var r serverMsg
		if err := wsjson.Read(ctx, c, &r); err != nil {
			if websocket.CloseStatus(err) != websocket.StatusPolicyViolation || !refused {
				t.Fatalf("close: %v (refused first: %v)", err, refused)
			}
			return
		}
		if r.Error == "Too many events." {
			refused = true
		}
		if ref > 100 {
			t.Fatal("never closed")
		}
	}
}

func TestMaxMessage(t *testing.T) {
	e, _ := New(Config{Templates: os.DirFS("testdata"), MaxMessage: 200})
	srv, sid, _ := liveServer(t, e, func() any { return &counter{} })
	big := `{"t":"event","ref":1,"name":"Add","args":{"n":"` + strings.Repeat("1", 300) + `"}}`
	if code, _ := rawPost(t, srv, sid, big); code != http.StatusBadRequest {
		t.Fatalf("big POST: %d", code)
	}
	if code, _ := rawPost(t, srv, sid, `{"t":"join","s":"`+sid+`"}`); code != 200 {
		t.Fatalf("small POST: %d", code)
	}

	e2, _ := New(Config{Templates: os.DirFS("testdata"), Transport: "websocket", MaxMessage: 200})
	srv2, sid2, _ := liveServer(t, e2, func() any { return &counter{} })
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	c, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(srv2.URL, "http")+"/_live/ws", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer c.CloseNow()
	wsjson.Write(ctx, c, clientMsg{T: "join", S: sid2})
	var m serverMsg
	if err := wsjson.Read(ctx, c, &m); err != nil {
		t.Fatal(err)
	}
	c.Write(ctx, websocket.MessageText, []byte(big))
	for {
		if err := wsjson.Read(ctx, c, &m); err != nil {
			if websocket.CloseStatus(err) != websocket.StatusMessageTooBig {
				t.Fatalf("big message: %v", err)
			}
			return
		}
	}
}

func TestDirectExpiry(t *testing.T) {
	var d directs
	if !d.room() {
		t.Fatal("empty")
	}
	d.pending = map[string]direct{}
	for i := range maxDirects {
		d.pending[string(rune('a'+i))] = direct{expires: time.Now().Add(time.Minute)}
	}
	if d.room() {
		t.Fatal("full")
	}
	d.pending["a"] = direct{expires: time.Now().Add(-time.Second)}
	if !d.room() || len(d.pending) != maxDirects-1 {
		t.Fatalf("expired token kept: %d", len(d.pending))
	}
	if !errors.As(error(errTooMany), new(*PublicError)) {
		t.Fatal("errTooMany is public")
	}
}
