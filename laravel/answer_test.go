package livelaravel_test

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
	livelaravel "github.com/liveforge/laravel-go-liveview/laravel"
	"go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/laraveltest"
	"go.laravel.com/routing"
	"go.laravel.com/web"
)

type Tickets struct {
	Request *web.Request
	Page    string
	Clicks  int
}

func (p *Tickets) HandleParams()        { p.Page = "page " + p.Request.URL.Query().Get("page") }
func (p *Tickets) Click(r *web.Request) { p.Clicks++ }

func (p *Tickets) Close(r *web.Request) *web.Response {
	return web.Back().With("status", "ticket closed")
}

func (p *Tickets) Next(r *web.Request) *web.Response {
	return web.RedirectRoute("tickets.index").WithQuery(url.Values{"page": {"2"}}).With("status", "ticket moved")
}

func ticketsServer(t *testing.T, transport string) (*httptest.Server, *http.Client, string) {
	t.Helper()
	lv := livelaravel.New(livelaravel.Config{Transport: transport, Templates: fstest.MapFS{"tickets.html": {Data: []byte(
		`<main><p>{{ session("status") }}</p><b>{{ Page }}</b><i>{{ Clicks }}</i><form method="post" @submit="Close"></form></main>`)}}})
	a, err := laravel.New(laravel.Options{
		Config: laraveltest.Config(), Env: config.NewEnv(nil), Packages: []laravel.Package{lv},
		Routes: laravel.Routes{Web: func(route *routing.Router, _ *config.Config) {
			route.Get("/tickets", livelaravel.Page(&Tickets{})).Name("tickets.index")
			route.Get("/status", func(r *web.Request) *web.Response { return web.Text(fmt.Sprint(r.Session().Get("status"))) })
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
	return srv, client, get(t, client, srv.URL+"/tickets?page=1")
}

func TestResponsesOverEveryTransport(t *testing.T) {
	for _, tr := range []string{"http", "websocket"} {
		t.Run(tr, func(t *testing.T) {
			srv, client, page := ticketsServer(t, tr)
			sid := regexp.MustCompile(`data-lv-session="([^"]+)"`).FindStringSubmatch(page)[1]
			send := func(msg map[string]any) map[string]any {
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
			if tr == "websocket" {
				ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
				defer cancel()
				c, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(srv.URL, "http")+"/_live/ws", &websocket.DialOptions{HTTPClient: client})
				if err != nil {
					t.Fatal(err)
				}
				defer c.CloseNow()
				send = func(msg map[string]any) map[string]any {
					_ = wsjson.Write(ctx, c, msg)
					var reply map[string]any
					if err := wsjson.Read(ctx, c, &reply); err != nil {
						t.Fatal(err)
					}
					return reply
				}
			}
			send(map[string]any{"t": "join", "s": sid})

			r := send(map[string]any{"t": "event", "ref": 1, "name": "Close"})
			if r["error"] != nil || r["js"] != nil || !strings.Contains(fmt.Sprint(r["trees"]), "ticket closed") {
				t.Fatalf("back: %v", r)
			}
			if s := get(t, client, srv.URL+"/status"); strings.Contains(s, "ticket") {
				t.Errorf("the flash the page showed is still in the session: %q", s)
			}

			r = send(map[string]any{"t": "event", "ref": 2, "name": "Next"})
			if js := fmt.Sprint(r["js"]); !strings.Contains(js, "patch") || !strings.Contains(js, "/tickets?page=2") || !strings.Contains(fmt.Sprint(r["trees"]), "ticket moved") {
				t.Fatalf("redirect: %v", r)
			}
			r = send(map[string]any{"t": "patch", "ref": 3, "url": "/tickets?page=2"})
			if trees := fmt.Sprint(r["trees"]); !strings.Contains(trees, "page 2") || strings.Contains(trees, "0:") {
				t.Fatalf("the patch lost the flash: %v", r)
			}
			r = send(map[string]any{"t": "event", "ref": 4, "name": "Click"})
			if trees := fmt.Sprint(r["trees"]); !strings.Contains(trees, "0:") || strings.Contains(trees, "ticket moved") {
				t.Fatalf("the flash outlived the page it was for: %v", r)
			}
		})
	}
}

func TestAPlainPostKeepsTheFlashForThePageItLoads(t *testing.T) {
	srv, client, page := ticketsServer(t, "http")
	field := func(pattern string) string { return regexp.MustCompile(pattern).FindStringSubmatch(page)[1] }
	res, err := client.PostForm(srv.URL+field(`action="([^"]+)"`), url.Values{
		"_token": {field(`name="_token" value="([^"]+)"`)}, "_lv_token": {field(`name="_lv_token" value="([^"]+)"`)},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	if res.StatusCode != 200 || !strings.Contains(string(b), "<p>ticket closed</p>") || !strings.Contains(string(b), "<b>page 1</b>") {
		t.Fatalf("%d %s", res.StatusCode, b)
	}
}
