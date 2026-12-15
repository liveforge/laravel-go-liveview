package devtool

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A live component's tag completes the events it emits after @, hovers
// and jumps to the Emit call, and reports what the engine refuses (a DOM
// event, a value that isn't a handler) and an event it never emits.
func TestLSPComponentEvents(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "handlers", "components")
	os.MkdirAll(dir, 0o755)
	os.WriteFile(filepath.Join(root, "go.mod"), []byte("module app\n"), 0o644)
	os.WriteFile(filepath.Join(dir, "editor.go"), []byte(`package components

import (
	"context"

	live "github.com/paulmanoni/laravel-go-liveview"
)

type Editor struct {
	live.LiveComponent
	ID int
}

func (e *Editor) Save(ctx context.Context) error {
	return live.Emit(ctx, "saved", e.ID, "done")
}

func (e *Editor) Close(ctx context.Context) error {
	return live.Emit(ctx, "closed")
}

type Badge struct {
	live.Component
	Label string
}
`), 0o644)
	os.WriteFile(filepath.Join(dir, "page.go"), []byte(`package components

import (
	"context"

	live "github.com/paulmanoni/laravel-go-liveview"
)

type Page struct {
	live.LiveComponent
}

func (p *Page) Saved(ctx context.Context, id int, msg string) error { return nil }
`), 0o644)
	c := start(t, root)
	uri := pathURI(filepath.Join(dir, "page.html"))
	lines := []string{
		`<div>`,                                 // 0
		`  <Editor :id="1" @saved="Saved" @ />`, // 1
		`  <Editor :id="1" @click="Saved" @closed="x()" />`, // 2
		`  <Editor :id="1" @saevd="Saved" />`,               // 3
		`  <Badge label="a" @ />`,                           // 4
		`</div>`,                                            // 5
	}
	text := strings.Join(lines, "\n")
	var notes []map[string]any
	c.notify("textDocument/didOpen", map[string]any{"textDocument": map[string]any{"uri": uri, "languageId": "html", "version": 1, "text": text}})
	at := func(line, col int) map[string]any {
		return map[string]any{"textDocument": map[string]any{"uri": uri}, "position": position{line, col}}
	}
	col := func(line int, s string) int { return strings.Index(lines[line], s) }

	res := string(c.call("textDocument/completion", at(1, col(1, "@ ")+1), &notes))
	for _, want := range []string{`"label":"@saved"`, `"label":"@closed"`, `emitted by Save(e.ID, \"done\")`, `"newText":"@saved=\"$1\""`} {
		if !strings.Contains(res, want) {
			t.Errorf("event completion lacks %s: %s", want, res)
		}
	}
	if strings.Contains(res, `"label":"@click"`) {
		t.Errorf("a live component's tag offers DOM events: %s", res)
	}
	res = string(c.call("textDocument/completion", at(4, col(4, "@ ")+1), nil))
	if !strings.Contains(res, `"label":"@click"`) {
		t.Errorf("a component's tag lost its DOM events: %s", res)
	}
	res = string(c.call("textDocument/hover", at(1, col(1, "@saved")+2), nil))
	if !strings.Contains(res, `live.Emit(ctx, \"saved\", e.ID, \"done\")`) || !strings.Contains(res, "Editor.Save emits saved") {
		t.Errorf("event hover: %s", res)
	}
	res = string(c.call("textDocument/definition", at(1, col(1, "@saved")+2), nil))
	if !strings.Contains(res, "editor.go") || !strings.Contains(res, `"line":14`) {
		t.Errorf("event definition: %s", res)
	}

	diags := fmt.Sprint(notes)
	for _, want := range []string{
		"<Editor @click>: Editor is a live component, so its DOM events are its own",
		`<Editor @closed="x()">: name a handler, as @closed="Drop"`,
		"<Editor @saevd>: Editor never emits saevd, so this handler never runs (did you mean saved?)",
	} {
		if !strings.Contains(diags, want) {
			t.Errorf("diagnostics lack %q: %s", want, diags)
		}
	}
	if strings.Contains(diags, "Editor @saved") || strings.Contains(diags, "<Badge @") || strings.Contains(diags, "<Editor @=") {
		t.Errorf("a valid event is reported: %s", diags)
	}
	if !strings.Contains(diags, "severity:2") {
		t.Errorf("the never-emitted event isn't a warning: %s", diags)
	}
}
