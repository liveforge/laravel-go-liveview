package requesttest

import (
	"context"
	"testing"
	"testing/fstest"

	"go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/laraveltest"
	"go.laravel.com/routing"
	"go.laravel.com/validation"
	"go.laravel.com/validation/rule"
	"go.laravel.com/web"

	live "github.com/liveforge/laravel-go-liveview"
	livelaravel "github.com/liveforge/laravel-go-liveview/laravel"
	"github.com/liveforge/laravel-go-liveview/laravel/livetest"
)

type NameInput struct {
	Name string `json:"name"`
}

func (f *NameInput) Rules() validation.Rules {
	return validation.For(f, rule.Field(&f.Name, rule.Required).Label("Name"))
}

type NameForm struct {
	live.LiveComponent
	Request *web.Request
}

func (f *NameForm) Save(r *web.Request, in NameInput) error {
	if f.Request != r || livelaravel.Request(r) == nil {
		return live.Errorf("the field is not the handler's request")
	}
	return live.Emit(f.Request, "saved", in.Name)
}

func (f *NameForm) Older(ctx context.Context) error {
	if f.Request != livelaravel.Request(ctx) {
		return live.Errorf("the field is not ctx's request")
	}
	return live.Emit(f.Request, "saved", "older")
}

var _ = live.Register[NameForm]()

type Names struct {
	live.LiveComponent
	Request *web.Request
	Last    string
	Page    string
}

func (p *Names) HandleParams() { p.Page = p.Request.URL.Query().Get("page") }

func (p *Names) Saved(r *web.Request, name string) error {
	p.Last = name
	live.PushPatch(p.Request, "?page=2")
	live.Flash(r, "success", "Saved")
	return nil
}

func (p *Names) Go(r *web.Request, page string) { live.PushPatch(r, "?page="+page) }

func (p *Names) Rename(name string) error { p.Last = name; return nil }

func (p *Names) Label(r *web.Request) string { p.Last = "label"; return r.URL.Path }

func visit(t *testing.T) *livetest.Page {
	t.Helper()
	lv := livelaravel.New(livelaravel.Config{Templates: fstest.MapFS{
		"names.html": {Data: []byte(`<script setup>import NameForm from "./components/name_form"</script>
<main><b>{{ Last }}</b><i>{{ Page }}</i><button @click='Go("3")'>Go</button><NameForm @saved="Saved" /></main>`)},
		"answers.html":                {Data: []byte(`<main></main>`)},
		"components/answer_form.html": {Data: []byte(`<form></form>`)},
		"components/name_form.html":   {Data: []byte(`<form id="form" @submit="Save"><input name="name"><em>{{ error("name") }}</em></form>`)},
	}})
	client := laraveltest.New(t, laravel.Options{
		Config: laraveltest.Config(), Env: config.NewEnv(nil), Packages: []laravel.Package{lv},
		Routes: laravel.Routes{Web: func(route *routing.Router, _ *config.Config) {
			livelaravel.Live("/names", &Names{})
		}},
	})
	return livetest.Visit(t, client.Client, "/names?page=1")
}

func TestAFormSavesWithTheRequestAlone(t *testing.T) {
	page := visit(t)
	page.Find("#form").Submit().AssertSee("The Name field is required.")
	page.Find(`input[name="name"]`).Fill("Asha")
	page.Find("#form").Submit().AssertOK().AssertSee("<b>Asha</b>").AssertRedirect("?page=2").AssertPushed("flash")
}

func TestAContextHandlerSharesItsRequestField(t *testing.T) {
	page := visit(t)
	page.Find("#form").Component().Call("Older").AssertOK()
	page.AssertSee("<b>older</b>")
}

func TestAPageHandlerTakesTheRequest(t *testing.T) {
	page := visit(t)
	page.AssertSee("<i>1</i>").Find("button").Click().AssertOK().AssertRedirect("?page=3")
	page.Call("Go", "4").AssertOK().AssertRedirect("?page=4")
}

func TestOnlyHandlersAreOpenToTheBrowser(t *testing.T) {
	for _, call := range []struct {
		name string
		args []any
	}{{"Rename", []any{"x"}}, {"Label", nil}} {
		page := visit(t)
		page.Call(call.name, call.args...)
		if got := livetest.State[*Names](page).Last; got != "" {
			t.Errorf("the browser called %s", call.name)
		}
	}
}
