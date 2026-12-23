package requesttest

import (
	"errors"
	"net/http"
	"strings"
	"testing"
	"testing/fstest"

	"go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/laraveltest"
	"go.laravel.com/routing"
	"go.laravel.com/web"

	live "github.com/liveforge/laravel-go-liveview"
	livelaravel "github.com/liveforge/laravel-go-liveview/laravel"
	"github.com/liveforge/laravel-go-liveview/laravel/livetest"
)

type AnswerForm struct {
	live.LiveComponent
}

func (f *AnswerForm) Save(r *web.Request, in struct{ Name string }) *web.Response {
	if in.Name == "" {
		return web.Invalid("name", "Give it a name.")
	}
	stored++
	return web.Back().With("status", in.Name+" saved.")
}

var (
	_      = live.Register[AnswerForm]()
	stored int
)

type Answers struct {
	live.LiveComponent
	Request *web.Request
	Loads   int
	Stored  int
	Page    string
	Clicks  int
}

func (p *Answers) HandleParams() {
	p.Loads++
	p.Stored, p.Page = stored, p.Request.URL.Query().Get("page")
}

func (p *Answers) Click(r *web.Request) { p.Clicks++ }

func (p *Answers) To(r *web.Request, page string) *web.Response {
	return web.RedirectRoute("answers.index").WithQuery(map[string][]string{"page": {page}}).With("status", "moved")
}

func (p *Answers) Leave(r *web.Request) *web.Response   { return web.RedirectRoute("other") }
func (p *Answers) Away(r *web.Request) *web.Response    { return web.Redirect("https://elsewhere.test/x") }
func (p *Answers) Nothing(r *web.Request) *web.Response { return nil }
func (p *Answers) Empty(r *web.Request) *web.Response   { return web.NoContent() }
func (p *Answers) Refused(r *web.Request) *web.Response { return web.Abort(http.StatusForbidden) }
func (p *Answers) Broken(r *web.Request) *web.Response {
	return web.Fail(web.Errorf(http.StatusConflict, "Already closed."))
}
func (p *Answers) Unknown(r *web.Request) *web.Response { return web.RedirectRoute("no.such.route") }
func (p *Answers) Content(r *web.Request) *web.Response { return web.JSON("x") }
func (p *Answers) Cookie(r *web.Request) *web.Response {
	return web.Back().WithCookie(&http.Cookie{Name: "a", Value: "b"})
}
func (p *Answers) Failed(r *web.Request) *web.Response { return web.Fail(errors.New("secret")) }

func visitAnswers(t *testing.T, path string) *livetest.Page {
	t.Helper()
	stored = 0
	lv := livelaravel.New(livelaravel.Config{Templates: fstest.MapFS{
		"names.html":                {Data: []byte(`<main></main>`)},
		"components/name_form.html": {Data: []byte(`<form></form>`)},
		"answers.html": {Data: []byte(`<script setup>import AnswerForm from "./components/answer_form"</script>
<main><p>{{ session("status") }}</p><b>{{ Stored }}</b><i>{{ Page }}</i><u>{{ Loads }}</u><s>{{ Clicks }}</s><AnswerForm /></main>`)},
		"components/answer_form.html": {Data: []byte(`<form id="form" @submit="Save"><input name="name"><em>{{ error("name") }}</em></form>`)},
	}})
	client := laraveltest.New(t, laravel.Options{
		Config: laraveltest.Config(), Env: config.NewEnv(nil), Packages: []laravel.Package{lv},
		Routes: laravel.Routes{Web: func(route *routing.Router, _ *config.Config) {
			route.Get("/answers", livelaravel.Page(&Answers{})).Name("answers.index")
			route.Get("/other", func(*web.Request) *web.Response { return web.Text("other") }).Name("other")
		}},
	})
	return livetest.Visit(t, client.Client, path)
}

func TestBackRefreshesThePageAndFlashesOnce(t *testing.T) {
	page := visitAnswers(t, "/answers?page=2")
	page.Find(`input[name="name"]`).Fill("Asha")
	page.Find("#form").Submit().AssertOK()
	page.AssertSee("<p>Asha saved.</p>").AssertSee("<b>1</b>").AssertSee("<i>2</i>").AssertSee("<u>2</u>")
	page.Call("Click").AssertOK().AssertSee("<s>1</s>").AssertDontSee("Asha saved.")
}

func TestInvalidShowsUnderItsField(t *testing.T) {
	page := visitAnswers(t, "/answers")
	page.Find("#form").Submit().AssertSee("<em>Give it a name.</em>")
	if stored != 0 {
		t.Error("an invalid form was saved")
	}
}

func TestRedirectsGoWhereTheySay(t *testing.T) {
	page := visitAnswers(t, "/answers?page=2")
	page.Call("To", "3").AssertOK().AssertRedirect("/answers?page=3")
	page.Call("Leave").AssertOK().AssertRedirect("/other")
	page.Call("Away").AssertOK().AssertRedirect("https://elsewhere.test/x")
	page.Call("Nothing").AssertOK()
	page.Call("Empty").AssertOK()
	if got := livetest.State[*Answers](page).Loads; got != 1 {
		t.Errorf("HandleParams ran %d times", got)
	}
}

func TestFailuresShowAsTheFrameworkSaysThem(t *testing.T) {
	page := visitAnswers(t, "/answers")
	page.Call("Refused").AssertStatus(http.StatusForbidden)
	page.Call("Broken").AssertStatus(http.StatusConflict).AssertError("Already closed.")
	page.Call("Failed").AssertStatus(http.StatusInternalServerError)
	page.Call("Unknown").AssertStatus(http.StatusInternalServerError)
	page.Call("Content").AssertStatus(http.StatusInternalServerError)
	page.Call("Cookie").AssertStatus(http.StatusInternalServerError)
	if html := page.HTML(); strings.Contains(html, "secret") {
		t.Error("the error's text reached the page")
	}
}
