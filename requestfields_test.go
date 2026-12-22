package live

import (
	"context"
	"errors"
	"net/http/httptest"
	"net/url"
	"reflect"
	"regexp"
	"strings"
	"testing"
)

type AddressCard struct {
	LiveComponent
	Url  *url.URL
	Seen string
}

func (c *AddressCard) Init() { c.Seen = c.Url.RequestURI() }
func (c *AddressCard) Read(ctx context.Context) error {
	c.Seen = c.Url.RequestURI()
	c.Url.Path = "/changed"
	return nil
}

var _ = Register[AddressCard]()

type AddressShell struct {
	Layout
	Location *url.URL
	Children Node
	Seen     string
}

func (l *AddressShell) Init() { l.Seen = l.Location.Path }

var _ = Register[AddressShell]()

type addressPage struct {
	URL           *url.URL
	Owned         *url.URL `live:"-"`
	Tab           string   `live:"url=tab"`
	Initial, Seen string
}

func (*addressPage) Template() string { return "address" }
func (p *addressPage) Mount()         { p.Initial = p.URL.RequestURI(); p.URL.Path = "/mutated" }
func (p *addressPage) HandleParams(ctx context.Context) error {
	if p.URL.Query().Has("reject") {
		return errors.New("rejected")
	}
	p.Seen = p.URL.RequestURI()
	return nil
}
func (p *addressPage) Read(ctx context.Context) error {
	p.Seen = p.URL.RequestURI()
	p.URL.Path = "/other"
	return nil
}
func (p *addressPage) Change(ctx context.Context) error { p.Tab = "new"; return nil }

func TestInjectedAddresses(t *testing.T) {
	e, err := engineWith(t, map[string]string{
		"address.html":                 `<script setup>import AddressCard from "./components/address_card"</script><main>{{.URL.Path}}|{{.URL.RawQuery}}<AddressCard /></main>`,
		"components/address_card.html": `<div>{{.Url.Path}}|{{.Url.RawQuery}}</div>`,
		"address_shell.html":           `<html><body><nav>{{.Seen}}</nav>{{.Children}}</body></html>`,
	})
	if err != nil {
		t.Fatal(err)
	}
	load := func(path string) *Session {
		rec := httptest.NewRecorder()
		e.Page(func() any { return &addressPage{Owned: &url.URL{Path: "/mine"}} }).ServeHTTP(rec, httptest.NewRequest("GET", path, nil))
		id := regexp.MustCompile(`data-lv-session="([^"]+)"`).FindStringSubmatch(rec.Body.String())
		if len(id) == 0 || !strings.Contains(rec.Body.String(), "<nav>/items</nav>") {
			t.Fatal(rec.Body.String())
		}
		s := e.borrow(id[1], sameBrowser(httptest.NewRequest("GET", "/", nil), rec))
		s.Render()
		return s
	}
	ctx := context.Background()
	s := load("/items?filter=a&tab=one")
	other := load("/items?filter=b")
	p := s.page.(*addressPage)
	card := s.comps[s.byCID["c1"]].inst.Interface().(*AddressCard)
	if p.Initial != "/items?filter=a&tab=one" || p.Seen != p.Initial || card.Seen != p.Initial || p.Owned.Path != "/mine" || p.URL == card.Url || p.URL == s.req.URL {
		t.Fatalf("%+v %+v", p, card)
	}
	for _, tab := range []string{"two", "one", "two"} {
		path := "/items?filter=a&tab=" + tab
		if patch := s.patchTo(ctx, path); patch.URL != path || p.Seen != path {
			t.Fatalf("patch %s: %+v %+v", path, p, patch)
		}
		s.ComponentEvent(ctx, "c1", "Read", nil)
		if card.Seen != path || card.Url.Path != "/items" || p.URL.Path != "/items" {
			t.Fatalf("child: %+v %+v", card, p)
		}
	}
	s.Event(ctx, "Change", nil)
	if p.URL.RawQuery != "filter=a&tab=new" || card.Url.RawQuery != p.URL.RawQuery {
		t.Fatal(p.URL, card.Url)
	}
	s.patchTo(ctx, "?tab=failed&reject=1")
	s.Event(ctx, "Read", nil)
	if p.Seen != "/items?filter=a&tab=new" || p.URL.RequestURI() != p.Seen || other.page.(*addressPage).URL.RawQuery != "filter=b" {
		t.Fatal(p.Seen, p.URL, other.page)
	}
	if err := setField(p, "URL.Path", "/bad"); err == nil {
		t.Fatal("browser overwrote an address")
	}
	ct, err := describe(reflect.TypeFor[AddressCard]())
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := ct.props["url"]; ok {
		t.Fatal("address exposed as prop")
	}
}

func TestInjectedAddressTags(t *testing.T) {
	for _, v := range []any{&struct {
		URL *url.URL `live:"client"`
	}{}, &struct {
		Url *url.URL `live:"url"`
	}{}} {
		if err := checkHooks(reflect.TypeOf(v), true); err == nil || !strings.Contains(err.Error(), "injected") {
			t.Fatal(err)
		}
	}
}

type urlOnlyPage struct{ URL *url.URL }

func (*urlOnlyPage) Template() string { return "url_only" }

func TestAddressAloneDoesNotEnablePatches(t *testing.T) {
	e, err := engineWith(t, map[string]string{"url_only.html": `<main>{{ URL.Path }}</main>`})
	if err != nil {
		t.Fatal(err)
	}
	w := httptest.NewRecorder()
	e.Page(Proto(&urlOnlyPage{})).ServeHTTP(w, httptest.NewRequest("GET", "/list", nil))
	m := regexp.MustCompile(`data-lv-session="([^"]+)"`).FindStringSubmatch(w.Body.String())
	if len(m) == 0 || !strings.Contains(w.Body.String(), "<main>/list</main>") {
		t.Fatal(w.Body.String())
	}
	s := e.borrow(m[1], sameBrowser(httptest.NewRequest("GET", "/", nil), w))
	patch := s.patchTo(context.Background(), "?next=1")
	if len(patch.JS) != 1 || patch.JS[0].Op != "visit" || s.page.(*urlOnlyPage).URL.RawQuery != "" {
		t.Fatal(patch)
	}
}
