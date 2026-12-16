package live

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type devCachePage struct {
	Component
	Name string
}

// In development a render reuses the parsed templates until a file
// changes, and picks up an edit on the next render.
func TestDevTemplatesParseOnlyWhenAFileChanges(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "dev_cache_page.html")
	os.WriteFile(file, []byte(`<p>hello {{ Name }}</p>`), 0o644)
	e, err := New(Config{Templates: os.DirFS(dir), Dev: true})
	if err != nil {
		t.Fatal(err)
	}
	a, err := e.templates()
	if err != nil {
		t.Fatal(err)
	}
	if b, _ := e.templates(); b != a {
		t.Error("an unchanged render parsed again")
	}
	if got, _ := e.render(&devCachePage{Name: "ann"}); !strings.Contains(got, "<p>hello ann</p>") {
		t.Fatalf("first render: %s", got)
	}

	os.WriteFile(file, []byte(`<p>bye {{ Name }}</p>`), 0o644)
	later := time.Now().Add(time.Second)
	os.Chtimes(file, later, later)
	if got, _ := e.render(&devCachePage{Name: "ann"}); !strings.Contains(got, "<p>bye ann</p>") {
		t.Errorf("after an edit: %s", got)
	}

	e.devChanged()
	c, _ := e.templates()
	if d, _ := e.templates(); c == a || d != c {
		t.Error("devChanged didn't make the next render parse once")
	}
}
