package devtool

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLSPAsync(t *testing.T) {
	form := []string{
		`<form @submit="Save"><p :if="Loading">wait</p>{{ Lo }}</form>`,
	}
	root, file := formApp(t, form)
	os.WriteFile(filepath.Join(root, "components", "load.go"), []byte("package components\n\nimport \"context\"\n\nfunc (f *LevelForm) Mount(ctx context.Context) error { return nil }\n"), 0o644)
	page := []string{
		`<script setup>import LevelForm from "./level_form"; import FieldBox from "./field_box"</script>`,
		`<LevelForm  />`,
		`<LevelForm async />`,
		`<FieldBox async />`,
		`<FieldBox  />`,
		`<LevelForm async  />`,
		`<LevelForm async delay="soon" />`,
		`<LevelForm async delay="500" />`,
	}
	pageFile := filepath.Join(root, "components", "page.html")
	os.WriteFile(pageFile, []byte(strings.Join(page, "\n")), 0o644)
	c := start(t, root)
	var notes []map[string]any
	open := func(file string, lines []string) func(line int, s string, more int) map[string]any {
		uri := pathURI(file)
		c.notify("textDocument/didOpen", map[string]any{"textDocument": map[string]any{"uri": uri, "languageId": "html", "version": 1, "text": strings.Join(lines, "\n")}})
		return func(line int, s string, more int) map[string]any {
			return map[string]any{"textDocument": map[string]any{"uri": uri}, "position": position{line, strings.Index(lines[line], s) + more}}
		}
	}
	at := open(pageFile, page)
	if res := string(c.call("textDocument/completion", at(1, "<LevelForm ", 11), &notes)); !strings.Contains(res, `"label":"async"`) {
		t.Errorf("async isn't offered: %s", res)
	}
	if res := string(c.call("textDocument/completion", at(4, "<FieldBox ", 10), nil)); strings.Contains(res, `"label":"async"`) {
		t.Errorf("async is offered without a Mount: %s", res)
	}
	if res := string(c.call("textDocument/completion", at(5, "async ", 6), nil)); !strings.Contains(res, `"label":"delay"`) {
		t.Errorf("delay isn't offered after async: %s", res)
	}
	if res := string(c.call("textDocument/hover", at(7, "delay", 2), nil)); !strings.Contains(res, "milliseconds") {
		t.Errorf("hover of delay: %s", res)
	}
	said := fmt.Sprint(notes)
	if n := strings.Count(said, "delay="); !strings.Contains(said, `<LevelForm delay=\"soon\">`) && !strings.Contains(said, `<LevelForm delay="soon">`) || strings.Contains(said, `no prop "delay"`) {
		t.Errorf("delay's diagnostics (%d): %s", n, said)
	}
	if !strings.Contains(said, "<FieldBox async>: FieldBox has no Mount to run in the background") || strings.Contains(said, "<LevelForm async>") {
		t.Errorf("diagnostics: %s", said)
	}
	if res := string(c.call("textDocument/hover", at(2, "async", 2), nil)); !strings.Contains(res, "Mount(ctx context.Context) error") || !strings.Contains(res, "in the background") {
		t.Errorf("hover: %s", res)
	}
	if res := string(c.call("textDocument/definition", at(2, "async", 2), nil)); !strings.Contains(res, "load.go") || !strings.Contains(res, `"line":4`) {
		t.Errorf("definition: %s", res)
	}
	at = open(file, form)
	if res := string(c.call("textDocument/completion", at(0, "Lo }}", 2), nil)); !strings.Contains(res, `"label":"Loading"`) {
		t.Errorf("Loading isn't offered: %s", res)
	}
	if res := string(c.call("textDocument/hover", at(0, "Loading", 2), nil)); !strings.Contains(res, "Loading() bool") {
		t.Errorf("hover of Loading: %s", res)
	}
}
