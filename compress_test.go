package live

import (
	"compress/gzip"
	"io"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
)

type longList struct{ Rows []int }

func (p *longList) Mount() { p.Rows = make([]int, 500) }

func TestPagesAreGzipped(t *testing.T) {
	for _, c := range []struct {
		accept string
		off    bool
		want   string
	}{
		{"gzip, deflate, br", false, "gzip"}, {"br;q=1.0, GZIP;q=0.5", false, "gzip"}, {"gzip;q=0", false, ""}, {"", false, ""}, {"gzip", true, ""},
	} {
		e, err := New(Config{NoCompression: c.off, Templates: fstest.MapFS{"long_list.html": {Data: []byte(`<ul>{{ range .Rows }}<li class="row">{{ . }}</li>{{ end }}</ul>`)}}})
		if err != nil {
			t.Fatal(err)
		}
		r := httptest.NewRequest("GET", "/", nil)
		r.Header.Set("Accept-Encoding", c.accept)
		w := httptest.NewRecorder()
		e.Page(func() any { return &longList{} }).ServeHTTP(w, r)
		size, body := w.Body.Len(), io.Reader(w.Body)
		if got := w.Header().Get("Content-Encoding"); got != c.want {
			t.Fatalf("%+v: encoded %q", c, got)
		}
		if c.want == "gzip" {
			if body, err = gzip.NewReader(body); err != nil {
				t.Fatal(err)
			}
			if size > 2000 {
				t.Errorf("%d bytes compressed", size)
			}
		}
		if b, err := io.ReadAll(body); err != nil || strings.Count(string(b), `<li class="row">0</li>`) != 500 {
			t.Errorf("%+v: %v, %d bytes", c, err, len(b))
		}
		if !c.off && !strings.Contains(strings.Join(w.Header()["Vary"], ","), "Accept-Encoding") {
			t.Errorf("Vary: %v", w.Header()["Vary"])
		}
	}
}

// Finding a template costs the same however many the app has.
func TestEveryTemplateIsFound(t *testing.T) {
	for _, n := range []int{1, 2, 3, 7, 64, 129} {
		fs := fstest.MapFS{}
		for i := range n {
			name := "t" + strings.Repeat("x", i)
			fs[name+".html"] = &fstest.MapFile{Data: []byte("<p>" + name + "</p>")}
		}
		e, err := New(Config{Templates: fs})
		if err != nil {
			t.Fatal(err)
		}
		set, err := e.templates()
		if err != nil {
			t.Fatal(err)
		}
		for i := range n {
			name := "t" + strings.Repeat("x", i)
			var b strings.Builder
			if err := executeTo(set, &b, name, nil); err != nil || stripMarkers(b.String()) != "<p>"+name+"</p>" {
				t.Fatalf("%d templates: %s: %q %v", n, name, b.String(), err)
			}
		}
	}
}
