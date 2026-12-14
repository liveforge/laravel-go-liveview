package live

import (
	"context"
	"net/http"
	"net/http/httptest"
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
