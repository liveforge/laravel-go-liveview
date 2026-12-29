package livetest

import (
	"context"
	"net/http"
	"testing"
	"testing/fstest"

	live "github.com/liveforge/laravel-go-liveview"
)

type echoList struct{ Rows []int }

type echoChanged struct{}

func (p *echoList) Template() string { return "echo_list" }

func (p *echoList) Connected(ctx context.Context) error {
	live.Listen(ctx, "echo", func(context.Context, echoChanged) error { return nil })
	return nil
}

func (p *echoList) Add(ctx context.Context) error {
	p.Rows = append(p.Rows, len(p.Rows)+1)
	live.Publish(ctx, "echo", echoChanged{})
	return nil
}

// A page that hears its own message has a patch on its way when the test
// acts again: the test's page catches up, as a browser does.
func TestActingWhileAnUpdateIsOnItsWay(t *testing.T) {
	e, err := live.New(live.Config{Templates: fstest.MapFS{"echo_list.html": {Data: []byte(
		`<button @click="Add">add</button><p :if="len(Rows) == 0">none</p><ul :else><li :for="_, r := range Rows" id="r{{ r }}">row {{ r }}</li></ul>`)}}})
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	mux.Handle("/", e.Page(func() any { return &echoList{} }))
	mux.Handle("/_live/", e.Runtime())
	for range 50 {
		page := New(t, mux).Visit("/").AssertSee("none")
		page.Call("Add").AssertSee("row 1").AssertDontSee("none")
		page.Call("Add").AssertSee("row 2")
		page.Find("button").Click().AssertSee("row 3")
	}
}

func TestClipShowsAnErrorPagesTitle(t *testing.T) {
	if got := clip("<!DOCTYPE html><html><head><title>orders.html:3: no field &#34;Nam&#34;</title>"); got != `orders.html:3: no field "Nam"` {
		t.Error(got)
	}
}
