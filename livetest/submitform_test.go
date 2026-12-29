package livetest

import (
	"context"
	"net/http"
	"net/url"
	"testing"
	"testing/fstest"

	live "github.com/liveforge/laravel-go-liveview"
)

type orderPage struct{ Got orderForm }

type orderForm struct {
	Name, Size string
	Rush       bool
}

func (*orderPage) Template() string { return "order_page" }
func (p *orderPage) Save(ctx context.Context, f orderForm) error {
	p.Got = f
	return nil
}

func TestSubmitForm(t *testing.T) {
	e, err := live.New(live.Config{Templates: fstest.MapFS{"order_page.html": {Data: []byte(
		`<form id="order" @submit="Save"><input name="name" value="old"><select name="size"><option>S</option><option selected>M</option></select><input type="checkbox" name="rush"></form>`)}}})
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	mux.Handle("/", e.Page(func() any { return &orderPage{} }))
	mux.Handle("/_live/", e.Runtime())
	page := New(t, mux).Visit("/")
	page.SubmitForm("#order", url.Values{"name": {"Mug"}, "rush": {"1"}})
	if got := State[*orderPage](page).Got; got != (orderForm{"Mug", "M", true}) {
		t.Errorf("%+v", got)
	}
}
