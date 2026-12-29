package live

import (
	"bytes"
	"context"
	"fmt"
	"log/slog"
	"strings"
	"testing"
	"testing/fstest"
)

// levelsPage's FormAction reads its fields and takes a ctx only to look
// something up: a deferred value, kept until Reload (#138).
type levelsPage struct {
	Editing int
	Other   int
	calls   int
}

func (p *levelsPage) Template() string { return "levels" }

func (p *levelsPage) FormAction(ctx context.Context) (string, error) {
	p.calls++
	if p.Editing == 0 {
		return "/levels", nil
	}
	return fmt.Sprintf("/levels/%d", p.Editing), nil
}

func (p *levelsPage) Edit(ctx context.Context, id int) error { p.Editing = id; return nil }
func (p *levelsPage) Touch(ctx context.Context) error        { p.Other++; return nil }
func (p *levelsPage) EditAndReload(ctx context.Context, id int) error {
	p.Editing = id
	Reload(ctx, "FormAction")
	return nil
}

func TestDevWarnsOfAStaleDeferredValue(t *testing.T) {
	var buf bytes.Buffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelWarn})))
	t.Cleanup(func() { slog.SetDefault(old) })
	files := fstest.MapFS{"levels.html": {Data: []byte(`<form action="{{ FormAction }}">{{ Other }}</form>`)}}

	run := func(dev bool, events ...string) (*levelsPage, string) {
		t.Helper()
		buf.Reset()
		e, err := New(Config{Templates: files, Dev: dev})
		if err != nil {
			t.Fatal(err)
		}
		page := &levelsPage{}
		if err := e.addDeferred(page); err != nil { // as Page does
			t.Fatal(err)
		}
		s, _ := newSession(e, page)
		s.Render()
		var html string
		for _, ev := range events {
			name, arg, _ := strings.Cut(ev, ":")
			var args map[string]any
			if arg != "" {
				var n float64
				fmt.Sscan(arg, &n)
				args = map[string]any{"$args": []any{n}}
			}
			if p := s.Event(context.Background(), name, args); p.Error != "" {
				t.Fatal(p.Error)
			}
			html, err = s.renderRoot(context.Background())
			if err != nil {
				t.Fatal(err)
			}
		}
		return page, html
	}

	// The issue's case: the kept value stays, and dev says why, once.
	_, html := run(true, "Edit:1", "Edit:2")
	if !strings.Contains(html, `action="/levels"`) {
		t.Errorf("the kept value is still the one drawn: %s", html)
	}
	if n := strings.Count(buf.String(), "levelsPage.FormAction takes a context.Context"); n != 1 {
		t.Errorf("want one warning, got %d:\n%s", n, buf.String())
	}
	if !strings.Contains(buf.String(), `live.Reload(ctx, \"FormAction\")`) || !strings.Contains(buf.String(), `/levels/1`) {
		t.Errorf("the warning says what to do and the value now:\n%s", buf.String())
	}

	// Reloaded by the handler: drawn anew, nothing to say.
	_, html = run(true, "EditAndReload:3")
	if !strings.Contains(html, `action="/levels/3"`) || buf.Len() != 0 {
		t.Errorf("reloaded: %s\n%s", html, buf.String())
	}

	// Other fields changed, the value didn't: called again, no warning.
	page, _ := run(true, "Touch", "Touch")
	if buf.Len() != 0 || page.calls < 2 {
		t.Errorf("same value: %d calls\n%s", page.calls, buf.String())
	}

	// Without Dev, nothing is called again.
	page, _ = run(false, "Edit:1", "Touch")
	if buf.Len() != 0 || page.calls != 1 {
		t.Errorf("not dev: %d calls\n%s", page.calls, buf.String())
	}
}
