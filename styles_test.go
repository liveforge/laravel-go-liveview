package live

import (
	"io"
	"net/http/httptest"
	"strings"
	"testing"
)

type TagChip struct {
	Component
	Label string
}

func TestScopedStyle(t *testing.T) {
	Register[TagChip]()
	e, err := engineWith(t, map[string]string{
		"components/tag_chip.html": `<span class="chip"><b>{{.Label}}</b></span>
<style scoped>
  /* a comment */
  .chip, .chip > b:hover { color: red }
  @media (min-width: 600px) { .chip::before { content: "#" } }
  @keyframes pop { from { opacity: 0 } }
</style>`,
		"todo.html": `<div><script setup>import TagChip from "./components/tag_chip"</script><TagChip label="new" /><span class="chip">page</span></div>`,
	})
	if err != nil {
		t.Fatal(err)
	}
	attr := scopeAttr("tag-chip")
	got, err := e.render(&todo{})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(got, `<span `+attr+` class="chip"><b `+attr+`>new</b></span>`) || !strings.Contains(got, `<span class="chip">page</span>`) || strings.Contains(got, "<style") {
		t.Fatalf("render: %s", got)
	}
	css := e.bundle().css
	for _, want := range []string{
		`.chip[` + attr + `],.chip > b[` + attr + `]:hover{ color: red }`,
		`@media (min-width: 600px){.chip[` + attr + `]::before{ content: "#" } }`,
		`@keyframes pop{ from { opacity: 0 } }`,
	} {
		if !strings.Contains(css, want) {
			t.Errorf("css missing\n  %s\nin\n%s", want, css)
		}
	}
	if tag := string(e.bundle().scriptTag("/_live", "")); !strings.Contains(tag, `<link rel="stylesheet" href="/_live/components.css?v=`) {
		t.Fatalf("link: %s", tag)
	}
	w := httptest.NewRecorder()
	e.Runtime().ServeHTTP(w, httptest.NewRequest("GET", "/_live/components.css", nil))
	b, _ := io.ReadAll(w.Result().Body)
	if w.Code != 200 || string(b) != css || !strings.HasPrefix(w.Header().Get("Content-Type"), "text/css") {
		t.Fatalf("served %d %q", w.Code, b)
	}
	if _, err := engineWith(t, map[string]string{"components/tag_chip.html": `<i></i><style scoped>.a{color:{{.C}}}</style>`, "todo.html": `<p></p>`}); err == nil || !strings.Contains(err.Error(), "can't hold template actions") {
		t.Fatalf("actions: %v", err)
	}
}
