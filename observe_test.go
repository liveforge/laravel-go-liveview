package live

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
)

type obs struct {
	mu   sync.Mutex
	list []EventStats
}

func (o *obs) Event(ctx context.Context, e EventStats) {
	o.mu.Lock()
	o.list = append(o.list, e)
	o.mu.Unlock()
}

func TestObserverAndDebug(t *testing.T) {
	o := &obs{}
	cfg := Config{Templates: fstest.MapFS{"todo.html": {Data: []byte(`<p>{{.Query}}</p>`)}}, Observer: o, Dev: true}
	e, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	srv, sid, _ := liveServer(t, e, func() any { return &todo{Query: "secret-ish"} })
	postMsg(t, srv, sid, clientMsg{T: "join", S: sid})
	postMsg(t, srv, sid, clientMsg{T: "event", Name: "Search", Args: map[string]any{"$args": []any{"pen"}}})
	postMsg(t, srv, sid, clientMsg{T: "event", Name: "Nope"})
	if len(o.list) != 2 || o.list[0].Handler != "Search" || o.list[0].Page != "*live.todo" || o.list[0].Bytes == 0 || o.list[0].Session != sid || o.list[1].Error == "" {
		t.Fatalf("observed: %+v", o.list)
	}
	get := func(e *Engine, q string) (int, string) {
		w := httptest.NewRecorder()
		e.Debug().ServeHTTP(w, httptest.NewRequest("GET", "/_live/debug/"+q, nil))
		return w.Code, w.Body.String()
	}
	code, body := get(e, "")
	if code != 200 || !strings.Contains(body, "?s="+sid) || !strings.Contains(body, "Search") {
		t.Fatalf("list %d: %s", code, body)
	}
	code, body = get(e, "?s="+sid)
	if code != 200 || !strings.Contains(body, "<code>Query</code>") || !strings.Contains(body, "pen") {
		t.Fatalf("session %d: %s", code, body)
	}
	if code, _ := get(e, "?s=nope"); code != http.StatusNotFound {
		t.Fatalf("unknown session: %d", code)
	}
	cfg.Dev = false
	prod, _ := New(cfg)
	if code, _ := get(prod, ""); code != http.StatusNotFound {
		t.Fatalf("outside Dev: %d", code)
	}
}

// In development an event logs as a request does, naming what ran.
func TestDevLogsEventsByHandler(t *testing.T) {
	var buf bytes.Buffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, nil)))
	defer slog.SetDefault(old)
	e, err := New(Config{Templates: fstest.MapFS{"todo.html": {Data: []byte(`<p>{{.Query}}</p>`)}}, Dev: true})
	if err != nil {
		t.Fatal(err)
	}
	srv, sid, _ := liveServer(t, e, func() any { return &todo{} })
	postMsg(t, srv, sid, clientMsg{T: "join", S: sid})
	postMsg(t, srv, sid, clientMsg{T: "event", Name: "Search", Args: map[string]any{"$args": []any{"pen"}}})
	if !regexp.MustCompile(`level=INFO msg="LIVE /\S* todo\.Search 200" status=200 duration_ms=`).MatchString(buf.String()) {
		t.Errorf("log: %s", buf.String())
	}

	post := func(e *Engine, origin, body string) int {
		r := httptest.NewRequest("POST", "http://app.test/_live/browser-error", strings.NewReader(body))
		r.Header.Set("Origin", origin)
		w := httptest.NewRecorder()
		e.Runtime().ServeHTTP(w, r)
		return w.Code
	}
	const said = `{"where":"page:todo","message":"x is not defined","stack":"at add","url":"/todos"}`
	buf.Reset()
	if code := post(e, "http://app.test", said); code != http.StatusNoContent || !strings.Contains(buf.String(), `level=ERROR msg="browser: page:todo: x is not defined" path=/todos`) {
		t.Errorf("%d %s", code, buf.String())
	}
	if code := post(e, "http://evil.test", said); code != http.StatusBadRequest {
		t.Errorf("another site: %d", code)
	}
	prod, _ := New(Config{Templates: fstest.MapFS{"todo.html": {Data: []byte(`<p></p>`)}}})
	if code := post(prod, "http://app.test", said); code != http.StatusNotFound {
		t.Errorf("outside Dev: %d", code)
	}
}

type debugLogin struct {
	Email    string
	Password string
}

func (*debugLogin) Template() string { return "todo" }

func TestDebugAsJSON(t *testing.T) {
	e, err := New(Config{Templates: fstest.MapFS{"todo.html": {Data: []byte(`<p></p>`)}}, Dev: true})
	if err != nil {
		t.Fatal(err)
	}
	_, sid, _ := liveServer(t, e, func() any { return &debugLogin{Email: "a@b.test", Password: "hunter2"} })
	get := func(q string) (out map[string]any) {
		r := httptest.NewRequest("GET", "/_live/debug"+q, nil)
		r.Header.Set("Accept", "application/json")
		w := httptest.NewRecorder()
		e.Debug().ServeHTTP(w, r)
		if strings.Contains(w.Body.String(), "hunter2") {
			t.Errorf("a password shows: %s", w.Body)
		}
		if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
			t.Fatalf("%v: %s", err, w.Body)
		}
		return out
	}
	if ss, _ := get("")["sessions"].([]any); len(ss) != 1 {
		t.Errorf("sessions: %v", ss)
	}
	if s := get("?s=" + sid); s["page"] != "*live.debugLogin" || !strings.Contains(fmt.Sprint(s["fields"]), "a@b.test") || !strings.Contains(fmt.Sprint(s["fields"]), "(hidden)") {
		t.Errorf("session: %v", s)
	}
}
