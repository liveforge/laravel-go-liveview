package devtool

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Go syntax in a template completes, hovers, jumps and is checked as
// the template language is: bare names are the struct's, a loop's
// variables have its element's type, and calls show their signature.
func TestLSPGoSyntax(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "resources", "views")
	os.MkdirAll(dir, 0o755)
	os.WriteFile(filepath.Join(root, "go.mod"), []byte("module app\n"), 0o644)
	os.WriteFile(filepath.Join(dir, "board.go"), []byte(`package views

import "context"

type Board struct {
	Title string
	Rows  []Row
}

type Row struct {
	Key  string
	Name string
}

// CanEdit says whether the row may be edited.
func (b *Board) CanEdit(r Row) bool { return true }

func (b *Board) Edit(ctx context.Context, key string) error { return nil }
`), 0o644)
	os.WriteFile(filepath.Join(dir, "funcs.go"), []byte(`package views

import "html/template"

var funcs = template.FuncMap{"badge": Badge}

// Badge is a tone's badge.
func Badge(tone, text string) template.HTML { return "" }
`), 0o644)
	c := start(t, root)
	uri := pathURI(filepath.Join(dir, "board.html"))
	lines := []string{
		`{{ for _, row := range Rows }}`,                                 // 0
		`  <b>{{ row.Name }} {{ row.Nmae }}</b>`,                         // 1
		`  {{ if CanEdit(row) }}<i @click="Edit(row.Key)"></i>{{ end }}`, // 2
		`  {{ row. }}`,                    // 3
		`{{ end }}`,                       // 4
		`<p :title="Titel">{{ Tit }}</p>`, // 5
		`{{ for range }}`,                 // 6
		`{{ badge("info", Title) }}`,      // 7
		`<ul><li :for="i, r := range Rows" :title="r.Name">{{ r.Nmea }} {{ i }}</li></ul>`, // 8
		`<label :for="Title">x</label>`, // 9
	}
	text := strings.Join(lines, "\n")
	var notes []map[string]any
	c.notify("textDocument/didOpen", map[string]any{"textDocument": map[string]any{"uri": uri, "languageId": "html", "version": 1, "text": text}})
	at := func(line, col int) map[string]any {
		return map[string]any{"textDocument": map[string]any{"uri": uri}, "position": position{line, col}}
	}
	col := func(line int, s string) int { return strings.Index(lines[line], s) }

	// row. lists Row's fields.
	res := string(c.call("textDocument/completion", at(3, col(3, "row.")+4), &notes))
	if !strings.Contains(res, `"label":"Key"`) || !strings.Contains(res, `"label":"Name"`) || strings.Contains(res, `"label":"Title"`) {
		t.Errorf("row. completion: %s", res)
	}
	// A bare word: the struct's fields and methods, the variables in scope, the functions.
	res = string(c.call("textDocument/completion", at(5, col(5, "Tit")+3), nil))
	for _, want := range []string{`"label":"Title"`, `"label":"CanEdit"`, `"label":"printf"`} {
		if !strings.Contains(res, want) {
			t.Errorf("bare completion lacks %s: %s", want, res)
		}
	}
	res = string(c.call("textDocument/completion", at(2, col(2, "row)")+2), nil))
	if !strings.Contains(res, `"label":"row"`) {
		t.Errorf("a variable doesn't complete: %s", res)
	}
	// After for … range: the fields worth ranging, bare.
	res = string(c.call("textDocument/completion", at(6, col(6, "range")+6), nil))
	if !strings.Contains(res, `"label":"Rows"`) || strings.Contains(res, `"label":"Title"`) {
		t.Errorf("for range completion: %s", res)
	}
	// An event's argument completes as an action.
	res = string(c.call("textDocument/completion", at(2, col(2, "row.Key")+4), nil))
	if !strings.Contains(res, `"label":"Key"`) {
		t.Errorf("event argument completion: %s", res)
	}

	// Hover: a method called with arguments, a variable, a loop field.
	res = string(c.call("textDocument/hover", at(2, col(2, "CanEdit")+2), nil))
	if !strings.Contains(res, "CanEdit(r Row) bool") || !strings.Contains(res, "whether the row may be edited") {
		t.Errorf("CanEdit hover: %s", res)
	}
	res = string(c.call("textDocument/hover", at(1, col(1, "row.Name")+1), nil))
	if !strings.Contains(res, "row views.Row") {
		t.Errorf("variable hover: %s", res)
	}
	res = string(c.call("textDocument/hover", at(1, col(1, "Name")+1), nil))
	if !strings.Contains(res, "Name string") {
		t.Errorf("field hover: %s", res)
	}
	// Definition: CanEdit's declaration, and the variable's.
	res = string(c.call("textDocument/definition", at(2, col(2, "CanEdit")+2), nil))
	if !strings.Contains(res, "board.go") || !strings.Contains(res, `"line":15`) {
		t.Errorf("CanEdit definition: %s", res)
	}
	res = string(c.call("textDocument/definition", at(1, col(1, "row.Name")+1), nil))
	if !strings.Contains(res, "board.html") || !strings.Contains(res, fmt.Sprintf(`"character":%d`, col(0, "row"))) {
		t.Errorf("variable definition: %s", res)
	}
	// Signature help inside CanEdit(…).
	res = string(c.call("textDocument/signatureHelp", at(2, col(2, "row)")), nil))
	if !strings.Contains(res, `"label":"CanEdit(r Row)"`) || !strings.Contains(res, `"activeParameter":0`) {
		t.Errorf("signature help: %s", res)
	}

	// The app's own template functions: hover, signature, definition.
	res = string(c.call("textDocument/hover", at(7, 4), nil))
	if !strings.Contains(res, "badge(tone string, text string) template.HTML") || !strings.Contains(res, "a tone's badge") {
		t.Errorf("app function hover: %s", res)
	}
	res = string(c.call("textDocument/signatureHelp", at(7, col(7, "Title")), nil))
	if !strings.Contains(res, `"activeParameter":1`) || !strings.Contains(res, `"label":"text string"`) {
		t.Errorf("app function signature: %s", res)
	}
	res = string(c.call("textDocument/definition", at(7, 4), nil))
	if !strings.Contains(res, "funcs.go") || !strings.Contains(res, `"line":7`) {
		t.Errorf("app function definition: %s", res)
	}

	// A :for's variables are in scope on its tag and inside it.
	res = string(c.call("textDocument/hover", at(8, col(8, "r.Name")), nil))
	if !strings.Contains(res, "r views.Row") {
		t.Errorf(":for variable hover in an attribute: %s", res)
	}
	res = string(c.call("textDocument/hover", at(8, col(8, "r.Nmea")), nil))
	if !strings.Contains(res, "r views.Row") {
		t.Errorf(":for variable hover in the body: %s", res)
	}
	res = string(c.call("textDocument/definition", at(8, col(8, "r.Nmea")), nil))
	if !strings.Contains(res, fmt.Sprintf(`"character":%d`, col(8, "r :="))) {
		t.Errorf(":for variable definition: %s", res)
	}
	res = string(c.call("textDocument/hover", at(8, col(8, "Rows")+1), nil))
	if !strings.Contains(res, "Rows []views.Row") && !strings.Contains(res, "Rows []Row") {
		t.Errorf(":for range hover: %s", res)
	}

	// Typos are reported, Go syntax's included; nothing else is.
	diags := fmt.Sprint(notes)
	for _, want := range []string{
		"Row has no field or method Nmae (did you mean Name?)",
		"Board has no field or method Titel (did you mean Title?)",
		"Board has no field or method Tit (did you mean Title?)",
		"Row has no field or method Nmea (did you mean Name?)",
	} {
		if !strings.Contains(diags, want) {
			t.Errorf("diagnostics lack %q: %s", want, diags)
		}
	}
	if n := strings.Count(diags, "has no"); n != 4 {
		t.Errorf("want 4 diagnostics, got %d: %s", n, diags)
	}
}
