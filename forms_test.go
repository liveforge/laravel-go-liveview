package live

import (
	"context"
	"os"
	"strings"
	"testing"
)

type levelForm struct {
	Name  string `json:"name"`
	Level int64  `json:"level"`
}

func (f *levelForm) Rules() {} // the framework's rules stand behind this

type levelPage struct{ Saved string }

func (p *levelPage) Template() string { return "levelform" }

func (p *levelPage) Save(ctx context.Context, f levelForm) error {
	if f.Name == "taken" {
		return Invalid("name", "Already taken.")
	}
	p.Saved = f.Name
	return nil
}

// Discard drops what was typed, and the errors it got.
func (p *levelPage) Discard(ctx context.Context) error {
	ResetErrors(ctx, "Save")
	return nil
}

func formEngine(t *testing.T) *Engine {
	t.Helper()
	e, err := New(Config{Templates: os.DirFS("testdata"), Validate: func(ctx context.Context, form any, data map[string]any) (map[string][]string, error) {
		f := form.(*levelForm)
		out := map[string][]string{}
		if f.Name == "" {
			out["name"] = []string{"The name field is required."}
		}
		if f.Level == 0 {
			out["level"] = []string{"The level field is required."}
		}
		return out, nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	return e
}

func TestFormValidation(t *testing.T) {
	s, _ := newSession(formEngine(t), &levelPage{})
	if _, err := s.renderRoot(context.Background()); err != nil {
		t.Fatal(err)
	}
	b := newBrowser()
	b.apply(t, s.Render().Trees)
	ctx := context.Background()

	p := s.Event(ctx, "Save", map[string]any{"name": "", "level": ""})
	if p.Error != "" || len(p.Errors["name"]) != 1 || len(p.Errors["level"]) != 1 {
		t.Fatalf("invalid: %+v", p)
	}
	b.apply(t, p.Trees)
	if !strings.Contains(b.html("c0"), "<i>The name field is required.</i>") || strings.Contains(b.html("c0"), "<b></b>") == false {
		t.Fatalf("errors shown, handler not run: %s", b.html("c0"))
	}
	p = s.Event(ctx, "Save", map[string]any{"name": "x", "level": "abc"})
	if !strings.Contains(p.Errors["level"][0], "whole number") {
		t.Fatalf("a value that doesn't convert is a field error: %+v", p)
	}
	p = s.Event(ctx, "Save", map[string]any{"name": "taken", "level": "2"})
	if p.Errors["name"][0] != "Already taken." {
		t.Fatalf("Invalid from the handler: %+v", p)
	}
	p = s.Event(ctx, "Save", map[string]any{"name": "PhD", "level": "5"})
	b.apply(t, p.Trees)
	if !p.Valid || p.Errors != nil || !strings.Contains(b.html("c0"), "<i></i><b>PhD</b>") {
		t.Fatalf("valid: %+v %s", p, b.html("c0"))
	}
}

// A handler that throws a form away clears the errors it showed.
func TestResetErrors(t *testing.T) {
	s, _ := newSession(formEngine(t), &levelPage{})
	if _, err := s.renderRoot(context.Background()); err != nil {
		t.Fatal(err)
	}
	b := newBrowser()
	b.apply(t, s.Render().Trees)
	ctx := context.Background()
	b.apply(t, s.Event(ctx, "Save", map[string]any{"name": "", "level": ""}).Trees)
	if !strings.Contains(b.html("c0"), "<i>The name field is required.</i>") {
		t.Fatalf("no error to reset: %s", b.html("c0"))
	}
	p := s.Event(ctx, "Discard", nil)
	b.apply(t, p.Trees)
	if strings.Contains(b.html("c0"), "required") {
		t.Fatalf("the errors stayed: %s", b.html("c0"))
	}
	ResetErrors(context.Background()) // outside a session: nothing to do
}

func TestValidateOnBlur(t *testing.T) {
	s, _ := newSession(formEngine(t), &levelPage{})
	s.renderRoot(context.Background())
	p := s.Event(context.Background(), ValidateEvent, map[string]any{
		"handler": "Save", "fields": []any{"name"}, "data": map[string]any{"name": "", "level": ""},
	})
	if len(p.Errors) != 1 || p.Errors["name"] == nil {
		t.Fatalf("only the touched field: %+v", p)
	}
	if s.page.(*levelPage).Saved != "" {
		t.Fatal("the handler ran")
	}
}
