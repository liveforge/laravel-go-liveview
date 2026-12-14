package live

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"regexp"
	"sync/atomic"
	"testing"
	"testing/fstest"
)

var keyedInits atomic.Int64

type KeyedLayout struct {
	Layout
	Title    string
	Children Node
}

func (l *KeyedLayout) Init(ctx context.Context) error { keyedInits.Add(1); return nil }

var _ = Register[KeyedLayout]()

// With Config.LayoutKey, a navigate back to a page reuses the layout it
// rendered for that key, title and address.
func TestLayoutKey(t *testing.T) {
	e, err := New(Config{Layout: "KeyedLayout", LayoutKey: func(context.Context) string { return "user-1" }, Templates: fstest.MapFS{
		"keyed_layout.html": {Data: []byte(`<!doctype html><html><head><title>{{.Title}}</title></head><body><nav>menu</nav>{{.Children}}</body></html>`)},
		"na.html":           {Data: []byte(`<p>{{.N}}</p>`)},
		"nb.html":           {Data: []byte(`<table>{{range .Rows}}<tr><td>{{.}}</td></tr>{{end}}</table>`)},
	}})
	if err != nil {
		t.Fatal(err)
	}
	a := e.Page(func() any { return &navA{N: 7} })
	b := e.Page(func() any { return &navB{Rows: []string{"x"}} })
	get := func(h http.Handler, path, sid string) navReply {
		req := httptest.NewRequest("GET", path, nil)
		req.Header.Set("X-Live-Navigate", "1")
		req.Header.Set("X-Live-Session", sid)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		var r navReply
		if err := json.Unmarshal(rec.Body.Bytes(), &r); err != nil {
			t.Fatalf("navigate reply: %v %s", err, rec.Body)
		}
		return r
	}
	first := get(a, "/a", "")
	sid := regexp.MustCompile(`data-lv-session="([^"]+)"`).FindStringSubmatch(first.Root)[1]
	s := e.borrow(sid, httptest.NewRequest("GET", "/a", nil))
	s.handle(context.Background(), clientMsg{T: "join"})
	get(b, "/b", sid)
	get(a, "/a", sid)
	n := keyedInits.Load()
	r := get(b, "/b", sid)
	if r.Patch == nil {
		t.Fatalf("navigate: %+v", r)
	}
	get(a, "/a", sid)
	if got := keyedInits.Load(); got != n {
		t.Errorf("the layout rendered %d more times", got-n)
	}
}
