package livetest_test

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"strings"
	"testing"

	"go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/laraveltest"
	"go.laravel.com/routing"
	"go.laravel.com/web"
	"go.laravel.com/webtest"

	livelaravel "github.com/paulmanoni/laravel-go-liveview/laravel"
	"github.com/paulmanoni/laravel-go-liveview/laravel/livetest"
)

type Records struct{}

func (p *Records) Boom(ctx context.Context) error  { return errors.New("disk on fire") }
func (p *Records) Crash(ctx context.Context) error { panic("kaboom") }
func (p *Records) Forbid(ctx context.Context) error {
	return web.Errorf(http.StatusForbidden, "not yours")
}
func (p *Records) Away(ctx context.Context) error { return toLogin{} }

// toLogin is an error that answers with a redirect.
type toLogin struct{}

func (toLogin) Error() string                        { return "sign in first" }
func (toLogin) Respond(r *web.Request) *web.Response { return web.Redirect("/login") }

type Broken struct{}

func (p *Broken) Mount(ctx context.Context, r *http.Request) error {
	return errors.New("converting NULL to string is unsupported")
}

// BadTemplate's template fails on its third line.
type BadTemplate struct{}

func (p *BadTemplate) Total() (int, error) { return 0, errors.New("no totals table") }

type Missing struct{}

func (p *Missing) Mount(ctx context.Context, r *http.Request) error {
	return web.Errorf(http.StatusNotFound, "no such record")
}

func recordsApp(t *testing.T, debug bool, logs *bytes.Buffer) *laravel.App {
	cfg := laraveltest.Config()
	cfg.App.Debug = debug
	lv := livelaravel.New(livelaravel.Config{Templates: os.DirFS("testdata")})
	a, err := laravel.New(laravel.Options{
		Config: cfg, Env: config.NewEnv(nil), Packages: []laravel.Package{lv},
		Logger: slog.New(web.LogHandler(slog.NewTextHandler(logs, nil))),
		Routes: laravel.Routes{Web: func(route *routing.Router, _ *config.Config) {
			livelaravel.Live("/records", &Records{})
			livelaravel.Live("/missing", &Missing{})
			livelaravel.Live("/broken", &Broken{})
			livelaravel.Live("/bad-template", &BadTemplate{})
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { a.Close() })
	return a
}

func TestErrorsInDebug(t *testing.T) {
	var logs bytes.Buffer
	client := webtest.New(t, recordsApp(t, true, &logs))
	page := livetest.Visit(t, client, "/records")

	page.Call("Boom").AssertStatus(500).AssertError("disk on fire")
	if n := strings.Count(logs.String(), "disk on fire"); n != 1 {
		t.Errorf("want the error logged once, by the app's logger; logged %d times:\n%s", n, logs.String())
	}
	// The debug page points to the app's method, not livelaravel's code.
	page.ErrorPage().AssertInternalServerError().AssertSee("disk on fire").
		AssertSee("(*Records).Boom").AssertSee("errors_test.go").AssertDontSee("livelaravel/errors.go")
	if n := strings.Count(logs.String(), "level=ERROR"); n != 1 {
		t.Errorf("the error page logged the error again:\n%s", logs.String())
	}

	page.Call("Crash").AssertStatus(500).AssertError("kaboom")
	page.ErrorPage().AssertInternalServerError().AssertSee("kaboom").AssertSee("errors_test.go").
		AssertSee("Panic location").AssertSeeHTML(`aria-current="true"><span class="line-number">27</span>`)

	page.Call("Forbid").AssertStatus(403)
	page.ErrorPage().AssertForbidden()

	page.Call("Away").AssertRedirect("/login")

	client.Get("/missing").AssertNotFound()
	client.Get("/broken").AssertInternalServerError().
		AssertSee("converting NULL to string is unsupported").
		AssertSee("(*Broken).Mount").AssertSee("errors_test.go").AssertDontSee("livelaravel.go").
		// The source around the app's method, as the framework shows a
		// handler's, under the error's own type.
		AssertSee("Caller location").AssertSeeHTML(`aria-current="true"><span class="line-number">41</span>`).
		AssertSee("*errors.errorString").AssertDontSee("liveError")
	// A template error shows the template's line.
	client.Get("/bad-template").AssertInternalServerError().AssertSee("no totals table").
		AssertSee("Template").AssertSee("bad_template.html:3").
		AssertSeeHTML(`aria-current="true"><span class="line-number">3</span>`).
		AssertDontSee("livelaravel.go").AssertDontSee("liveError")
}

func TestErrorsInProduction(t *testing.T) {
	var logs bytes.Buffer
	client := webtest.New(t, recordsApp(t, false, &logs))
	page := livetest.Visit(t, client, "/records")

	page.Call("Boom").AssertStatus(500).AssertError("Server Error")
	if strings.Contains(page.HTML(), "disk on fire") {
		t.Error("the error's text reached the visitor")
	}
	if !strings.Contains(logs.String(), "disk on fire") {
		t.Errorf("want the error logged:\n%s", logs.String())
	}
	page.Call("Forbid").AssertStatus(403).ErrorPage().AssertForbidden()
	client.Get("/missing").AssertNotFound().AssertDontSee("records")
}
