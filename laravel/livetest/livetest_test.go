package livetest_test

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"slices"
	"testing"

	"go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/laraveltest"
	"go.laravel.com/routing"
	"go.laravel.com/validation"
	"go.laravel.com/validation/rule"
	"go.laravel.com/web"
	"go.laravel.com/webtest"

	live "github.com/liveforge/laravel-go-liveview"
	livelaravel "github.com/liveforge/laravel-go-liveview/laravel"
	"github.com/liveforge/laravel-go-liveview/laravel/livetest"
)

type OrderForm struct {
	Name string `json:"name"`
}

func (f *OrderForm) Rules() validation.Rules {
	return validation.For(f, rule.Field(&f.Name, rule.Required, rule.Max(10)))
}

type Orders struct {
	Request  *web.Request
	Greeting string
	Orders   []string
	Query    string      `live:"client"`
	Receipt  live.Upload `accept:"image/*" max:"5MB"`
	Total    live.Async[int]
}

type OrderCount struct {
	N int `json:"n"`
}

// Count counts the orders in the background, and tells the browser.
func (p *Orders) Count(ctx context.Context) error {
	n := len(p.Orders)
	p.Total.Start(ctx, func(ctx context.Context) (int, error) { return n, nil })
	return live.Send(ctx, OrderCount{N: n})
}

func (p *Orders) Connected(ctx context.Context) error {
	if p.Request == nil || p.Request != livelaravel.Request(ctx) {
		return errors.New("missing current request")
	}
	p.Greeting = "Welcome"
	return nil
}

func (p *Orders) Add(ctx context.Context, f OrderForm) error {
	p.Orders = append(p.Orders, f.Name)
	return nil
}

func (p *Orders) Remove(ctx context.Context, i int) error {
	if i >= len(p.Orders) {
		return &live.PublicError{Msg: "no such order"}
	}
	p.Orders = slices.Delete(p.Orders, i, i+1)
	return nil
}

func (p *Orders) Checkout(ctx context.Context) error {
	if len(p.Orders) == 0 {
		return errors.New("empty")
	}
	live.PushNavigate(ctx, "/thanks")
	return nil
}

type BasketItem struct {
	Name string `json:"name"`
	Qty  int    `json:"qty"`
}

func (i *BasketItem) Rules() validation.Rules {
	return validation.For(i, rule.Field(&i.Name, rule.Required))
}

type BasketForm struct {
	Items []BasketItem `json:"items"`
}

func (p *Orders) Place(ctx context.Context, f BasketForm) error {
	for _, it := range f.Items {
		p.Orders = append(p.Orders, fmt.Sprintf("%s x%d", it.Name, it.Qty))
	}
	return nil
}

func app(t *testing.T) *laravel.App {
	lv := livelaravel.New(livelaravel.Config{Templates: os.DirFS("testdata")})
	a, err := laravel.New(laravel.Options{
		Config: laraveltest.Config(), Env: config.NewEnv(nil), Packages: []laravel.Package{lv},
		Routes: laravel.Routes{Web: func(route *routing.Router, _ *config.Config) {
			livelaravel.Live("/orders", &Orders{})
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { a.Close() })
	return a
}

func TestPage(t *testing.T) {
	page := livetest.Visit(t, webtest.New(t, app(t)), "/orders")
	page.AssertSee("<h1>Welcome</h1>") // Connected ran
	if livetest.State[*Orders](page).Request != nil {
		t.Fatal("request retained after Connected")
	}

	page.Submit("Add", url.Values{"name": {""}}).AssertInvalid("name").AssertSee("The name field is required.")
	page.Submit("Add", url.Values{"name": {"far too long a name"}}).AssertInvalid("name")
	page.Submit("Add", url.Values{"name": {"pens"}}).AssertValid().AssertSee("<li>pens</li>").AssertDontSee("required")
	page.Submit("Add", url.Values{"name": {"cups"}}).AssertValid()

	page.Call("Remove", 0).AssertOK().AssertDontSee("<li>pens</li>").AssertSee("<li>cups</li>")
	page.Call("Remove", 5).AssertError("no such order")
	if livetest.State[*Orders](page).Request != nil {
		t.Fatal("request retained after failed event")
	}

	page.Set("Query", "a<b").AssertSee("q=a<b")

	page.Upload("Receipt", webtest.FakeImage("", "r.png", 4, 4)).AssertSee("<s>r.png</s>")
	big := webtest.FakeImage("", "big.png", 4, 4)
	big.Content = append(big.Content, make([]byte, 3<<20)...)
	page.Upload("Receipt", big).AssertSee("<s>big.png</s>") // past the framework's body limit
	big.Content = append(big.Content, make([]byte, 3<<20)...)
	page.Upload("Receipt", big).AssertSee("larger than 5MB")
	page.Upload("Receipt", webtest.FakeFile("", "r.exe", 1)).AssertSee("not an accepted file type")

	page.Call("Count").AssertSent(OrderCount{N: 1}).AssertSent(OrderCount{}).Receive().AssertSee("<b>total=1</b>")

	page.Submit("Place", url.Values{"items[0].name": {""}, "items[1].name": {"ink"}, "items[1].qty": {"2"}}).AssertInvalid("items.0.name")
	page.Submit("Place", url.Values{"items[0].name": {"pads"}, "items[0].qty": {"x"}}).AssertInvalid("items.0.qty")
	page.Submit("Place", url.Values{"items[0].name": {"pads"}, "items[0].qty": {"4"}}).AssertValid().AssertSee("<li>pads x4</li>")

	page.Call("Checkout").AssertRedirect("/thanks")
}
