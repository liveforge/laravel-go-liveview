package devtool

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A live.Watch is the engine's: no prop of a component, which it makes
// live, and nothing a template reads or completes.
func TestWatchIsNoPropAndNoField(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "pages")
	os.MkdirAll(dir, 0o755)
	os.WriteFile(filepath.Join(root, "go.mod"), []byte("module app\n"), 0o644)
	p := filepath.Join(dir, "table.go")
	os.WriteFile(p, []byte(`package pages

import live "github.com/liveforge/laravel-go-liveview"

type Table struct {
	live.Component
	live.Watch[Row]
	Others live.Watch[Other]
	Title  string
}

type Row struct{ ID int }
type Other struct{ ID int }
`), 0o644)
	c := fileComponents(p)[0]
	if len(c.Props) != 1 || c.Props[0].Name != "title" || !c.Live {
		t.Errorf("props %v, live %v", c.Props, c.Live)
	}

	lsp := start(t, root)
	uri := pathURI(filepath.Join(dir, "table.html"))
	var notes []map[string]any
	lsp.notify("textDocument/didOpen", map[string]any{"textDocument": map[string]any{"uri": uri, "languageId": "html", "version": 1, "text": "<p>{{ Titel }}</p>\n<p>{{ "}})
	res := string(lsp.call("textDocument/completion", map[string]any{"textDocument": map[string]any{"uri": uri}, "position": position{1, 6}}, &notes))
	if !strings.Contains(res, `"label":"Title"`) || strings.Contains(res, `"label":"Others"`) || strings.Contains(res, `"label":"Watch"`) {
		t.Errorf("completion: %s", res)
	}
	if d := fmt.Sprint(notes); !strings.Contains(d, "Titel (did you mean Title?)") {
		t.Errorf("a Watch hid the misspelled field: %s", d)
	}
}

// live.Pure is a promise, not a type the component is made from.
func TestPureIsNoPropAndNoBase(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "components")
	os.MkdirAll(dir, 0o755)
	os.WriteFile(filepath.Join(root, "go.mod"), []byte("module app\n"), 0o644)
	p := filepath.Join(dir, "table.go")
	os.WriteFile(p, []byte(`package components

import live "github.com/liveforge/laravel-go-liveview"

type Table struct {
	live.Pure
	live.LiveComponent
	Title string
}

type Plain struct {
	live.Pure
	Title string
}
`), 0o644)
	cs := fileComponents(p)
	if len(cs) != 1 || cs[0].base != "" || len(cs[0].Props) != 1 || !cs[0].Live {
		t.Fatalf("components %+v", cs)
	}

	lsp := start(t, root)
	uri := pathURI(filepath.Join(dir, "table.html"))
	var notes []map[string]any
	lsp.notify("textDocument/didOpen", map[string]any{"textDocument": map[string]any{"uri": uri, "languageId": "html", "version": 1, "text": "<p>{{ Titel }}</p>\n<p>{{ "}})
	res := string(lsp.call("textDocument/completion", map[string]any{"textDocument": map[string]any{"uri": uri}, "position": position{1, 6}}, &notes))
	if !strings.Contains(res, `"label":"Title"`) || strings.Contains(res, `"label":"Pure"`) {
		t.Errorf("completion: %s", res)
	}
	if d := fmt.Sprint(notes); !strings.Contains(d, "Titel (did you mean Title?)") {
		t.Errorf("live.Pure hid the misspelled field: %s", d)
	}
}
