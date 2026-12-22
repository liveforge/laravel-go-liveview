package livelaravel_test

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"regexp"
	"strings"
	"sync/atomic"
	"testing"
	"testing/fstest"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
	live "github.com/liveforge/laravel-go-liveview"
	livelaravel "github.com/liveforge/laravel-go-liveview/laravel"
	"go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/laraveltest"
	"go.laravel.com/routing"
	"go.laravel.com/web"
)

type gateKey struct{}

var deny atomic.Bool

// gate stands for a route's own middleware: auth.Via, a can: gate, a
// loader. It refuses with a redirect while deny is set.
func gate(r *web.Request, next web.Next) *web.Response {
	if deny.Load() {
		return web.Redirect("/login")
	}
	return next(r.WithContext(context.WithValue(r.Context(), gateKey{}, "passed")))
}

type Clock struct{ Name string }

type deskServices struct{ Clock *Clock }

type Desk struct {
	Request                *web.Request
	ID, Gate, Param, Clock string
	Qty                    int
	clock                  *Clock // injected
}

func (d *Desk) Title() string { return d.Request.URL.Path }

func (d *Desk) Mount(ctx context.Context, r *http.Request) error {
	if d.Request == nil || d.Request != livelaravel.Request(ctx) {
		return fmt.Errorf("missing current request at Mount")
	}
	d.ID = r.PathValue("desk")
	return nil
}

func (d *Desk) Add(ctx context.Context) error {
	if d.Request == nil || d.Request != livelaravel.Request(ctx) || d.Request.URL.Path != "/desks/"+d.ID {
		return fmt.Errorf("stale request in Add")
	}
	d.Gate, _ = ctx.Value(gateKey{}).(string)
	d.Param = livelaravel.Request(ctx).PathValue("desk")
	if d.clock != nil {
		d.Clock = d.clock.Name
	}
	livelaravel.Request(ctx).Session().Put("desk", fmt.Sprint("added ", d.Qty+1))
	d.Qty++
	return nil
}

func deskApp(t *testing.T, transport string) *httptest.Server {
	t.Helper()
	return deskAppOf(t, livelaravel.New(livelaravel.Config{Templates: os.DirFS("testdata"), Transport: transport}))
}

// deskAppOf boots the desk app around lv, which may have served another.
func deskAppOf(t *testing.T, lv *livelaravel.Package) *httptest.Server {
	t.Helper()
	lv = lv.Services(func(ctx context.Context) any { return laravel.ServicesOf[*deskServices](ctx) })
	a, err := laravel.New(laravel.Options{
		Config:   laraveltest.Config(),
		Env:      config.NewEnv(nil),
		Packages: []laravel.Package{lv},
		Services: laravel.BuildServices(func(*config.Env, *laravel.App) deskServices { return deskServices{Clock: &Clock{Name: "tick"}} }),
		Routes: laravel.Routes{Web: func(route *routing.Router, _ *config.Config) {
			route.Middleware(web.MiddlewareFunc(gate)).Get("/desks/{desk}", livelaravel.Page(&Desk{}))
			route.Get("/session", func(r *web.Request) *web.Response { return web.Text(fmt.Sprint(r.Session().Get("desk"))) })
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { a.Close() })
	srv := httptest.NewServer(a)
	t.Cleanup(srv.Close)
	return srv
}

// Every message runs through the page route's middleware, with the
// route's parameters, the app's services injected, and the session
// saved; a refusing middleware sends the browser where it says.
func TestMessagesRunThroughTheRoute(t *testing.T) {
	for _, tr := range []string{"http", "sse", "websocket"} {
		t.Run(tr, func(t *testing.T) {
			deny.Store(false)
			srv := deskApp(t, tr)
			jar, _ := cookiejar.New(nil)
			client := &http.Client{Jar: jar}
			res, err := client.Get(srv.URL + "/desks/7")
			if err != nil {
				t.Fatal(err)
			}
			body, _ := io.ReadAll(res.Body)
			res.Body.Close()
			m := regexp.MustCompile(`data-lv-session="([^"]+)"`).FindStringSubmatch(string(body))
			if m == nil {
				t.Fatalf("page %d: %s", res.StatusCode, body)
			}
			sid := m[1]
			var send func(msg map[string]any) map[string]any
			if tr == "websocket" {
				ctx := context.Background()
				c, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(srv.URL, "http")+"/_live/ws", &websocket.DialOptions{HTTPClient: client})
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { c.CloseNow() })
				send = func(msg map[string]any) map[string]any {
					_ = wsjson.Write(ctx, c, msg)
					rctx, cancel := context.WithTimeout(ctx, 5*time.Second)
					defer cancel()
					var reply map[string]any
					if err := wsjson.Read(rctx, c, &reply); err != nil {
						t.Fatal(err)
					}
					return reply
				}
			} else {
				send = func(msg map[string]any) map[string]any {
					b, _ := jsonOf(msg)
					req, _ := http.NewRequest("POST", srv.URL+"/_live/s/"+sid, strings.NewReader(b))
					req.Header.Set("Content-Type", "application/json")
					req.Header.Set("Origin", srv.URL)
					req.Header.Set("Sec-Fetch-Site", "same-origin")
					res, err := client.Do(req)
					if err != nil {
						t.Fatal(err)
					}
					defer res.Body.Close()
					var out []map[string]any
					if err := decode(res.Body, &out); err != nil || res.StatusCode != 200 {
						t.Fatalf("post: %d %v", res.StatusCode, err)
					}
					return out[len(out)-1]
				}
			}
			send(map[string]any{"t": "join", "s": sid})
			r := send(map[string]any{"t": "event", "ref": 1, "name": "Add"})
			if r["error"] != nil || !strings.Contains(fmt.Sprint(r["trees"]), "passed") || !strings.Contains(fmt.Sprint(r["trees"]), "tick") || !strings.Contains(fmt.Sprint(r["trees"]), "7") {
				t.Fatalf("event: %v", r)
			}
			if s := get(t, client, srv.URL+"/session"); s != "added 1" {
				t.Fatalf("session after the event: %q", s)
			}
			deny.Store(true)
			r = send(map[string]any{"t": "event", "ref": 2, "name": "Add"})
			if js := fmt.Sprint(r["js"]); !strings.Contains(js, "navigate") || !strings.Contains(js, "/login") {
				t.Fatalf("refused: %v", r)
			}
			deny.Store(false)
		})
	}
}

// A package that served one app sends the next one's messages through
// that next app, its session store included, as a test suite booting an
// app per test does: the page's owner is the same at render and event.
func TestMessagesRunThroughTheAppThatRenderedThePage(t *testing.T) {
	deny.Store(false)
	lv := livelaravel.New(livelaravel.Config{Templates: os.DirFS("testdata"), Transport: "http"})
	for i := range 2 {
		srv := deskAppOf(t, lv)
		jar, _ := cookiejar.New(nil)
		client := &http.Client{Jar: jar}
		page := get(t, client, srv.URL+"/desks/7")
		m := regexp.MustCompile(`data-lv-session="([^"]+)"`).FindStringSubmatch(page)
		if m == nil {
			t.Fatalf("app %d page: %s", i, page)
		}
		post := func(msg map[string]any) map[string]any {
			b, _ := jsonOf(msg)
			req, _ := http.NewRequest("POST", srv.URL+"/_live/s/"+m[1], strings.NewReader(b))
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("Origin", srv.URL)
			req.Header.Set("Sec-Fetch-Site", "same-origin")
			res, err := client.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			defer res.Body.Close()
			var out []map[string]any
			if err := decode(res.Body, &out); err != nil || res.StatusCode != 200 || len(out) == 0 {
				t.Fatalf("app %d post: %d %v", i, res.StatusCode, err)
			}
			return out[len(out)-1]
		}
		post(map[string]any{"t": "join", "s": m[1]})
		for ref := 1; ref <= 2; ref++ {
			if r := post(map[string]any{"t": "event", "ref": ref, "name": "Add"}); r["t"] == "reload" || r["error"] != nil {
				t.Fatalf("app %d event %d: %v", i, ref, r)
			}
		}
		if s := get(t, client, srv.URL+"/session"); s != "added 2" {
			t.Fatalf("app %d session after the events: %q", i, s)
		}
		srv.Close()
	}
}

func get(t *testing.T, c *http.Client, u string) string {
	t.Helper()
	res, err := c.Get(u)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	return string(b)
}

func jsonOf(v any) (string, error) {
	b, err := json.Marshal(v)
	return string(b), err
}

func decode(r io.Reader, v any) error { return json.NewDecoder(r).Decode(v) }

func TestComponentPostThroughPageMiddleware(t *testing.T) {
	deny.Store(false)
	defer deny.Store(false)
	fs := fstest.MapFS{"desk.html": {Data: []byte(`<form method="post" @submit="Add"></form><p>{{.Qty}}|{{.Gate}}|{{.Param}}|{{.Clock}}</p>`)}}
	srv := deskAppOf(t, livelaravel.New(livelaravel.Config{Templates: fs, Transport: "websocket"}))
	jar, _ := cookiejar.New(nil)
	client := &http.Client{Jar: jar}
	res, err := client.Get(srv.URL + "/desks/7")
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(res.Body)
	res.Body.Close()
	extract := func(pattern string) string {
		m := regexp.MustCompile(pattern).FindSubmatch(body)
		if m == nil {
			t.Fatalf("missing %s in %s", pattern, body)
		}
		return string(m[1])
	}
	action := extract(`action="([^"]+)"`)
	fields := url.Values{"_token": {extract(`name="_token" value="([^"]+)"`)}, "_lv_token": {extract(`name="_lv_token" value="([^"]+)"`)}}
	post := func() string {
		req, _ := http.NewRequest("POST", srv.URL+action, strings.NewReader(fields.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.Header.Set("Accept", "application/json")
		res, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		data, _ := io.ReadAll(res.Body)
		if res.StatusCode != 200 {
			t.Fatalf("%d: %s", res.StatusCode, data)
		}
		return string(data)
	}
	deny.Store(true)
	if reply := post(); !strings.Contains(reply, "/login") {
		t.Fatal(reply)
	}
	deny.Store(false)
	if reply := post(); !strings.Contains(reply, "passed") || !strings.Contains(reply, "tick") {
		t.Fatal(reply)
	}
}

func (d *Desk) Refuse(ctx context.Context) error { return live.Invalid("name", "Not this one.") }

// A refused post without JavaScript answers with the page: its template
// and Title still read the injected request.
func TestComponentPostRefusedKeepsTheRequest(t *testing.T) {
	deny.Store(false)
	fs := fstest.MapFS{"desk.html": {Data: []byte(`<form method="post" @submit="Refuse"><i>{{error "name"}}</i></form><p>at {{.Request.URL.Path}}</p>`)}}
	srv := deskAppOf(t, livelaravel.New(livelaravel.Config{Templates: fs}))
	jar, _ := cookiejar.New(nil)
	client := &http.Client{Jar: jar}
	page := get(t, client, srv.URL+"/desks/7")
	field := func(pattern string) string {
		m := regexp.MustCompile(pattern).FindStringSubmatch(page)
		if m == nil {
			t.Fatalf("missing %s in %s", pattern, page)
		}
		return m[1]
	}
	res, err := client.PostForm(srv.URL+field(`action="([^"]+)"`), url.Values{
		"_token":    {field(`name="_token" value="([^"]+)"`)},
		"_lv_token": {field(`name="_lv_token" value="([^"]+)"`)},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	doc := string(b)
	if res.StatusCode != 422 || !strings.Contains(doc, "Not this one.") || !strings.Contains(doc, "<p>at /desks/7</p>") || !strings.Contains(doc, "<title>/desks/7</title>") {
		t.Fatalf("%d %s", res.StatusCode, doc)
	}
}
