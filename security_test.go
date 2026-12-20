package live

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"testing/fstest"
)

func TestPageHeaders(t *testing.T) {
	e := engine(t)
	h := e.Page(func() any { return &counter{} })
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/", nil))
	for _, kv := range pageHeaders {
		if got := rec.Header().Get(kv[0]); got != kv[1] {
			t.Errorf("%s: %q, want %q", kv[0], got, kv[1])
		}
	}

	// The host's own value stays.
	rec = httptest.NewRecorder()
	rec.Header().Set("X-Frame-Options", "DENY")
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/", nil))
	if v := rec.Header().Values("X-Frame-Options"); len(v) != 1 || v[0] != "DENY" {
		t.Errorf("X-Frame-Options %q, want the host's DENY", v)
	}

	// A navigate's reply gets them too.
	rec = httptest.NewRecorder()
	req := httptest.NewRequest("GET", "/", nil)
	req.Header.Set("X-Live-Navigate", "1")
	h.ServeHTTP(rec, req)
	if rec.Header().Get("X-Content-Type-Options") != "nosniff" || rec.Header().Get("X-Frame-Options") != "SAMEORIGIN" {
		t.Errorf("navigate headers: %v", rec.Header())
	}

	off, err := New(Config{Templates: os.DirFS("testdata"), NoSecurityHeaders: true})
	if err != nil {
		t.Fatal(err)
	}
	rec = httptest.NewRecorder()
	off.Page(func() any { return &counter{} }).ServeHTTP(rec, httptest.NewRequest("GET", "/", nil))
	for _, kv := range pageHeaders {
		if got := rec.Header().Get(kv[0]); got != "" {
			t.Errorf("NoSecurityHeaders: %s is %q", kv[0], got)
		}
	}
	// Scripts keep nosniff.
	rec = httptest.NewRecorder()
	off.Runtime().ServeHTTP(rec, httptest.NewRequest("GET", "/_live/live.js", nil))
	if rec.Code != 200 || rec.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Errorf("live.js: %d %v", rec.Code, rec.Header())
	}
}

func TestRuntimeNosniff(t *testing.T) {
	e, err := New(Config{Templates: fstest.MapFS{
		"components/price_badge.html": {Data: []byte("<b>{{.Name}}</b><script setup>console.log(1)</script><style scoped>b{color:red}</style>")},
		"chips.html":                  {Data: []byte(`<script setup>import PriceBadge from "./components/price_badge"</script><PriceBadge name="x" />`)},
	}})
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{"/_live/live.js", "/_live/errors.js", "/_live/components.js", "/_live/components.css"} {
		rec := httptest.NewRecorder()
		e.Runtime().ServeHTTP(rec, httptest.NewRequest("GET", p, nil))
		if rec.Code != 200 || rec.Header().Get("X-Content-Type-Options") != "nosniff" {
			t.Errorf("%s: %d %v", p, rec.Code, rec.Header())
		}
		if rec.Header().Get("X-Frame-Options") != "" {
			t.Errorf("%s: a script gets no page headers", p)
		}
	}
}

func TestNonce(t *testing.T) {
	e, err := New(Config{
		Templates: fstest.MapFS{
			"components/price_badge.html": {Data: []byte("<b>{{.Name}}</b><script setup>console.log(1)</script><style scoped>b{color:red}</style>")},
			"chips.html":                  {Data: []byte(`<script setup>import PriceBadge from "./components/price_badge"</script><PriceBadge name="x" /><Suspense><u>{{.Late}}</u><slot:fallback><i>wait</i></slot:fallback></Suspense>`)},
		},
		Nonce: func(r *http.Request) string { return r.Header.Get("X-Test-Nonce") },
	})
	if err != nil {
		t.Fatal(err)
	}
	h := e.Page(func() any { return &chipsPage{} })
	req := httptest.NewRequest("GET", "/", nil)
	req.Header.Set("X-Test-Nonce", "abc123")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	body := rec.Body.String()
	head := body[:strings.Index(body, "</head>")]
	for _, want := range []string{
		`<style nonce="abc123">lv-fallback{`,
		`/components.css?v=` + e.bundle().cssHash + `" nonce="abc123">`,
		`/components.js?v=` + e.bundle().hash + `" nonce="abc123"></script>`,
		`/live.js?v=` + e.client().hash + `" nonce="abc123"></script>`,
	} {
		if !strings.Contains(head, want) {
			t.Errorf("head has no %s: %s", want, head)
		}
	}
	if strings.Contains(body[len(head):], "<style") {
		t.Errorf("a fallback's style is the head's: %s", body)
	}

	// A navigate's layout text marks the nonce, so its key is the same
	// from one request to the next; the reply carries the nonce.
	nav := func(nonce string) navReply {
		req := httptest.NewRequest("GET", "/", nil)
		req.Header.Set("X-Test-Nonce", nonce)
		req.Header.Set("X-Live-Navigate", "1")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		var r navReply
		if err := json.Unmarshal(rec.Body.Bytes(), &r); err != nil {
			t.Fatalf("navigate: %v %s", err, rec.Body)
		}
		return r
	}
	a, b := nav("first1"), nav("second2")
	if a.Nonce != "first1" || b.Nonce != "second2" || a.Layout != b.Layout || strings.Contains(a.Text, "first1") || !strings.Contains(a.Text, `nonce="`+nonceMark+`"`) {
		t.Fatalf("navigate replies: %+v %+v", a, b)
	}

	// Without a nonce, no attribute.
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/", nil))
	if strings.Contains(rec.Body.String(), "nonce=") {
		t.Errorf("no nonce, yet: %s", rec.Body)
	}
}

// PriceBadge has a script and a scoped style, so its page links
// components.js and components.css.
type PriceBadge struct {
	Component
	Name string
}

var _ = Register[PriceBadge]()

type chipsPage struct{}

func (*chipsPage) Template() string      { return "chips" }
func (*chipsPage) Late() (string, error) { return "late", nil }

func TestMarkNonce(t *testing.T) {
	for _, c := range []struct {
		text, nonce, want string
		marked            bool
	}{
		{`<script nonce="n1"></script>`, "n1", `<script nonce="` + nonceMark + `"></script>`, true},
		{`<script></script>`, "n1", `<script></script>`, false},
		{`<script nonce="n1"></script>`, "", `<script nonce="n1"></script>`, false},
		// A mark already in the text would be filled in too: the nonce stays.
		{"<p>\x01</p><script nonce=\"n1\"></script>", "n1", "<p>\x01</p><script nonce=\"n1\"></script>", false},
	} {
		got, marked := markNonce(c.text, c.nonce)
		if got != c.want || marked != c.marked {
			t.Errorf("markNonce(%q, %q) = %q %v, want %q %v", c.text, c.nonce, got, marked, c.want, c.marked)
		}
	}
}

// The debug page is a page: its headers, and its style's nonce.
func TestDebugPageNonce(t *testing.T) {
	e, err := New(Config{Templates: os.DirFS("testdata"), Dev: true, Nonce: func(*http.Request) string { return "abc123" }})
	if err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	e.Debug().ServeHTTP(rec, httptest.NewRequest("GET", "/_live/debug/", nil))
	if !strings.Contains(rec.Body.String(), `<style nonce="abc123">`) || rec.Header().Get("X-Frame-Options") != "SAMEORIGIN" {
		t.Fatalf("debug page: %v %s", rec.Header(), rec.Body)
	}
}
