package livelaravel_test

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	livelaravel "github.com/liveforge/laravel-go-liveview/laravel"
	"go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/laraveltest"
	"go.laravel.com/routing"
	"go.laravel.com/vite"
	"go.laravel.com/web"
)

// A live page's security headers are the framework's, set once, and its
// tags carry the nonce the app's middleware made.
func TestPageHeadersAndNonce(t *testing.T) {
	lv := livelaravel.New(livelaravel.Config{Templates: os.DirFS("testdata")})
	a, err := laravel.New(laravel.Options{
		Config:   laraveltest.Config(),
		Env:      config.NewEnv(nil),
		Packages: []laravel.Package{lv},
		Middleware: func(m *laravel.Middleware, _ *config.Config) {
			m.Global.Prepend(web.MiddlewareFunc(func(r *web.Request, next web.Next) *web.Response {
				return next(r.WithContext(vite.WithCSPNonce(r.Context(), "n0nce")))
			}))
		},
		Routes: laravel.Routes{Web: func(route *routing.Router, _ *config.Config) {
			livelaravel.Live("/orders/{order}", &Order{})
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { a.Close() })
	srv := httptest.NewServer(a)
	t.Cleanup(srv.Close)

	res, err := http.Get(srv.URL + "/orders/42")
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(res.Body)
	res.Body.Close()
	if res.StatusCode != 200 {
		t.Fatalf("page %d: %s", res.StatusCode, body)
	}
	if v := res.Header.Values("X-Frame-Options"); len(v) != 1 || v[0] != "SAMEORIGIN" {
		t.Errorf("X-Frame-Options %q, want the framework's once", v)
	}
	if v := res.Header.Get("Referrer-Policy"); v != "" {
		t.Errorf("Referrer-Policy %q: the engine's headers are off under the framework", v)
	}
	if !strings.Contains(string(body), `/_live/live.js?v=`) || !strings.Contains(string(body), `" nonce="n0nce"></script>`) {
		t.Errorf("live.js has no nonce: %s", body)
	}

	js, err := http.Get(srv.URL + "/_live/live.js")
	if err != nil {
		t.Fatal(err)
	}
	js.Body.Close()
	if v := js.Header.Values("X-Content-Type-Options"); len(v) != 1 || v[0] != "nosniff" {
		t.Errorf("live.js X-Content-Type-Options %q, want nosniff once", v)
	}
}
