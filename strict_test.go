package live

import (
	"context"
	"reflect"
	"strings"
	"testing"
	"testing/fstest"
)

func strictSession(t *testing.T, cfg Config) (*Session, *scriptPage) {
	t.Helper()
	cfg.Templates = fstest.MapFS{"script.html": {Data: []byte(`<main><button @click="Save(1)">s</button></main>`)}}
	cfg.Dev = true // errors say what failed
	e, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if err := e.checkHandlers(&scriptPage{}); err != nil {
		t.Fatal(err)
	}
	page := &scriptPage{}
	s, _ := newSession(e, page)
	s.Render()
	return s, page
}

// Under StrictHandlers the browser reaches only the handlers the
// templates name, and those Config.Handlers lists.
func TestStrictHandlers(t *testing.T) {
	ctx := context.Background()
	s, _ := strictSession(t, Config{StrictHandlers: true})
	if p := s.Event(ctx, "Save", map[string]any{"$args": []any{1.0}}); p.Error != "" {
		t.Errorf("Save, which the template names: %s", p.Error)
	}
	if p := s.Event(ctx, "Load", nil); !strings.Contains(p.Error, `no event handler "Load"`) {
		t.Errorf("Load, which nothing names, ran: %q", p.Error)
	}

	s, _ = strictSession(t, Config{StrictHandlers: true, Handlers: []string{"Load"}})
	if p := s.Event(ctx, "Load", nil); p.Error != "" {
		t.Errorf("Load, listed in Handlers: %s", p.Error)
	}

	// Without it, as before.
	s, _ = strictSession(t, Config{})
	if p := s.Event(ctx, "Load", nil); p.Error != "" {
		t.Errorf("not strict: %s", p.Error)
	}
}

// The names the templates give are what namedHandlers keeps: no bound
// field, and no name the data gives.
func TestNamedHandlers(t *testing.T) {
	got := *namedHandlers(map[string][]handlerUse{
		"a.html": {{name: "Save", nargs: 1}, {name: "Query", nargs: bindUse}, {name: "{{.Action}}", nargs: -1}},
		"b.html": {{name: "Drop", nargs: -1}, {name: "Photo", nargs: bindFileUse}},
	})
	if want := map[string]bool{"Save": true, "Drop": true}; !reflect.DeepEqual(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
}

type signup struct {
	Name  string
	Admin bool   `json:"-"`
	Role  string `live:"-"`
	Plan  string `json:"plan"`
}

// An event's struct argument never takes a field tagged "-".
func TestBindStructSkipsKeptFields(t *testing.T) {
	v, bad := bindStruct(reflect.TypeOf(signup{}), map[string]any{"Name": "Ann", "Admin": true, "Role": "owner", "plan": "pro"}, false)
	if len(bad) > 0 {
		t.Fatal(bad)
	}
	if got := v.Interface().(signup); got != (signup{Name: "Ann", Plan: "pro"}) {
		t.Errorf("got %+v", got)
	}
}
