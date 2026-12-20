package livelaravel_test

import (
	"context"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
	livelaravel "github.com/liveforge/laravel-go-liveview/laravel"
	"go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/laraveltest"
	"go.laravel.com/routing"
	"go.laravel.com/web"
)

// A sign-out ends the websockets its session opened: their next message
// is answered with a reload, and the socket closes.
func TestSignOutEndsSocket(t *testing.T) {
	lv := livelaravel.New(livelaravel.Config{Templates: os.DirFS("testdata"), Transport: "websocket"})
	a, err := laravel.New(laravel.Options{
		Config:   laraveltest.Config(),
		Env:      config.NewEnv(nil),
		Packages: []laravel.Package{lv},
		Routes: laravel.Routes{Web: func(route *routing.Router, _ *config.Config) {
			livelaravel.Live("/orders/{order}", &Order{})
			route.Post("/logout", func(r *web.Request) *web.Response {
				r.Session().Invalidate()
				return web.NoContent()
			})
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { a.Close() })
	srv := httptest.NewServer(a)
	t.Cleanup(srv.Close)

	jar, _ := cookiejar.New(nil)
	client := &http.Client{Jar: jar}
	res, err := client.Get(srv.URL + "/orders/42")
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(res.Body)
	res.Body.Close()
	sid := regexp.MustCompile(`data-lv-session="([^"]+)"`).FindStringSubmatch(string(body))[1]

	ctx := context.Background()
	c, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(srv.URL, "http")+"/_live/ws", &websocket.DialOptions{HTTPClient: client})
	if err != nil {
		t.Fatal(err)
	}
	defer c.CloseNow()
	var reply map[string]any
	read := func() map[string]any {
		t.Helper()
		for {
			reply = nil
			if err := wsjson.Read(ctx, c, &reply); err != nil {
				t.Fatalf("read: %v", err)
			}
			if reply["ref"] != float64(0) || reply["t"] == "reload" {
				return reply // not a message outside a reply
			}
		}
	}
	_ = wsjson.Write(ctx, c, map[string]any{"t": "join", "s": sid})
	if err := wsjson.Read(ctx, c, &reply); err != nil || reply["t"] != "render" {
		t.Fatalf("join: %v %v", reply, err)
	}
	_ = wsjson.Write(ctx, c, map[string]any{"t": "event", "ref": 1, "name": "Add", "args": map[string]any{"n": "2"}})
	if r := read(); r["t"] != "ok" || r["error"] != nil {
		t.Fatalf("signed in: %v", r)
	}

	out, _ := http.NewRequest("POST", srv.URL+"/logout", nil)
	out.Header.Set("Sec-Fetch-Site", "same-origin")
	if res, err := client.Do(out); err != nil || res.StatusCode != 204 {
		t.Fatalf("logout: %v %v", res, err)
	}

	_ = wsjson.Write(ctx, c, map[string]any{"t": "event", "ref": 2, "name": "Add", "args": map[string]any{"n": "2"}})
	if r := read(); r["t"] != "reload" || r["why"] != "owner" {
		t.Fatalf("signed out: %v", r)
	}
	if _, _, err := c.Read(ctx); websocket.CloseStatus(err) != websocket.StatusPolicyViolation {
		t.Fatalf("close: %v", err)
	}
}
