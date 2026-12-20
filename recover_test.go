package live

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
	"testing/fstest"
)

type lineForm struct {
	Title string
	Items []struct{ Name string }
}

type lineEdit struct {
	Form      lineForm
	Recovered string
}

func (p *lineEdit) Template() string                           { return "line_edit" }
func (p *lineEdit) Save(ctx context.Context, f lineForm) error { return nil }
func (p *lineEdit) Other(ctx context.Context, q string) error  { return nil }
func (p *lineEdit) Recover(ctx context.Context, f lineForm) error {
	p.Form, p.Recovered = f, f.Title
	return nil
}

type badRecover struct{}

func (badRecover) Template() string         { return "line_edit" }
func (badRecover) Recover(f lineForm) error { return errors.New("x") }

func TestRecover(t *testing.T) {
	e, err := New(Config{Templates: fstest.MapFS{"line_edit.html": {Data: []byte(`<form @submit="Save"><p>{{.Recovered}} {{len .Form.Items}}</p></form>`)}}})
	if err != nil {
		t.Fatal(err)
	}
	page := &lineEdit{}
	s, _ := newSession(e, page)
	s.renderRoot(context.Background())
	p := s.Event(context.Background(), RecoverEvent, map[string]any{"handler": "Save", "data": map[string]any{"Title": "draft", "items[0][name]": "pen", "items[1][name]": "ink"}})
	if p.Error != "" || page.Recovered != "draft" || len(page.Form.Items) != 2 || page.Form.Items[1].Name != "ink" {
		t.Fatalf("recover: %+v %+v", p, page)
	}
	// A form of another type, or no handler, leaves the page alone.
	page.Recovered = ""
	for _, h := range []string{"Other", "Nope", "Recover", ""} {
		if p := s.Event(context.Background(), RecoverEvent, map[string]any{"handler": h, "data": map[string]any{"Title": "x"}}); p.Error != "" || page.Recovered != "" {
			t.Fatalf("%q: %+v %q", h, p, page.Recovered)
		}
	}
	// Recover is not an event handler.
	if p := s.Event(context.Background(), "Recover", nil); p.Error == "" || page.Recovered != "" {
		t.Fatalf("called: %+v", p)
	}
	if err := checkRecover(typeOfPtr(&badRecover{})); err == nil || !strings.Contains(err.Error(), "Recover is func(ctx context.Context, f T) error") {
		t.Fatalf("shape: %v", err)
	}
}

func typeOfPtr(v any) reflect.Type { return reflect.TypeOf(v) }

type checkedForm struct {
	Title string `json:"title"`
	Owner string `json:"-"`
}

func (f *checkedForm) Rules() {}

type checkedEdit struct{ Recovered *checkedForm }

func (p *checkedEdit) Template() string                              { return "checked_edit" }
func (p *checkedEdit) Save(ctx context.Context, f checkedForm) error { return nil }
func (p *checkedEdit) Draft(ctx context.Context, f checkedForm) error {
	return nil
}
func (p *checkedEdit) Recover(ctx context.Context, f checkedForm) error {
	p.Recovered = &f
	return nil
}

// $recover binds as the form's handler would: validated, kept fields
// skipped, and only for a handler the browser may submit to.
func TestRecoverChecked(t *testing.T) {
	e, err := New(Config{StrictHandlers: true, Templates: fstest.MapFS{"checked_edit.html": {Data: []byte(`<form @submit="Save"></form>`)}},
		Validate: func(ctx context.Context, form any, data map[string]any) (map[string][]string, error) {
			if form.(*checkedForm).Title == "" {
				return map[string][]string{"title": {"required"}}, nil
			}
			return nil, nil
		}})
	if err != nil {
		t.Fatal(err)
	}
	page := &checkedEdit{}
	s, _ := newSession(e, page)
	s.renderRoot(context.Background())
	ctx := context.Background()
	if p := s.Event(ctx, RecoverEvent, map[string]any{"handler": "Save", "data": map[string]any{"title": ""}}); p.Error != "" || page.Recovered != nil {
		t.Fatalf("invalid form recovered: %+v %+v", p, page.Recovered)
	}
	if p := s.Event(ctx, RecoverEvent, map[string]any{"handler": "Draft", "data": map[string]any{"title": "x"}}); p.Error != "" || page.Recovered != nil {
		t.Fatalf("unnamed handler recovered: %+v %+v", p, page.Recovered)
	}
	if p := s.Event(ctx, RecoverEvent, map[string]any{"handler": "Save", "data": map[string]any{"title": "x", "Owner": "me"}}); p.Error != "" || page.Recovered == nil || page.Recovered.Title != "x" || page.Recovered.Owner != "" {
		t.Fatalf("recover: %+v %+v", p, page.Recovered)
	}
}
