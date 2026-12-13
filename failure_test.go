package live

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

type crasher struct{}

func (c *crasher) Boom(ctx context.Context) error  { return errors.New("disk on fire") }
func (c *crasher) Crash(ctx context.Context) error { panic("kaboom") }
func (c *crasher) Deny(ctx context.Context) error  { return Errorf("not yours") }

// A failed event answers with its text and status; in development a
// server error has a page too, which the runtime serves to the
// session's owner.
func TestFailure(t *testing.T) {
	e, err := engineWith(t, map[string]string{"crasher.html": `<button @click="Boom">b</button><button @click="Crash">c</button><button @click="Deny">d</button>`})
	if err != nil {
		t.Fatal(err)
	}
	s, _ := newSession(e, &crasher{})
	s.renderRoot(context.Background())
	e.pending.Store(s.id, &pendingSession{s: s, expires: time.Now().Add(time.Minute)})
	ctx := context.Background()
	old := slog.Default()
	slog.SetDefault(slog.New(slog.DiscardHandler))
	t.Cleanup(func() { slog.SetDefault(old) })

	if p := s.Event(ctx, "Boom", nil); p.Status != 500 || p.Page != "" || p.Error != "Something went wrong." {
		t.Fatalf("production: %+v", p)
	}
	if p := s.Event(ctx, "Deny", nil); p.Status != 400 || p.Page != "" || p.Error != "not yours" {
		t.Fatalf("public: %+v", p)
	}

	e.cfg.Dev = true
	rt := e.Runtime()
	get := func(path string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		rt.ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
		return w
	}
	p := s.Event(ctx, "Crash", nil)
	if p.Status != 500 || !strings.HasPrefix(p.Page, e.cfg.Prefix+"/s/"+s.id+"/error/") {
		t.Fatalf("development: %+v", p)
	}
	w := get(p.Page)
	if w.Code != 500 || !strings.Contains(w.Body.String(), "kaboom") || !strings.Contains(w.Body.String(), "failure_test.go") {
		t.Fatalf("error page: %d %s", w.Code, w.Body)
	}
	if strings.Contains(w.Body.String(), "runtime/debug") {
		t.Errorf("the stack starts above the panic:\n%s", w.Body)
	}
	if w := get(e.cfg.Prefix + "/s/" + s.id + "/error/99"); w.Code != 404 {
		t.Errorf("an unknown error's page: %d", w.Code)
	}

	// The host decides: a redirect sends the browser on.
	e.cfg.Failure = func(ctx context.Context, err error) Failure { return Failure{Visit: "/login"} }
	if p := s.Event(ctx, "Boom", nil); p.Error != "" || len(p.JS) != 1 || p.JS[0].Op != "navigate" || p.JS[0].Arg != "/login" {
		t.Fatalf("visit: %+v", p)
	}
}
