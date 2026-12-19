package devtool

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A repeated slot's tag completes its name and attributes, hovers and
// jumps to the row's fields, and reports an attribute the rows lack,
// with the row struct in another file or another package.
func TestLSPRepeatedSlots(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "handlers", "components")
	rows := filepath.Join(root, "handlers", "shared")
	os.MkdirAll(dir, 0o755)
	os.MkdirAll(rows, 0o755)
	os.WriteFile(filepath.Join(root, "go.mod"), []byte("module app\n"), 0o644)
	os.WriteFile(filepath.Join(dir, "form.go"), []byte(`package components

import (
	live "github.com/liveforge/laravel-go-liveview"

	"app/handlers/shared"
)

type Form struct {
	live.Component
	Fields  []Field
	Columns []shared.Column
	Title   live.Node
}
`), 0o644)
	os.WriteFile(filepath.Join(dir, "field.go"), []byte(`package components

import live "github.com/liveforge/laravel-go-liveview"

type Field struct {
	// Name is the input's name.
	Name     string
	Required bool
	Span     int
	Content  live.Slot[string]
}
`), 0o644)
	os.WriteFile(filepath.Join(rows, "column.go"), []byte(`package shared

import live "github.com/liveforge/laravel-go-liveview"

type Column struct {
	Label string
	Cell  live.Slot[int]
}
`), 0o644)
	c := start(t, root)
	uri := pathURI(filepath.Join(dir, "page.html"))
	lines := []string{
		`<Form>`, // 0
		`  <slot:field name="a" required ></slot:field>`,               // 1
		`  <slot:column :if="Busy" label="x" lable="y"></slot:column>`, // 2
		`  <slot:fild></slot:fild>`,                                    // 3
		`  <slot:`,                                                     // 4
		`</Form>`,                                                      // 5
		`<Form ></Form>`,                                               // 6
	}
	text := strings.Join(lines, "\n")
	var notes []map[string]any
	c.notify("textDocument/didOpen", map[string]any{"textDocument": map[string]any{"uri": uri, "languageId": "html", "version": 1, "text": text}})
	at := func(line, col int) map[string]any {
		return map[string]any{"textDocument": map[string]any{"uri": uri}, "position": position{line, col}}
	}
	col := func(line int, s string) int { return strings.Index(lines[line], s) }

	res := string(c.call("textDocument/completion", at(1, col(1, " >")+1), &notes))
	for _, want := range []string{`"label":"span"`, `"label":":span"`, `"label":"as"`, `"insertText":"span=\"$1\""`, `"label":":if"`, `"label":":for"`} {
		if !strings.Contains(res, want) {
			t.Errorf("attribute completion lacks %s: %s", want, res)
		}
	}
	if strings.Contains(res, `"label":"name"`) || strings.Contains(res, `"label":"content"`) {
		t.Errorf("attribute completion offers a set attribute or the slot: %s", res)
	}
	res = string(c.call("textDocument/completion", at(4, len(lines[4])), nil))
	for _, want := range []string{`"label":"field"`, `"label":"column"`, `"label":"title"`} {
		if !strings.Contains(res, want) {
			t.Errorf("slot name completion lacks %s: %s", want, res)
		}
	}
	res = string(c.call("textDocument/hover", at(1, col(1, "name")+1), nil))
	if !strings.Contains(res, "Name string") || !strings.Contains(res, "the input's name") {
		t.Errorf("attribute hover: %s", res)
	}
	res = string(c.call("textDocument/definition", at(2, col(2, "label")+1), nil))
	if !strings.Contains(res, "column.go") || !strings.Contains(res, `"line":5`) {
		t.Errorf("attribute definition: %s", res)
	}

	// A component tag offers the directives with its props.
	res = string(c.call("textDocument/completion", at(6, col(6, " >")+1), nil))
	for _, want := range []string{`"label":":if"`, `"label":":else"`, `"label":":for"`} {
		if !strings.Contains(res, want) {
			t.Errorf("component tag completion lacks %s: %s", want, res)
		}
	}

	diags := fmt.Sprint(notes)
	for _, want := range []string{
		"<slot:column lable>: the slot's rows have no field lable (did you mean label?)",
		"<slot:fild>: Form has no slot fild (did you mean field?)",
	} {
		if !strings.Contains(diags, want) {
			t.Errorf("diagnostics lack %q: %s", want, diags)
		}
	}
	if strings.Contains(diags, "required") || strings.Contains(diags, "slot:field name") || strings.Contains(diags, ":if") {
		t.Errorf("a valid attribute is reported: %s", diags)
	}
}

// A slot tag is the nearest open component's, counting one of the same
// name inside it (#136).
func TestEnclosingComponent(t *testing.T) {
	for text, want := range map[string]int{
		`<Card><Table>|`:                       6,
		`<Card><Table></Table>|`:               0,
		`<Card><Card>x</Card>|`:                0,
		`<Card><Card><Card>x</Card></Card>|`:   0,
		`<Card><Card /><Table></Table>|`:       0,
		`<Card></Card><Table></Table>|`:        -1,
		`<Card><Card>x</Card><Card>|`:          20,
		`<Card><slot:footer><Table>|`:          19,
		`<Card><slot:footer><Table></Table>x|`: 0,
	} {
		off := strings.Index(text, "|")
		got := -1
		if c := enclosingComponent(text[:off], off); c != nil {
			got = c.start
		}
		if got != want {
			t.Errorf("%s: %d, want %d", text, got, want)
		}
	}
}
