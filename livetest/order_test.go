package livetest_test

import (
	"net/http"
	"strings"
	"testing"
	"testing/fstest"

	live "github.com/liveforge/laravel-go-liveview"
	"github.com/liveforge/laravel-go-liveview/livetest"
)

type manyParts struct {
	On bool
	N  int
}

func (*manyParts) Template() string { return "many_parts" }
func (p *manyParts) Show()          { p.On = true }

// The same markup in several places of a page is sent once: a page of more
// than ten parts takes it in the order it comes.
func TestManyPartsTakeTheSameMarkup(t *testing.T) {
	e, err := live.New(live.Config{Templates: fstest.MapFS{"many_parts.html": {Data: []byte(
		`<button @click="Show">x</button>` + strings.Repeat(`<i>{{ N }}</i>`, 5) + "<div>" + strings.Repeat("filler ", 500) + "</div>" +
			strings.Repeat(`<b></b><p :if="On">{{ On }}</p>`, 12))}}})
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	mux.Handle("/", e.Page(func() any { return &manyParts{} }))
	mux.Handle("/_live/", e.Runtime())
	page := livetest.New(t, mux).Visit("/")
	if n := page.Find("button").Click().Count("p"); n != 12 {
		t.Errorf("%d parts", n)
	}
}
