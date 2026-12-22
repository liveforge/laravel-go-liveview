// Package colotest checks co-located templates in a binary of its own:
// live.Files makes the whole app co-located.
package colotest

import (
	"io"
	"net/http/httptest"
	"strings"
	"testing"

	live "github.com/liveforge/laravel-go-liveview"
	_ "github.com/liveforge/laravel-go-liveview/internal/colotest/components"
	"github.com/liveforge/laravel-go-liveview/internal/colotest/pages"
)

func get(t *testing.T, e *live.Engine, page func() any) string {
	t.Helper()
	rec := httptest.NewRecorder()
	e.Page(page).ServeHTTP(rec, httptest.NewRequest("GET", "/", nil))
	b, _ := io.ReadAll(rec.Result().Body)
	if rec.Code != 200 {
		t.Fatalf("status %d: %s", rec.Code, b)
	}
	return string(b)
}

func TestColocatedPages(t *testing.T) {
	for _, dev := range []bool{false, true} {
		e, err := live.New(live.Config{Dev: dev})
		if err != nil {
			t.Fatal(err)
		}
		body := get(t, e, func() any { return &pages.Dashboard{Count: 2} })
		for _, want := range []string{"<title>Dashboard</title>", ">2</button>", `<p class="empty">No orders</p>`} {
			if !strings.Contains(body, want) {
				t.Errorf("dev=%v: dashboard lacks %q:\n%s", dev, want, body)
			}
		}
		if body := get(t, e, func() any { return &pages.About{Title: "Hi"} }); !strings.Contains(body, "<h1>Hi</h1>") || !strings.Contains(body, `<p class="empty">Nothing yet</p>`) {
			t.Errorf("dev=%v: about:\n%s", dev, body)
		}
	}
}

// A page beside its Go files is a component too, so its file is read
// both ways: each is translated from Go syntax.
func TestColocatedPageInGoSyntax(t *testing.T) {
	for _, dev := range []bool{false, true} {
		e, err := live.New(live.Config{Dev: dev})
		if err != nil {
			t.Fatal(err)
		}
		body := get(t, e, func() any { return &pages.Report{Heading: "Sales", Note: "draft", Wide: true} })
		for _, want := range []string{`class="report wide"`, "<h1>Sales</h1>", `<p class="note">draft</p>`, `<p class="empty">Sales is empty</p>`} {
			if !strings.Contains(body, want) {
				t.Errorf("dev=%v: report lacks %q:\n%s", dev, want, body)
			}
		}
	}
}

type loose struct{}

func TestColocatedPageMustBeAComponent(t *testing.T) {
	e, err := live.New(live.Config{})
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		r := recover()
		if r == nil || !strings.Contains(r.(error).Error(), "embed live.Component") {
			t.Fatalf("panic = %v", r)
		}
	}()
	e.Page(func() any { return &loose{} })
}

// A page beside its Go files whose setup is a browser script is read as
// a page: its refs and functions work, a component tag's browser
// handler included (#147).
func TestColocatedPageScript(t *testing.T) {
	for _, dev := range []bool{false, true} {
		e, err := live.New(live.Config{Dev: dev})
		if err != nil {
			t.Fatal(err)
		}
		body := get(t, e, func() any { return &pages.Basket{} })
		for _, want := range []string{`data-lv-page="page:basket"`, `<p class="empty" lv-click="$h:`, `lv-submit="$s:place"`, `class="state"`} {
			if !strings.Contains(body, want) {
				t.Errorf("dev=%v: basket lacks %q:\n%s", dev, want, body)
			}
		}
	}
}
