package devtool

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLSPCompletesKitImports(t *testing.T) {
	root := t.TempDir()
	write := func(name, src string) {
		p := filepath.Join(root, name)
		os.MkdirAll(filepath.Dir(p), 0o755)
		os.WriteFile(p, []byte(src), 0o644)
	}
	write("go.mod", "module app\n\ngo 1.26\n\nrequire (\n\texample.com/kit v0.0.0\n\t"+modPath+" v0.20.3\n\t"+modPath+"/laravel v0.20.3\n)\n\nreplace example.com/kit => ./kit\n")
	write("kit/go.mod", "module example.com/kit\n\ngo 1.26\n\nrequire "+modPath+" v0.20.3\n")
	write("kit/components/grid.go", `package components

import live "github.com/liveforge/laravel-go-liveview"

// Row lays its Cols on twelve columns.
type Row struct {
	live.Component
	Children live.Node
}

// Col is a column of a Row.
type Col struct {
	live.Component
	Children live.Node
}
`)
	write("kit/components/row.html", "<div>{{ Children }}</div>\n")
	write("kit/components/col.html", "<div>{{ Children }}</div>\n")
	write("kit/internal/icon/icon.go", "package icon\n")
	write("handlers/components/badge/badge.go", `package badge

import live "github.com/liveforge/laravel-go-liveview"

// Badge is a status.
type Badge struct {
	live.Component
}
`)
	write("handlers/components/badge/badge.html", "<span></span>\n")

	c := start(t, root)
	uri := pathURI(filepath.Join(root, "handlers", "pages", "home", "home.html"))
	text := "<main></main>\n<script setup>\n  import Row from \"example.com/kit/components\"\n  import \n  import C\n  import B from \"@/handlers/components/badge/badge\"\n  import X from \"example.com/k\n  import Co from \"example.com/kit/components\"\n</script>\n"
	c.notify("textDocument/didOpen", map[string]any{"textDocument": map[string]any{"uri": uri, "languageId": "html", "version": 1, "text": text}})
	at := func(line, ch int) string {
		return string(c.call("textDocument/completion", map[string]any{"textDocument": map[string]any{"uri": uri}, "position": position{line, ch}}, nil))
	}

	// After import: every component, written with the path that imports it.
	got := at(3, 9)
	for _, want := range []string{`"label":"Col"`, `"newText":"Col from \"example.com/kit/components\""`, `"label":"Badge"`, `"newText":"Badge from \"@/handlers/components/badge/badge\""`} {
		if !strings.Contains(got, want) {
			t.Errorf("import names lack %s: %s", want, got)
		}
	}
	if strings.Contains(got, `"label":"Row"`) {
		t.Errorf("Row is imported already: %s", got)
	}
	// A name being typed is replaced, path and all.
	if got := at(4, 10); !strings.Contains(got, `"newText":"Col from \"example.com/kit/components\""`) || !strings.Contains(got, `"character":9`) {
		t.Errorf("import C: %s", got)
	}
	// The path is written already: only its components, and only the name.
	if got := at(7, 11); !strings.Contains(got, `"newText":"Col"`) || strings.Contains(got, `"label":"Badge"`) {
		t.Errorf("import Co from the kit: %s", got)
	}

	// After from ": the kits' component packages, listing their components.
	got = at(6, 30)
	if !strings.Contains(got, `"label":"example.com/kit/components"`) || !strings.Contains(got, `"detail":"Col, Row"`) || strings.Contains(got, "internal") || strings.Contains(got, modPath) {
		t.Errorf("kit packages: %s", got)
	}

	// Clicking a kit import opens the component's template.
	if got := string(c.call("textDocument/definition", map[string]any{"textDocument": map[string]any{"uri": uri}, "position": position{2, 10}}, nil)); !strings.Contains(got, "kit/components/row.html") {
		t.Errorf("definition of a kit import: %s", got)
	}

	// import { … } brings several: completion inside the braces gives the
	// package's other components, and each name counts as imported.
	nuri := pathURI(filepath.Join(root, "handlers", "pages", "home", "named.html"))
	ntext := "<main><Row></Row><Badge /></main>\n<script setup>\n  import { Row, C } from \"example.com/kit/components\"\n  import { ref } from \"vue\"\n  import { Chart } from \"chart.js/auto\"\n</script>\n"
	var notes []map[string]any
	c.notify("textDocument/didOpen", map[string]any{"textDocument": map[string]any{"uri": nuri, "languageId": "html", "version": 1, "text": ntext}})
	got = string(c.call("textDocument/completion", map[string]any{"textDocument": map[string]any{"uri": nuri}, "position": position{2, 17}}, &notes))
	if !strings.Contains(got, `"newText":"Col"`) || strings.Contains(got, `"label":"Row"`) || strings.Contains(got, "Badge") || !strings.Contains(got, `"character":16`) {
		t.Errorf("in braces: %s", got)
	}
	// Right after { or ", ", as the editor asks when they are typed: the names, nothing typed yet.
	for _, ch := range []int{10, 16} {
		if got := string(c.call("textDocument/completion", map[string]any{"textDocument": map[string]any{"uri": nuri}, "position": position{2, ch}}, nil)); !strings.Contains(got, `"label":"Col"`) {
			t.Errorf("at %d in braces: %s", ch, got)
		}
	}
	if got := string(c.call("textDocument/definition", map[string]any{"textDocument": map[string]any{"uri": nuri}, "position": position{2, 12}}, nil)); !strings.Contains(got, "kit/components/row.html") {
		t.Errorf("definition of a name in braces: %s", got)
	}
	diags := fmt.Sprint(notes)
	if !strings.Contains(diags, `C is imported from "example.com/kit/components" but unused`) || !strings.Contains(diags, "<Badge> is not imported") ||
		strings.Contains(diags, "<Row> is not imported") || strings.Contains(diags, "ref") || strings.Contains(diags, "Chart") {
		t.Errorf("diagnostics: %s", diags)
	}

	// Braces from a folder of the app's templates: each name is its template there.
	furi := pathURI(filepath.Join(root, "handlers", "pages", "home", "folder.html"))
	ftext := "<main><Badge /></main>\n<script setup>\n  import { B } from \"@/handlers/components/badge\"\n  import { a } from \"./util\"\n</script>\n"
	var fnotes []map[string]any
	c.notify("textDocument/didOpen", map[string]any{"textDocument": map[string]any{"uri": furi, "languageId": "html", "version": 1, "text": ftext}})
	if got := string(c.call("textDocument/completion", map[string]any{"textDocument": map[string]any{"uri": furi}, "position": position{2, 12}}, &fnotes)); !strings.Contains(got, `"newText":"Badge"`) || strings.Contains(got, "Row") {
		t.Errorf("in braces from a folder: %s", got)
	}
	ftext = strings.Replace(ftext, "{ B }", "{ Badge }", 1)
	c.notify("textDocument/didChange", map[string]any{"textDocument": map[string]any{"uri": furi, "version": 2}, "contentChanges": []map[string]any{{"text": ftext}}})
	if got := string(c.call("textDocument/definition", map[string]any{"textDocument": map[string]any{"uri": furi}, "position": position{2, 12}}, &fnotes)); !strings.Contains(got, "handlers/components/badge/badge.html") {
		t.Errorf("definition of a name in folder braces: %s", got)
	}
	if d := fmt.Sprint(fnotes[len(fnotes)-1]); strings.Contains(d, "not imported") || strings.Contains(d, "unused") {
		t.Errorf("folder braces diagnostics: %s", d)
	}
	c.call("shutdown", nil, nil)
	c.notify("exit", nil)
}
