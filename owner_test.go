package live

import (
	"context"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"os"
	"regexp"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
)

// TestMain gives the default client, which the tests and websocket.Dial
// use, a cookie jar: a browser keeps the owner cookie its page sets.
func TestMain(m *testing.M) {
	http.DefaultClient.Jar, _ = cookiejar.New(nil)
	os.Exit(m.Run())
}

// sameBrowser adds the cookies rec, a page's response, set to r: the
// next request of the browser that loaded the page.
func sameBrowser(r *http.Request, rec *httptest.ResponseRecorder) *http.Request {
	for _, c := range rec.Result().Cookies() {
		r.AddCookie(c)
	}
	return r
}

// pendingOf is the pending session id, whoever asks.
func pendingOf(e *Engine, id string) *Session {
	v, ok := e.pending.Load(id)
	if !ok {
		return nil
	}
	return v.(*pendingSession).s
}

func ownerCookieOf(t *testing.T, rec *httptest.ResponseRecorder) *http.Cookie {
	t.Helper()
	for _, c := range rec.Result().Cookies() {
		if c.Name == "_live_owner" {
			return c
		}
	}
	t.Fatalf("no owner cookie: %v", rec.Header()["Set-Cookie"])
	return nil
}

func TestOwnerCookie(t *testing.T) {
	e := engine(t)
	page := e.Page(Proto(&counter{}))
	rec := httptest.NewRecorder()
	page.ServeHTTP(rec, httptest.NewRequest("GET", "/", nil))
	c := ownerCookieOf(t, rec)
	if !c.HttpOnly || c.SameSite != http.SameSiteLaxMode || c.Path != "/" || c.Secure || !validOwnerCookie(c.Value) {
		t.Fatalf("cookie: %+v", c)
	}
	id := regexp.MustCompile(`data-lv-session="([^"]+)"`).FindStringSubmatch(rec.Body.String())[1]
	if e.borrow(id, httptest.NewRequest("POST", "/_live/s/"+id, nil)) != nil {
		t.Fatal("a request without the cookie borrowed the session")
	}
	other := httptest.NewRequest("POST", "/_live/s/"+id, nil)
	other.AddCookie(&http.Cookie{Name: "_live_owner", Value: strings.Repeat("a", ownerCookieLen)})
	if e.borrow(id, other) != nil {
		t.Fatal("another browser's cookie borrowed the session")
	}
	if got := e.whyGone(id, other); got != "owner" {
		t.Errorf("whyGone: %s", got)
	}
	if e.take(id, "", sameBrowser(httptest.NewRequest("GET", "/_live/ws", nil), rec), nil, nil) == nil {
		t.Fatal("the page's browser couldn't join")
	}

	// A browser that has the cookie keeps it; over TLS a new one is
	// Secure.
	again := httptest.NewRecorder()
	page.ServeHTTP(again, sameBrowser(httptest.NewRequest("GET", "/", nil), rec))
	if got := again.Header().Get("Set-Cookie"); got != "" {
		t.Errorf("a second page set %s", got)
	}
	tls := httptest.NewRecorder()
	page.ServeHTTP(tls, httptest.NewRequest("GET", "https://shop.example/", nil))
	if c := ownerCookieOf(t, tls); !c.Secure {
		t.Errorf("over TLS: %+v", c)
	}

	// A made-up value is replaced.
	bad := httptest.NewRequest("GET", "/", nil)
	bad.AddCookie(&http.Cookie{Name: "_live_owner", Value: "x"})
	rec = httptest.NewRecorder()
	page.ServeHTTP(rec, bad)
	if c := ownerCookieOf(t, rec); c.Value == "x" {
		t.Errorf("kept %q", c.Value)
	}
}

func TestOwnerCookieName(t *testing.T) {
	e := &Engine{cfg: Config{Prefix: "/shop/live"}}
	if got := e.ownerCookie(); got != "shop_live_owner" {
		t.Errorf("got %s", got)
	}
}

func TestNoOwnerCookie(t *testing.T) {
	e, err := New(Config{Templates: os.DirFS("testdata"), NoOwnerCookie: true})
	if err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	e.Page(Proto(&counter{})).ServeHTTP(rec, httptest.NewRequest("GET", "/", nil))
	if got := rec.Header().Get("Set-Cookie"); got != "" {
		t.Errorf("set %s", got)
	}
	id := regexp.MustCompile(`data-lv-session="([^"]+)"`).FindStringSubmatch(rec.Body.String())[1]
	if e.borrow(id, httptest.NewRequest("POST", "/_live/s/"+id, nil)) == nil {
		t.Fatal("NoOwnerCookie refused a request")
	}
}

// Every HTTP event checks the owner, not only the first.
func TestOwnerEveryEvent(t *testing.T) {
	e := engine(t)
	rec := httptest.NewRecorder()
	e.Page(Proto(&counter{})).ServeHTTP(rec, httptest.NewRequest("GET", "/", nil))
	id := regexp.MustCompile(`data-lv-session="([^"]+)"`).FindStringSubmatch(rec.Body.String())[1]
	post := func(r *http.Request) string {
		r.Header.Set("Content-Type", "application/json")
		r.SetPathValue("id", id)
		w := httptest.NewRecorder()
		e.servePost(w, r)
		return w.Body.String()
	}
	event := func() *http.Request {
		return httptest.NewRequest("POST", "/_live/s/"+id, strings.NewReader(`{"t":"event","name":"Inc","ref":1}`))
	}
	if got := post(sameBrowser(event(), rec)); !strings.Contains(got, `"t":"ok"`) {
		t.Fatalf("owner: %s", got)
	}
	if got := post(event()); !strings.Contains(got, `"why":"owner"`) {
		t.Fatalf("no cookie: %s", got)
	}
}

func TestOwnerValidClosesSocket(t *testing.T) {
	var valid atomic.Bool
	valid.Store(true)
	var asked atomic.Int32
	e, err := New(Config{Templates: os.DirFS("testdata"), OwnerValid: func(r *http.Request, owner string) bool {
		asked.Add(1)
		if !validOwnerCookie(owner) || r.Context().Err() != nil {
			t.Errorf("OwnerValid(%q), ctx %v", owner, r.Context().Err())
		}
		return valid.Load()
	}})
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	mux.Handle("/", e.Page(func() any { return &counter{} }))
	mux.Handle("/_live/", e.Runtime())
	srv := httptest.NewServer(mux)
	defer srv.Close()

	jar, _ := cookiejar.New(nil)
	client := &http.Client{Jar: jar}
	join := func() (*websocket.Conn, string) {
		res, err := client.Get(srv.URL)
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(res.Body)
		res.Body.Close()
		sid := regexp.MustCompile(`data-lv-session="([^"]+)"`).FindSubmatch(body)[1]
		ctx := context.Background()
		c, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(srv.URL, "http")+"/_live/ws", &websocket.DialOptions{HTTPClient: client})
		if err != nil {
			t.Fatal(err)
		}
		var reply serverMsg
		_ = wsjson.Write(ctx, c, clientMsg{T: "join", S: string(sid)})
		if err := wsjson.Read(ctx, c, &reply); err != nil || reply.T != "render" {
			t.Fatalf("join: %+v %v", reply, err)
		}
		return c, string(sid)
	}
	ctx := context.Background()

	// Before each message.
	c, sid := join()
	defer c.CloseNow()
	_ = wsjson.Write(ctx, c, clientMsg{T: "event", Ref: 1, Name: "Inc"})
	var reply serverMsg
	if err := wsjson.Read(ctx, c, &reply); err != nil || reply.T != "ok" || asked.Load() != 1 {
		t.Fatalf("valid: %+v %v, asked %d", reply, err, asked.Load())
	}
	valid.Store(false)
	_ = wsjson.Write(ctx, c, clientMsg{T: "event", Ref: 2, Name: "Inc"})
	reply = serverMsg{}
	if err := wsjson.Read(ctx, c, &reply); err != nil || reply.T != "reload" || reply.Why != "owner" || reply.Ref != 2 {
		t.Fatalf("gone: %+v %v", reply, err)
	}
	if _, _, err := c.Read(ctx); websocket.CloseStatus(err) != websocket.StatusPolicyViolation {
		t.Fatalf("close: %v", err)
	}
	// The session ends: the browser can't join it again.
	deadline := time.Now().Add(time.Second)
	for {
		_, held := e.sockets.Load(sid)
		_, pending := e.pending.Load(sid)
		if !held && !pending {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the session outlived its owner")
		}
		time.Sleep(5 * time.Millisecond)
	}

	// While idle, every ownerCheckEvery.
	defer func(d time.Duration) { ownerCheckEvery = d }(ownerCheckEvery)
	ownerCheckEvery = 20 * time.Millisecond
	valid.Store(true)
	c, _ = join()
	defer c.CloseNow()
	valid.Store(false)
	rctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	for {
		reply = serverMsg{}
		if err := wsjson.Read(rctx, c, &reply); err != nil {
			t.Fatalf("idle: %v", err)
		}
		if reply.T == "reload" {
			break
		}
	}
	if reply.Why != "owner" {
		t.Fatalf("idle: %+v", reply)
	}
}
