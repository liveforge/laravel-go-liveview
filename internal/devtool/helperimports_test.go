package devtool

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLSPReadsHelperImports(t *testing.T) {
	root := t.TempDir()
	write := func(name, src string) {
		p := filepath.Join(root, name)
		os.MkdirAll(filepath.Dir(p), 0o755)
		os.WriteFile(p, []byte(src), 0o644)
	}
	write("go.mod", "module app\n\ngo 1.26\n\nrequire "+modPath+" v0.20.3\n")
	write("handlers/format/format.go", `package format

// Tone is how a badge looks.
type Tone string

const (
	ToneSuccess Tone = "success"
)

// Commas writes n with thousands separators.
func Commas(n int) string { return "" }
`)
	write("handlers/components/card/card.go", "package card\n\nimport live \"github.com/liveforge/laravel-go-liveview\"\n\n// Card is a box.\ntype Card struct {\n\tlive.Component\n\tChildren live.Node\n}\n")
	write("handlers/components/card/card.html", "<section>{{ Children }}</section>\n")
	write("handlers/pages/home/home.go", "package home\n\nimport live \"github.com/liveforge/laravel-go-liveview\"\n\ntype Home struct {\n\tlive.Component\n\tTotal int\n}\n")

	c := start(t, root)
	uri := pathURI(filepath.Join(root, "handlers", "pages", "home", "home.html"))
	text := "<main><p>{{ Commas(Total) }} {{ format.T }} {{ Tone.Success }}</p><ui.Card>x</ui.Card><ui.Crad /></main>\n<script setup>\n  import { Commas, Tone } from \"@/handlers/format\"\n  import format from \"@/handlers/format\"\n  import ui from \"@/handlers/components/card\"\n</script>\n"
	var notes []map[string]any
	c.notify("textDocument/didOpen", map[string]any{"textDocument": map[string]any{"uri": uri, "languageId": "html", "version": 1, "text": text}})
	call := func(method string, line, ch int) string {
		return string(c.call(method, map[string]any{"textDocument": map[string]any{"uri": uri}, "position": position{line, ch}}, &notes))
	}
	if got := call("textDocument/hover", 0, 13); !strings.Contains(got, "func(n int) string") || !strings.Contains(got, "thousands separators") {
		t.Errorf("hover on Commas: %s", got)
	}
	if got := call("textDocument/definition", 0, 13); !strings.Contains(got, "handlers/format/format.go") || !strings.Contains(got, `"line":10`) {
		t.Errorf("definition of Commas: %s", got)
	}
	if got := call("textDocument/completion", 0, 40); !strings.Contains(got, `"label":"Tone"`) || !strings.Contains(got, `"label":"Commas"`) {
		t.Errorf("after format.: %s", got)
	}
	d := fmt.Sprint(notes)
	for _, not := range []string{"Commas is imported", "Tone is imported", "has no field or method Commas", "import format", "import ui"} {
		if strings.Contains(d, not) {
			t.Errorf("diagnostics say %q: %s", not, d)
		}
	}
	if !strings.Contains(d, `<ui.Crad>: \"@/handlers/components/card\" has no component Crad (did you mean Card?)`) && !strings.Contains(d, `has no component Crad`) {
		t.Errorf("<ui.Crad> not reported: %s", d)
	}

	// Inside braces: the package's helpers.
	text2 := strings.Replace(text, "{ Commas, Tone }", "{ Commas,  }", 1)
	c.notify("textDocument/didChange", map[string]any{"textDocument": map[string]any{"uri": uri, "version": 2}, "contentChanges": []map[string]any{{"text": text2}}})
	if got := call("textDocument/completion", 2, 20); !strings.Contains(got, `"label":"Tone"`) || strings.Contains(got, `"label":"Commas"`) {
		t.Errorf("in braces: %s", got)
	}
	c.call("shutdown", nil, nil)
	c.notify("exit", nil)
}
