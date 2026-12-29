package live_test

import (
	"context"
	"html/template"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/fstest"
	"time"

	live "github.com/liveforge/laravel-go-liveview"
	"github.com/liveforge/laravel-go-liveview/livetest"
)

// item is a row of a list; rows is what a page of them is, as ui.Rows.
type item struct {
	ID   int
	Name string
}

type itemRows struct {
	Items []item
	Total int
}

// shelf is the pages' database, per test: its pages watch their own T.
type shelf struct {
	sync.Mutex
	items []item
	loads int
}

func (s *shelf) put(id int, name string) {
	s.Lock()
	defer s.Unlock()
	for i := range s.items {
		if s.items[i].ID == id {
			s.items[i].Name = name
			return
		}
	}
	s.items = append(s.items, item{id, name})
}

func (s *shelf) read(n int) itemRows {
	s.Lock()
	defer s.Unlock()
	s.loads++
	return itemRows{Items: append([]item(nil), s.items[:min(n, len(s.items))]...), Total: len(s.items)}
}

func (s *shelf) count() int {
	s.Lock()
	defer s.Unlock()
	return s.loads
}

func watchApp(t *testing.T, tpl string, page func() any) http.Handler {
	t.Helper()
	e, err := live.New(live.Config{Templates: fstest.MapFS{
		"watched.html":       {Data: []byte(tpl)},
		"watching_part.html": {Data: []byte(`<ul @click="Look"><li :for="_, i := range Rows.Items">{{ i.Name }}</li></ul>`)},
	}})
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	mux.Handle("/", e.Page(page))
	mux.Handle("/_live/", e.Runtime())
	return mux
}

const watchedList = `<button @click='Add(1, "mug")'>add</button><button id="look" @click="Look">look</button><ul><li :for="_, i := range Rows.Items">{{ i.Name }}</li></ul>`

type smallItem item // a type per test: pages of other tests still listen

type smallPage struct {
	live.Watch[smallItem]
	s *shelf
}

func (*smallPage) Template() string                             { return "watched" }
func (p *smallPage) Rows(ctx context.Context) (itemRows, error) { return p.s.read(100), nil }
func (*smallPage) Look(ctx context.Context) error               { return nil }
func (p *smallPage) Add(ctx context.Context, id int, name string) error {
	p.s.put(id, name)
	live.Changed[smallItem](ctx, id)
	return nil
}

// A page that shows every row loads again when one changes: itself before
// the reply, the others by a push.
func TestWatch(t *testing.T) {
	smallShelf := &shelf{}
	c := livetest.New(t, watchApp(t, watchedList, func() any { return &smallPage{s: smallShelf} }))
	page, other := c.Visit("/"), c.Visit("/")
	before := smallShelf.count()
	page.Find("button").Click()
	if page.Count("li") != 1 {
		t.Fatalf("its own page didn't load again: %s", page.HTML())
	}
	if other.Receive().Count("li") != 1 {
		t.Fatalf("the other page didn't: %s", other.HTML())
	}
	if n := smallShelf.count() - before; n != 2 {
		t.Errorf("loaded %d times for two pages", n)
	}
	page.Find("#look").Click()
	if n := smallShelf.count() - before; n != 2 {
		t.Errorf("an event that changed nothing loaded it: %d", n)
	}
	smallShelf.put(2, "tote")
	live.Changed[*smallItem](context.Background(), 2) // a job
	if page.Receive().Count("li") != 2 {
		t.Errorf("a change from outside a page: %s", page.HTML())
	}
}

type burstItem item

type burstPage struct {
	Items live.Watch[burstItem]
	s     *shelf
}

func (*burstPage) Template() string                             { return "watched" }
func (p *burstPage) Rows(ctx context.Context) (itemRows, error) { return p.s.read(100), nil }
func (*burstPage) Look()                                        {}
func (p *burstPage) Add(id int, name string)                    {}

// Many changes in a row load a page once a second, and the last is shown.
func TestWatchBurst(t *testing.T) {
	burstShelf := &shelf{}
	c := livetest.New(t, watchApp(t, watchedList, func() any { return &burstPage{s: burstShelf} }))
	page := c.Visit("/")
	before := burstShelf.count()
	for i := range 40 {
		burstShelf.put(1, "v"+strconv.Itoa(i))
		live.Changed[burstItem](context.Background(), 1)
		time.Sleep(5 * time.Millisecond)
	}
	until(t, func() bool { return strings.Contains(page.Receive().HTML(), "v39") })
	if n := burstShelf.count() - before; n > 3 {
		t.Errorf("40 changes in 0.2 seconds loaded it %d times", n)
	}
}

func until(t *testing.T, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(5 * time.Second); !ok(); {
		if time.Now().After(end) {
			t.Fatal("never")
		}
	}
}

type longItem item

type longPage struct {
	live.Watch[longItem]
	s *shelf
}

func (*longPage) Template() string                             { return "watched" }
func (p *longPage) Rows(ctx context.Context) (itemRows, error) { return p.s.read(2), nil }
func (*longPage) Look()                                        {}
func (p *longPage) Add(id int, name string)                    {}

// A page of a longer list loads for a row it shows, and otherwise only
// says the list has changed, until its button is pressed.
func TestWatchLongList(t *testing.T) {
	longShelf := &shelf{}
	for i := range 5 {
		longShelf.put(i+1, "row"+strconv.Itoa(i+1))
	}
	c := livetest.New(t, watchApp(t, watchedList, func() any { return &longPage{s: longShelf} }))
	page := c.Visit("/")
	before := longShelf.count()
	longShelf.put(4, "changed4")
	live.Changed[longItem](context.Background(), 4)
	page.Receive().AssertPushed("stale")
	live.Changed[longItem](context.Background()) // rows it can't know
	if n := longShelf.count() - before; n != 0 {
		t.Errorf("a row it doesn't show loaded it %d times", n)
	}
	page.Call("$refresh").AssertPushed("fresh")
	if n := longShelf.count() - before; n != 1 {
		t.Errorf("the button loaded it %d times", n)
	}
	longShelf.put(2, "changed2")
	live.Changed[longItem](context.Background(), 2)
	if got := page.Receive().HTML(); !strings.Contains(got, "changed2") {
		t.Errorf("a row it shows: %s", got)
	}
}

type partItem item

var partShelf atomic.Pointer[shelf]

type WatchingPart struct {
	live.Component
	live.Watch[partItem]
}

func (*WatchingPart) Rows(ctx context.Context) (itemRows, error) {
	return partShelf.Load().read(9), nil
}
func (*WatchingPart) Look() {}

var _ = live.Register[WatchingPart]()

type partPage struct{ Loads int }

func (*partPage) Template() string { return "watched" }

// A component that watches loads and draws again alone.
func TestWatchInAComponent(t *testing.T) {
	partShelf.Store(&shelf{})
	c := livetest.New(t, watchApp(t, "<script setup>\nimport WatchingPart from \"./watching_part\"\n</script>\n<h1>x</h1><WatchingPart />", func() any { return &partPage{} }))
	page := c.Visit("/")
	partShelf.Load().put(1, "part")
	live.Changed[partItem](context.Background(), 1)
	if page.Receive().Count("li") != 1 {
		t.Errorf("%s", page.HTML())
	}
}

type leftItem item

type leftPage struct {
	live.Watch[leftItem]
	s *shelf
}

func (*leftPage) Template() string                             { return "watched" }
func (p *leftPage) Rows(ctx context.Context) (itemRows, error) { return p.s.read(9), nil }
func (*leftPage) Look()                                        {}
func (p *leftPage) Add(id int, name string)                    {}

// A page nobody looks at waits: its tab is hidden, or closed. It loads
// once when it is looked at again.
func TestWatchWaitsUntilLookedAt(t *testing.T) {
	leftShelf := &shelf{}
	srv := httptest.NewServer(watchApp(t, watchedList, func() any { return &leftPage{s: leftShelf} }))
	defer srv.Close()
	jar, _ := cookiejar.New(nil)
	c := &http.Client{Jar: jar}
	res, err := c.Get(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(res.Body)
	res.Body.Close()
	if !strings.Contains(string(b), "data-lv-watch") {
		t.Fatalf("the browser isn't told to say when it is hidden: %s", b)
	}
	at := srv.URL + "/_live/s/" + regexp.MustCompile(`data-lv-session="([^"]+)"`).FindStringSubmatch(string(b))[1]
	say := func(msg string) {
		res, err := c.Post(at, "application/json", strings.NewReader(msg))
		if err != nil || res.StatusCode != 200 {
			t.Fatal(res, err)
		}
		res.Body.Close()
	}
	stream := func() func() {
		ctx, cancel := context.WithCancel(context.Background())
		r, _ := http.NewRequestWithContext(ctx, "GET", at+"/events", nil)
		res, err := c.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		return func() { cancel(); res.Body.Close(); time.Sleep(50 * time.Millisecond) }
	}
	changes := func(least, most int, why string) {
		t.Helper()
		n := leftShelf.count()
		for range 3 {
			live.Changed[leftItem](context.Background(), 1)
		}
		time.Sleep(1300 * time.Millisecond)
		if got := leftShelf.count() - n; got < least || got > most {
			t.Errorf("%s: loaded %d times, want %d to %d", why, got, least, most)
		}
	}
	say(`{"t":"join","ref":1}`)
	close := stream()
	changes(1, 2, "looked at")
	say(`{"t":"seen","ref":2,"args":{"hidden":true}}`)
	changes(0, 0, "hidden")
	n := leftShelf.count()
	say(`{"t":"seen","ref":3,"args":{"hidden":false}}`)
	time.Sleep(200 * time.Millisecond)
	if got := leftShelf.count() - n; got != 1 {
		t.Errorf("shown again: loaded %d times", got)
	}
	close()
	changes(0, 0, "closed")
	n = leftShelf.count()
	defer stream()()
	time.Sleep(200 * time.Millisecond)
	if got := leftShelf.count() - n; got != 1 {
		t.Errorf("open again: loaded %d times", got)
	}
}

type quietItem item

type quietPage struct {
	live.Watch[quietItem]
	s *shelf
}

func (*quietPage) Template() string { return "watched" }
func (p *quietPage) Rows(ctx context.Context) (itemRows, error) {
	rows := p.s.read(9)
	live.Changed[quietItem](ctx, 1) // as a view counter would
	return rows, nil
}
func (*quietPage) Look()                     {}
func (p *quietPage) Add(id int, name string) {}

// Pages whose load writes what they watch don't keep each other loading.
func TestWatchDoesNotLoop(t *testing.T) {
	quietShelf := &shelf{}
	c := livetest.New(t, watchApp(t, watchedList, func() any { return &quietPage{s: quietShelf} }))
	c.Visit("/")
	c.Visit("/")
	time.Sleep(1500 * time.Millisecond)
	n := quietShelf.count()
	time.Sleep(2500 * time.Millisecond)
	if quietShelf.count() != n {
		t.Errorf("still loading: %d, then %d", n, quietShelf.count())
	}
}

type asker struct{}

func (*asker) Delete(ctx context.Context, id int) error { return nil }

func TestConfirmAttribute(t *testing.T) {
	e, err := live.New(live.Config{Templates: fstest.MapFS{"asker.html": {Data: []byte(
		`<button @click="Delete(1)" confirm="Delete {{ 1 + 1 }}?" confirm-label="Delete" confirm-tone="danger">x</button>` +
			`<button id="b" @click="Delete(1)" :confirm='"Sure " + "?"'>x</button>` +
			`<form action="/x" method="delete" confirm="Really?"></form><p confirm="kept">y</p>`)}}})
	if err != nil {
		t.Fatal(err)
	}
	w := httptest.NewRecorder()
	e.Page(func() any { return &asker{} }).ServeHTTP(w, httptest.NewRequest("GET", "/", nil))
	got := w.Body.String()
	for _, want := range []string{`lv-confirm="Delete 2?"`, `lv-confirm-label="Delete"`, `lv-confirm-tone="danger"`, `lv-confirm="Sure ?"`, `lv-confirm="Really?"`, `<p confirm="kept">`} {
		if !strings.Contains(got, want) {
			t.Errorf("no %s in %s", want, got)
		}
	}
}

type emptyPage struct{}

func (*emptyPage) Template() string { return "empty_page" }

// Go gives every empty struct one address, which a render is found by:
// two visitors of a page with no fields still get their own request.
func TestEmptyPagesDontShareARender(t *testing.T) {
	type who struct{}
	e, err := live.New(live.Config{
		Templates: fstest.MapFS{"empty_page.html": {Data: []byte(`<p>{{ slow }}{{ whoami }}</p>`)}},
		ContextFuncs: func(ctx context.Context) template.FuncMap {
			return template.FuncMap{
				"slow":   func() string { time.Sleep(time.Millisecond); return "" },
				"whoami": func() string { name, _ := ctx.Value(who{}).(string); return name },
			}
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	h := e.Page(func() any { return &emptyPage{} })
	var wg sync.WaitGroup
	for i := range 40 {
		name := "visitor-" + strconv.Itoa(i) + "."
		wg.Go(func() {
			r := httptest.NewRequest("GET", "/", nil)
			w := httptest.NewRecorder()
			h.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), who{}, name)))
			if !strings.Contains(w.Body.String(), "<p>"+name+"</p>") {
				t.Errorf("%s got another's page: %s", name, w.Body)
			}
		})
	}
	wg.Wait()
}
