package live

import (
	"context"
	"encoding/json"
	"html/template"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
	"testing/fstest"
)

type DeskDocument struct{ Component }
type ShopDocument struct {
	Component
	Title    string `default:"Shop"`
	Children Node
}
type BadDocument struct {
	Component
	Children string
}

var (
	_ = Register[DeskDocument]()
	_ = Register[ShopDocument]()
	_ = Register[BadDocument]()
)

type composedPage struct {
	View, Heading string
	Count         int
}

func (p *composedPage) Template() string              { return p.View }
func (p *composedPage) Title() string                 { return p.Heading }
func (p *composedPage) Add(ctx context.Context) error { p.Count++; return nil }

const deskImport = `<script setup>import DeskDocument from "./desk_document"</script>`
const deskMarkup = `<!doctype html><html><head><title>{{ Title }} · Desk</title></head><body><main>{{ Children }}</main></body></html>`

func TestComposedDocuments(t *testing.T) {
	fsys := fstest.MapFS{
		"desk_document.html": {Data: []byte(deskMarkup)},
		"shop_document.html": {Data: []byte(`<html><head><title>{{.Title}}</title></head><body><aside>{{.Children}}</aside></body></html>`)},
		"app_layout.html":    {Data: []byte(`<html><body>default{{.Children}}</body></html>`)},
		"first.html":         {Data: []byte(deskImport + `<DeskDocument title="A &amp; &lt;b&gt;"><button @click="Add">{{ Count }}</button></DeskDocument>`)},
		"second.html":        {Data: []byte(deskImport + `<DeskDocument><p>next</p></DeskDocument>`)},
		"third.html":         {Data: []byte(`<script setup>import ShopDocument from "./shop_document"</script><ShopDocument><p>shop</p></ShopDocument>`)},
	}
	e, err := New(Config{Templates: fsys, Layout: "AppLayout", Dev: true})
	if err != nil {
		t.Fatal(err)
	}
	get := func(view, title, key string) (*httptest.ResponseRecorder, navReply) {
		w := httptest.NewRecorder()
		req := httptest.NewRequest("GET", "/"+view, nil)
		if key != "" {
			req.Header.Set("X-Live-Navigate", "1")
			req.Header.Set("X-Live-Layout", key)
		}
		e.Page(func() any { return &composedPage{View: view, Heading: title} }).ServeHTTP(w, req)
		var nav navReply
		if key != "" {
			if err := json.Unmarshal(w.Body.Bytes(), &nav); err != nil {
				t.Fatal(err, w.Body)
			}
		}
		return w, nav
	}
	w, _ := get("first", "ignored", "")
	doc := w.Body.String()
	for _, want := range []string{"<html>", "<title>A &amp; &lt;b&gt; · Desk</title>", "/live.js?", "<main>", "<button", "data-lv-session="} {
		if strings.Count(doc, want) != 1 {
			t.Fatalf("want %q once in %s", want, doc)
		}
	}
	m := regexp.MustCompile(`data-lv-session="([^"]+)"`).FindStringSubmatch(doc)
	s := e.borrow(m[1], sameBrowser(httptest.NewRequest("GET", "/", nil), w))
	s.Render()
	patch := s.Event(context.Background(), "Add", nil)
	if s.page.(*composedPage).Count != 1 || len(patch.Trees) == 0 || strings.Contains(s.html(), "<html>") {
		t.Fatal(patch, s.html())
	}
	_, one := get("first", "ignored", "none")
	_, two := get("second", "Next", one.Layout)
	if one.Title != "A & <b>" || two.Title != "Next" || !strings.Contains(two.Root, "<p>next</p>") {
		t.Fatal(one, two)
	}
	shell := two.Text
	if two.Ops != nil {
		shell = applySteps(one.Text, two.Ops)
	}
	if !strings.Contains(shell, "<title>Next · Desk</title>") {
		t.Fatal(shell)
	}
	_, three := get("third", "", two.Layout)
	if three.Ops != nil {
		three.Text = applySteps(shell, three.Ops)
	}
	if !strings.Contains(three.Text, "<title>Shop</title>") || !strings.Contains(three.Text, "<aside>") {
		t.Fatal(three)
	}
	w, _ = get("third", "From page", "")
	if !strings.Contains(w.Body.String(), "<title>From page</title>") {
		t.Fatal(w.Body)
	}
}

func TestDocumentDiagnostics(t *testing.T) {
	for _, body := range []string{`<div><DeskDocument>nested</DeskDocument></div>`, `<DeskDocument>a</DeskDocument><DeskDocument>b</DeskDocument>`, `<DeskDocument><DeskDocument>b</DeskDocument></DeskDocument>`} {
		_, err := engineWith(t, map[string]string{"desk_document.html": deskMarkup, "shop.html": deskImport + body})
		if err == nil || !strings.Contains(err.Error(), "only page root") {
			t.Fatal(body, err)
		}
	}
	_, err := engineWith(t, map[string]string{"bad_document.html": deskMarkup})
	if err == nil || !strings.Contains(err.Error(), "BadDocument.Children") {
		t.Fatal(err)
	}
	e, err := engineWith(t, map[string]string{"desk_document.html": deskMarkup, "shop.html": deskImport + `<DeskDocument>ok</DeskDocument>`})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = e.layoutFor(&sidePage{layout: "Other"}); err == nil || !strings.Contains(err.Error(), "conflicts") {
		t.Fatal(err)
	}
}

type activeRouteKey struct{}

func TestComposedNavigationAndReload(t *testing.T) {
	fsys := fstest.MapFS{
		"desk_document.html": {Data: []byte(`<script setup>import Card from "./components/card"</script>
 <!doctype html><html><head><title>{{ Title }}</title><script>initDesk()</script></head>
 <body><nav>{{ activeRoute() }}</nav><Card title="Frame">{{ Children }}</Card></body></html>`)},
		"components/card.html": {Data: []byte(`<section>{{.Children}}</section>`)},
		"first.html":           {Data: []byte(deskImport + `<DeskDocument title="One"><p>page one</p></DeskDocument>`)},
		"second.html":          {Data: []byte(deskImport + `<DeskDocument title="Two"><p>page two</p></DeskDocument>`)},
	}
	e, err := New(Config{Templates: fsys, Dev: true, ContextFuncs: func(ctx context.Context) template.FuncMap {
		return template.FuncMap{"activeRoute": func() string { v, _ := ctx.Value(activeRouteKey{}).(string); return v }}
	}})
	if err != nil {
		t.Fatal(err)
	}
	var browser *httptest.ResponseRecorder
	var sid string
	page := func(view string) http.Handler { return e.Page(func() any { return &composedPage{View: view} }) }
	get := func(h http.Handler, path string) navReply {
		req := httptest.NewRequest("GET", path, nil)
		if browser != nil {
			req = sameBrowser(req, browser)
		}
		req = req.WithContext(context.WithValue(req.Context(), activeRouteKey{}, path))
		req.Header.Set("X-Live-Navigate", "1")
		req.Header.Set("X-Live-Session", sid)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		if browser == nil {
			browser = w
		}
		var nav navReply
		if err := json.Unmarshal(w.Body.Bytes(), &nav); err != nil {
			t.Fatal(err, w.Body)
		}
		return nav
	}
	first := get(page("first"), "/one")
	if strings.Count(first.Text, "<script>initDesk()</script>") != 1 || !strings.Contains(first.Text, "<nav>/one</nav><section>\x00</section>") {
		t.Fatal(first)
	}
	sid = regexp.MustCompile(`data-lv-session="([^"]+)"`).FindStringSubmatch(first.Root)[1]
	s := pendingOf(e, sid)
	s.handle(context.Background(), clientMsg{T: "join"})
	h := page("second")
	next := get(h, "/two")
	if next.Patch == nil || next.Title != "Two" || !strings.Contains(next.Text, "<nav>/two</nav>") || !strings.Contains(s.html(), "page two") {
		t.Fatal(next, s.html())
	}
	fsys["second.html"].Data = []byte(deskImport + `<DeskDocument title="Updated"><p>updated</p></DeskDocument>`)
	e.devChanged()
	if nav := get(h, "/two"); nav.Title != "Updated" || !strings.Contains(nav.Text, "<title>Updated</title>") {
		t.Fatal(nav)
	}
}
