package live

import (
	"context"
	"errors"
	"strings"
	"testing"
	"testing/fstest"
)

func TestMiddleware(t *testing.T) {
	var log []string
	tag := func(name string) func(HandlerFunc) HandlerFunc {
		return func(next HandlerFunc) HandlerFunc {
			return func(ctx context.Context, e Event) error {
				log = append(log, name+">"+e.Name)
				if name == "auth" && e.Name == "Move" {
					return &PublicError{Msg: "not allowed"}
				}
				err := next(ctx, e)
				log = append(log, name+"<")
				return err
			}
		}
	}
	e, err := New(Config{
		Templates:  fstest.MapFS{"todo.html": {Data: []byte(`<p>{{.Query}}</p>`)}},
		Middleware: []func(HandlerFunc) HandlerFunc{tag("outer"), tag("auth")},
	})
	if err != nil {
		t.Fatal(err)
	}
	page := &todo{}
	s, _ := newSession(e, page)
	s.renderRoot(context.Background())
	ctx := context.Background()
	if p := s.Event(ctx, "Search", map[string]any{"$args": []any{"pen"}}); p.Error != "" || page.Query != "pen" {
		t.Fatalf("search: %+v %q", p, page.Query)
	}
	if got := strings.Join(log, " "); got != "outer>Search auth>Search auth< outer<" {
		t.Fatalf("order: %s", got)
	}
	if p := s.Event(ctx, "Move", map[string]any{"$args": []any{1.0, 2.0}}); p.Error != "not allowed" {
		t.Fatalf("refused: %+v", p)
	}
	// A panic in middleware fails the event, not the server.
	e.cfg.Middleware = []func(HandlerFunc) HandlerFunc{func(HandlerFunc) HandlerFunc {
		return func(context.Context, Event) error { panic(errors.New("boom")) }
	}}
	if p := s.Event(ctx, "Save", nil); p.Error == "" {
		t.Fatal("a panic passed")
	}
}
