package formtest

import (
	"fmt"
	"net/url"
	"strings"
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

// RankForm's pointers tell a field left empty from a zero.
type RankForm struct {
	live.Component
	Rank     *int64
	RegionID int64
	Kind     string
	Tags     []string
}

var ranks []string

func (f *RankForm) Rules() validation.Rules {
	return validation.For(f, rule.Field(&f.Rank, rule.Required, rule.Min(0)).Label("Rank"), rule.Field(&f.Kind, rule.Max(3)))
}

func (f *RankForm) Save(r *web.Request) *web.Response {
	ranks = append(ranks, fmt.Sprintf("%d %d %s %v", *f.Rank, f.RegionID, f.Kind, f.Tags))
	return web.Back()
}

var _ = live.Register[RankForm]()

type Ranks struct{ live.Component }

func TestPointersRadiosAndLists(t *testing.T) {
	ranks = nil
	files := fstest.MapFS{
		"ranks.html": {Data: []byte(`<script setup>
import RankForm from "./components/rank_form"
const editing = ref({ rank: null, region_id: 0, kind: "b", tags: ["x"] })
</script>
<main><RankForm v-bind="editing" /></main>`)},
		"components/rank_form.html": {Data: []byte(`<script setup>import { Input, Combobox } from "live/ui"</script>
<form id="f" @submit="Save"><Input v-model="Rank" type="number" /><Combobox v-model="RegionID" url="/regions" placeholder="None" />
<input type="radio" v-model="Kind" value="a"><input type="radio" v-model="Kind" value="b">
<input type="checkbox" v-model="Tags" value="x"><input type="checkbox" v-model="Tags" value="y"></form>`)},
	}
	client := laraveltest.New(t, laravel.Options{
		Config: laraveltest.Config(), Env: config.NewEnv(nil), Packages: []laravel.Package{livelaravel.New(livelaravel.Config{Templates: files})},
		Routes: laravel.Routes{Web: func(route *routing.Router, _ *config.Config) { livelaravel.Live("/", &Ranks{}) }},
	})
	page := livetest.Visit(t, client.Client, "/")
	is := func(sel string, want int) {
		t.Helper()
		if n := page.Count(sel); n != want {
			t.Errorf("%d of %s, want %d in\n%s", n, sel, want, page.HTML())
		}
	}
	is(`input[name="rank"][value]`, 0)       // nil shows nothing
	is(`select[name="region_id"] option`, 1) // an id of 0 is none chosen
	if strings.Contains(page.HTML(), `&#34;value&#34;:&#34;0&#34;`) {
		t.Error("the list takes 0 for a choice")
	}
	is(`input[name="kind"][value="b"][checked]`, 1)
	is(`input[name="kind"][checked]`, 1)
	is(`input[type="checkbox"][value="x"][checked]`, 1)
	is(`input[type="checkbox"][checked]`, 1)

	submit := func(v url.Values) { page.Find("#f").Component().Submit("Save", v) }
	submit(url.Values{"rank": {""}, "kind": {"a"}, "tags[]": {"y"}})
	page.AssertSee("The Rank field is required.")
	is(`input[name="kind"][value="a"][checked]`, 1) // as they were left
	is(`input[type="checkbox"][value="y"][checked]`, 1)
	is(`input[type="checkbox"][checked]`, 1)
	submit(url.Values{"rank": {"0"}, "kind": {"a"}, "tags[]": {"y", "x"}, "region_id": {"3"}})
	if len(ranks) != 1 || ranks[0] != "0 3 a [y x]" {
		t.Errorf("saved %q", ranks)
	}
	is(`input[name="rank"][value="0"]`, 1)
}
