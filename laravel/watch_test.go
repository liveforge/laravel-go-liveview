package livelaravel_test

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"time"

	"go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/crypt"
	"go.laravel.com/db"
	"go.laravel.com/db/sqlite"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"
	"go.laravel.com/pagination"
	"go.laravel.com/routing"
	"go.laravel.com/web"

	live "github.com/liveforge/laravel-go-liveview"
	livelaravel "github.com/liveforge/laravel-go-liveview/laravel"
	"github.com/liveforge/laravel-go-liveview/laravel/livetest"
)

type Gadget struct {
	ID     int64
	Name   string
	Secret crypt.Encrypted[string]
	Seen   time.Time
}

// Gadgets is the page of a table: the address says which page.
type Gadgets struct {
	live.Watch[Gadget]
}

func (*Gadgets) Template() string { return "gadgets" }

func (*Gadgets) Rows(r *web.Request) (*pagination.Paginator[Gadget], error) {
	return model.Query[Gadget]().OrderBy("id").Paginate(r, pagination.Page{Number: pageOf(r), Size: 5})
}

func (*Gadgets) Who(r *web.Request) (string, error) { return r.Header.Get("X-Who"), nil }

func (*Gadgets) Rename(r *web.Request, id int64, name string) error {
	g, err := model.Find[Gadget](r, id)
	if err != nil {
		return err
	}
	return model.Update(r, &g, db.Values{"name": name})
}

// Fail writes, and the transaction takes it back.
func (*Gadgets) Fail(r *web.Request) error {
	_ = db.Transaction(r, func(ctx context.Context) error {
		_ = model.Create(ctx, &Gadget{Name: "never"})
		return fmt.Errorf("rolled back")
	})
	return nil
}

type queries struct {
	sync.Mutex
	list []string
}

func (q *queries) add(s string) { q.Lock(); q.list = append(q.list, s); q.Unlock() }
func (q *queries) take() (rows, counts int) {
	q.Lock()
	defer q.Unlock()
	for _, s := range q.list {
		switch {
		case !strings.HasPrefix(strings.ToLower(s), "select") || !strings.Contains(s, "gadgets"):
		case strings.Contains(strings.ToLower(s), "count("):
			counts++
		default:
			rows++
		}
	}
	q.list = nil
	return rows, counts
}

func gadgetApp(t *testing.T, n int) (*laraveltest.Client, context.Context, *queries) {
	t.Helper()
	q := &queries{}
	cfg := config.FromEnv(config.NewEnv(map[string]string{
		"APP_ENV": "testing", "APP_KEY": crypt.GenerateKey(crypt.AES256CBC), "SESSION_DRIVER": "memory",
		"DATABASE_URL": "sqlite:" + filepath.Join(t.TempDir(), "test.sqlite"),
	}))
	lv := livelaravel.New(livelaravel.Config{Templates: fstest.MapFS{"gadgets.html": {Data: []byte(
		`<b>{{ Who }}</b><button @click='Rename(1, "mine")'>x</button><button id="fail" @click="Fail">x</button><ul><li :for="_, g := range Rows.Items">{{ g.Name }}:{{ g.Secret.Value }}:{{ g.Seen.Year }}</li></ul>`)}}})
	var actx context.Context
	client := laraveltest.New(t, laravel.Options{
		Config: cfg, Packages: []laravel.Package{lv},
		Drivers: []db.Driver{livelaravel.CountingDriver(sqlite.Driver, q.add)},
		Routes: laravel.Routes{Web: func(route *routing.Router, _ *config.Config) {
			route.Get("/gadgets", livelaravel.Page(&Gadgets{}))
			route.Get("/setup", func(r *web.Request) *web.Response {
				actx = context.WithoutCancel(r.Context())
				return web.NoContent()
			})
		}},
	})
	client.Get("/setup")
	if _, err := db.From(actx).Exec(actx, `create table gadgets (id integer primary key, name text not null, secret text not null, seen datetime not null)`); err != nil {
		t.Fatal(err)
	}
	for i := range n {
		if err := model.Create(actx, &Gadget{Name: fmt.Sprint("g", i+1), Secret: crypt.NewEncrypted("s"), Seen: time.Date(2020, 1, 2, 0, 0, 0, 0, time.UTC)}); err != nil {
			t.Fatal(err)
		}
	}
	q.take()
	return client, actx, q
}

// A model's writes reach the pages that watch it, with nothing else said,
// and pages that show the same rows ask for them once. Each keeps its own
// visitor.
func TestWatchModels(t *testing.T) {
	client, ctx, q := gadgetApp(t, 4)
	var pages []*livetest.Page
	for i := range 30 {
		pages = append(pages, livetest.Visit(t, client.NewBrowser().WithHeader("X-Who", fmt.Sprint("visitor", i, ".")).Client, "/gadgets"))
	}
	if rows, _ := q.take(); rows != 30 {
		t.Errorf("30 first loads asked %d times", rows)
	}
	g, err := model.Find[Gadget](ctx, 2)
	if err != nil {
		t.Fatal(err)
	}
	q.take()
	if err := model.Update(ctx, &g, db.Values{"name": "renamed"}); err != nil {
		t.Fatal(err)
	}
	for i, p := range pages {
		p.Receive().AssertSee("renamed:s:2020").AssertSee(fmt.Sprint("visitor", i, "."))
	}
	if rows, counts := q.take(); rows != 1 || counts != 1 {
		t.Errorf("30 pages asked for the rows %d times and the total %d times", rows, counts)
	}
	time.Sleep(1100 * time.Millisecond)

	pages[0].Find("button").Click().AssertSee("mine")
	pages[1].Receive().AssertSee("mine")
	time.Sleep(1100 * time.Millisecond)

	if err := model.Create(ctx, &Gadget{Name: "new", Secret: crypt.NewEncrypted("t")}); err != nil {
		t.Fatal(err)
	}
	for _, p := range pages[2:4] {
		for !strings.Contains(p.Receive().HTML(), "new:t") {
		}
	}
	time.Sleep(1100 * time.Millisecond)
	q.take()
	pages[0].Find("#fail").Click()
	time.Sleep(300 * time.Millisecond)
	if rows, _ := q.take(); rows != 0 {
		t.Errorf("a write taken back loaded pages: %d", rows)
	}
}

// Someone else's row on another page of the list asks nothing.
func TestWatchLongTable(t *testing.T) {
	client, ctx, q := gadgetApp(t, 12)
	first := livetest.Visit(t, client.NewBrowser().Client, "/gadgets")
	second := livetest.Visit(t, client.NewBrowser().Client, "/gadgets?page=2")
	g, _ := model.Find[Gadget](ctx, 7)
	q.take()
	if err := model.Update(ctx, &g, db.Values{"name": "seven"}); err != nil {
		t.Fatal(err)
	}
	second.Receive().AssertSee("seven")
	first.Receive().AssertPushed("stale")
	if rows, _ := q.take(); rows != 1 {
		t.Errorf("asked %d times", rows)
	}
	first.Call("$refresh").AssertPushed("fresh")
	if rows, _ := q.take(); rows != 1 {
		t.Errorf("the button asked %d times", rows)
	}
}

func pageOf(r *web.Request) int { return max(1, strings.Count(r.URL.RawQuery, "page=2")*2) }
