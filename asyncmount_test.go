package live

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"testing/fstest"
	"time"
)

// Facility mounts slowly: gate says what it finds.
type Facility struct {
	Component
	ID     int
	Name   string
	Found  string   `live:"-"`
	Kinds  []string `live:"-"`
	secret string
	Saved  int `live:"-"`
}

var loaderGate, loaderStopped = make(chan any, 1), make(chan int, 4)

func (l *Facility) Mount(ctx context.Context) error {
	if l.ID == 0 {
		l.Found = "new"
		return nil
	}
	select {
	case v := <-loaderGate:
		if err, ok := v.(error); ok {
			return err
		}
		l.Found, l.Kinds, l.secret = v.(string), []string{"a", "b"}, "kept"
		return nil
	case <-ctx.Done():
		loaderStopped <- l.ID
		return ctx.Err()
	}
}

func (l *Facility) Save(ctx context.Context) error {
	if l.secret != "kept" {
		return errors.New("saved before it loaded")
	}
	l.Saved++
	return nil
}

type Unloaded struct {
	Component
	N int
}

func (u *Unloaded) Inc(ctx context.Context) error { u.N++; return nil }

var _, _ = Register[Facility](), Register[Unloaded]()

type loads struct {
	ID    int
	Shown bool
	Tick  int
}

func (*loads) Template() string                         { return "loads" }
func (p *loads) Open(ctx context.Context, id int) error { p.ID, p.Shown = id, true; return nil }
func (p *loads) Close(ctx context.Context) error        { p.Shown = false; return nil }
func (p *loads) Draw(ctx context.Context) error         { p.Tick++; return nil }

func loadsSession(t *testing.T, tag string) (*Session, *browser) {
	t.Helper()
	e, err := engineWith(t, map[string]string{
		"loads.html":               `<script setup>import Facility from "./components/facility"</script><i>{{.Tick}}</i>{{if .Shown}}` + tag + `{{end}}`,
		"components/facility.html": `<form title="a > b"><b>{{.Name}} {{.Found}}</b>{{if .Loading}}<s>wait</s>{{end}}{{range .Kinds}}<u>{{.}}</u>{{end}}<button type="button" @click="Save">{{.Saved}}</button></form>`,
	})
	if err != nil {
		t.Fatal(err)
	}
	loaderGate = make(chan any, 1)
	s, _ := newSession(e, &loads{})
	if _, err := s.renderRoot(context.Background()); err != nil {
		t.Fatal(err)
	}
	b := newBrowser()
	b.apply(t, s.Render().Trees)
	return s, b
}

func (b *browser) taken(t *testing.T, s *Session, p Patch) {
	t.Helper()
	if p.Error != "" {
		t.Fatal(p.Error)
	}
	b.apply(t, p.Trees)
	b.same(t, s)
}

// comes waits for a load's result, and applies it.
func (b *browser) comes(t *testing.T, s *Session) {
	t.Helper()
	for _, m := range waitOut(t, s) {
		b.apply(t, m.Trees)
	}
	b.same(t, s)
}

func seen(t *testing.T, s *Session, want ...string) {
	t.Helper()
	for _, w := range want {
		not := strings.HasPrefix(w, "!")
		if strings.Contains(s.html(), strings.TrimPrefix(w, "!")) == not {
			t.Fatalf("want %s in %s", w, s.html())
		}
	}
}

func withID(id int) map[string]any { return map[string]any{"$args": []any{float64(id)}} }

func TestAsyncMount(t *testing.T) {
	ctx := context.Background()
	s, b := loadsSession(t, `<Facility :id=".ID" name="row" async />`)
	b.taken(t, s, s.Event(ctx, "Open", withID(1)))
	seen(t, s, `data-lv-loading="1"`, "<b>row </b>", "<s>wait</s>", "!<u>")
	if p := s.ComponentEvent(ctx, "c1", "Save", nil); !strings.Contains(p.Error, "still loading") {
		t.Fatalf("Save ran: %+v", p)
	}
	b.taken(t, s, s.Event(ctx, "Draw", nil)) // the page draws meanwhile
	seen(t, s, `data-lv-loading="1"`)
	loaderGate <- "loaded"
	b.comes(t, s)
	seen(t, s, "!data-lv-loading", "loaded</b>", "!<s>", "<u>a</u><u>b</u>")
	b.taken(t, s, s.ComponentEvent(ctx, "c1", "Save", nil))
	seen(t, s, ">1</button>")
	b.taken(t, s, s.Event(ctx, "Draw", nil))
	seen(t, s, "loaded</b>", "!data-lv-loading")

	// Another record: it loads again; a third cancels the second's.
	b.taken(t, s, s.Event(ctx, "Open", withID(2)))
	seen(t, s, `data-lv-loading="2"`)
	b.taken(t, s, s.Event(ctx, "Open", withID(3)))
	seen(t, s, `data-lv-loading="3"`)
	if got := <-loaderStopped; got != 2 {
		t.Fatal(got)
	}
	loaderGate <- "third"
	b.comes(t, s)
	seen(t, s, "<b>row third</b>", "!data-lv-loading")

	// Closing cancels it.
	b.taken(t, s, s.Event(ctx, "Open", withID(4)))
	b.taken(t, s, s.Event(ctx, "Close", nil))
	if got := <-loaderStopped; got != 4 {
		t.Fatal(got)
	}
}

func TestAsyncMountFails(t *testing.T) {
	ctx := context.Background()
	s, b := loadsSession(t, `<Facility :id=".ID" name="row" async />`)
	b.taken(t, s, s.Event(ctx, "Open", withID(1)))
	loaderGate <- &PublicError{Msg: "No <answer>."}
	b.comes(t, s)
	seen(t, s, "data-lv-failed", `title="a &gt; b"><div class="lv-load-error"`, "No &lt;answer&gt;.", `lv-click="$load"`, "<b>row </b>", "!<s>")
	if p := s.ComponentEvent(ctx, "c1", "Save", nil); p.Error == "" {
		t.Fatal("Save ran on what didn't load")
	}
	b.taken(t, s, s.ComponentEvent(ctx, "c1", "$load", nil))
	seen(t, s, `data-lv-loading="1"`, "!data-lv-failed", "!Try again", "<s>wait</s>")
	loaderGate <- "loaded"
	b.comes(t, s)
	seen(t, s, "loaded</b>", "!data-lv-loading")
	if p := s.ComponentEvent(ctx, "c1", "$load", nil); p.Error != "" || strings.Contains(s.html(), "data-lv-loading") {
		t.Fatalf("it loaded again: %+v", p)
	}
}

// Without async, and with :async false, the page waits for Mount.
func TestMountWaitsByDefault(t *testing.T) {
	for _, tag := range []string{`<Facility :id=".ID" />`, `<Facility :id=".ID" :async="eq .ID 9" />`} {
		s, b := loadsSession(t, tag)
		loaderGate <- "loaded"
		b.taken(t, s, s.Event(context.Background(), "Open", withID(1)))
		seen(t, s, "loaded</b>", "!data-lv-loading")
	}
}

func TestAsyncNeedsAMount(t *testing.T) {
	_, err := engineWith(t, map[string]string{"loads.html": "<script setup>import Unloaded from './components/unloaded'</script>\n<Unloaded async />", "components/unloaded.html": `<b @click="Inc">{{.N}}</b>`})
	if want := "loads.html:2: <Unloaded async>: Unloaded has no Mount to run in the background"; err == nil || !strings.Contains(fmt.Sprint(err), want) {
		t.Fatal(err)
	}
}

// What says :if="Loading" is marked for the browser, which shows it once
// the delay of the load's tag, or the app's, has passed.
func TestAsyncDelay(t *testing.T) {
	for _, c := range []struct {
		app       time.Duration
		tag, want string
	}{
		{0, `<Facility :id="ID" async />`, `data-lv-delay="200"`},
		{time.Second, `<Facility :id="ID" async />`, `data-lv-delay="1000"`},
		{-1, `<Facility :id="ID" async />`, "!data-lv-delay"},
		{0, `<Facility :id="ID" async delay="0" />`, "!data-lv-delay"},
		{time.Second, `<Facility :id="ID" async delay="50" />`, `data-lv-delay="50"`},
		{0, `<Facility :id="ID" async :delay="ID * 7" />`, `data-lv-delay="7"`},
	} {
		e, err := New(Config{LoadingDelay: c.app, Templates: fstest.MapFS{
			"loads.html":               {Data: []byte(`<script setup>import Facility from "./components/facility"</script><template :if="Shown">` + c.tag + `</template>`)},
			"components/facility.html": {Data: []byte(`<form><s :if="Loading" class="a">wait</s><b :else>{{ Found }}</b><i :if="!Loading">ready</i><button type="button" @click="Save"></button></form>`)},
		}})
		if err != nil {
			t.Fatal(err)
		}
		loaderGate = make(chan any, 1)
		s, _ := newSession(e, &loads{})
		if _, err := s.renderRoot(context.Background()); err != nil {
			t.Fatal(err)
		}
		b := newBrowser()
		b.apply(t, s.Render().Trees)
		b.taken(t, s, s.Event(context.Background(), "Open", withID(1)))
		seen(t, s, c.want, `<s data-lv-wait class="a">wait</s>`)
		loaderGate <- "loaded"
		b.comes(t, s)
		seen(t, s, "!data-lv-delay", "!data-lv-wait", "<b>loaded</b><i>ready</i>")
	}
}

func TestDelayIsANumberAndGoesWithAsync(t *testing.T) {
	for tag, want := range map[string]string{
		`<Facility async delay="soon" />`: `loads.html:2: <Facility delay="soon">: it is how many milliseconds`,
		`<Facility delay="5" />`:          `loads.html:2: <Facility delay>: Facility has no prop "delay"`,
	} {
		_, err := engineWith(t, map[string]string{"loads.html": "<script setup>import Facility from './components/facility'</script>\n" + tag, "components/facility.html": `<b @click="Save">{{ Name }}</b>`})
		if !strings.Contains(fmt.Sprint(err), want) {
			t.Errorf("%s: %v", tag, err)
		}
	}
}
