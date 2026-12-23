package loadtest

import (
	"errors"
	"fmt"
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
	"github.com/liveforge/laravel-go-liveview/ui"
)

type level struct{ Name string }

type Levels struct {
	live.LiveComponent
	Loads  int `live:"-"`
	Clicks int
}

var levels []level

func seed(n int) {
	levels = nil
	for i := 1; i <= n; i++ {
		levels = append(levels, level{fmt.Sprintf("Level %02d", i)})
	}
}

func (p *Levels) Levels(r *web.Request) (ui.Rows[level], error) {
	p.Loads++
	if r.URL.Query().Has("fail") {
		return ui.Rows[level]{}, errors.New("no rows")
	}
	q := ui.QueryOf(r.URL.Query())
	var found []level
	for _, l := range levels {
		if strings.Contains(l.Name, q.Search) {
			found = append(found, l)
		}
	}
	from := min(q.Offset(), len(found))
	return ui.Rows[level]{Items: found[from:min(from+q.Limit(), len(found))], Total: len(found), Query: q}, nil
}

func (p *Levels) Click(r *web.Request) { p.Clicks++ }

func (p *Levels) Add(r *web.Request, name string) *web.Response {
	levels = append([]level{{name}}, levels...)
	return web.Back()
}

type Tab struct {
	live.LiveComponent
}

func (t *Tab) Name(r *web.Request) (string, error) { return "tab " + r.URL.Query().Get("tab"), nil }

var _ = live.Register[Tab]()

type Tabs struct {
	live.LiveComponent
}

func (p *Tabs) To(r *web.Request, tab string) { live.PushPatch(r, "?tab="+tab) }

func visit(t *testing.T, path string) *livetest.Page {
	t.Helper()
	lv := livelaravel.New(livelaravel.Config{Templates: fstest.MapFS{
		"levels.html": {Data: []byte(`<script setup>import { DataTable } from "live/ui"</script>
<main><i>{{ Clicks }}</i><DataTable :rows="Levels" noun="level"><slot:column key="name" label="Name" sortable v-slot="{ row }">{{ row.Name }}</slot:column></DataTable></main>`)},
		"tabs.html": {Data: []byte(`<script setup>import Tab from "./components/tab"</script>
<main><Tab /></main>`)},
		"components/tab.html": {Data: []byte(`<b>{{ Name }}</b>`)},
	}})
	client := laraveltest.New(t, laravel.Options{
		Config: laraveltest.Config(), Env: config.NewEnv(nil), Packages: []laravel.Package{lv},
		Routes: laravel.Routes{Web: func(route *routing.Router, _ *config.Config) {
			livelaravel.Live("/levels", &Levels{})
			livelaravel.Live("/tabs", &Tabs{})
		}},
	})
	return livetest.Visit(t, client.Client, path)
}

func loads(page *livetest.Page) int { return livetest.State[*Levels](page).Loads }

func TestATableOfRowsMovesTheAddressItself(t *testing.T) {
	seed(25)
	page := visit(t, "/levels?show=all")
	page.AssertSee("Level 10").AssertDontSee("Level 11").AssertSee("25")

	page.Find(".lu-data-table").Component().Call("GoTo", 2).AssertRedirect("?page=2&show=all")
	page.Follow().AssertSee("Level 11").AssertSee("Level 20").AssertDontSee("Level 10").AssertDontSee("Level 21")

	page.Find(".lu-sort-button").Click().AssertRedirect("?show=all&sort=name")
	page.Follow().AssertSee("Level 01").AssertSee(`aria-sort="ascending"`)

	page.Find(".lu-data-table").Component().Submit("Search", map[string][]string{"q": {"Level 2"}}).AssertRedirect("?q=Level+2&show=all&sort=name")
	page.Follow().AssertSee("Level 25").AssertDontSee("Level 01")
}

func TestRowsLoadOnlyWhenTheAddressOrTheDataChanged(t *testing.T) {
	seed(3)
	page := visit(t, "/levels")
	if n := loads(page); n != 1 {
		t.Fatalf("opening the page loaded the rows %d times", n)
	}
	page.Call("Click").AssertSee("<i>1</i>").AssertSee("Level 03")
	if n := loads(page); n != 1 {
		t.Errorf("an event that changes neither loaded the rows: %d", n)
	}
	page.Call("Add", "Level 99").AssertSee("Level 99").AssertSee("4")
	if n := loads(page); n != 2 {
		t.Errorf("web.Back loaded the rows %d times in all, want 2", n)
	}
}

func TestAComponentLoadsAgainWithTheAddress(t *testing.T) {
	page := visit(t, "/tabs?tab=one")
	page.AssertSee("tab one").Call("To", "two").Follow().AssertSee("tab two")
}
