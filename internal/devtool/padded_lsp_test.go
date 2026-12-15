package devtool

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A string compared with a space at its edge is a warning, and the
// editor formats a template as live fmt does.
func TestLSPPaddedStringsAndFormatting(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "resources", "views")
	os.MkdirAll(dir, 0o755)
	os.WriteFile(filepath.Join(root, "go.mod"), []byte("module app\n"), 0o644)
	c := start(t, root)
	uri := pathURI(filepath.Join(dir, "page.html"))
	text := "<div>\n<p class=\"{{if eq .Layout \" grid\"}}wide{{end}}\">x</p>\n</div>\n"
	var notes []map[string]any
	c.notify("textDocument/didOpen", map[string]any{"textDocument": map[string]any{"uri": uri, "languageId": "html", "version": 1, "text": text}})
	raw := c.call("textDocument/formatting", map[string]any{"textDocument": map[string]any{"uri": uri}, "options": map[string]any{}}, &notes)
	var edits []struct{ NewText string }
	json.Unmarshal(raw, &edits)
	if len(edits) != 1 || !strings.HasPrefix(edits[0].NewText, "<div>\n  <p class") {
		t.Errorf("formatting: %s", raw)
	}
	diags := fmt.Sprint(notes)
	if !strings.Contains(diags, `the string " grid" is compared with a space at its edge`) || !strings.Contains(diags, "severity:2") {
		t.Errorf("padded string warning: %s", diags)
	}
}

// A bound attribute's value, :class's map literal and v-bind's are
// checked as a :prop's is.
func TestLSPBoundAttributes(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "resources", "views")
	os.MkdirAll(dir, 0o755)
	os.WriteFile(filepath.Join(root, "go.mod"), []byte("module app\n"), 0o644)
	os.WriteFile(filepath.Join(dir, "board.go"), []byte("package views\n\ntype Board struct {\n\tHidden bool\n\tWide   bool\n}\n\nfunc (b *Board) Control() map[string]any { return nil }\n"), 0o644)
	c := start(t, root)
	uri := pathURI(filepath.Join(dir, "board.html"))
	var notes []map[string]any
	text := `<input :disabled="Hiden" :class='{"w": Wid}'><span v-bind="Contrl()">x</span><b v-bind="Control()" :hidden="Hidden">y</b>`
	c.notify("textDocument/didOpen", map[string]any{"textDocument": map[string]any{"uri": uri, "languageId": "html", "version": 1, "text": text}})
	c.call("textDocument/hover", map[string]any{"textDocument": map[string]any{"uri": uri}, "position": position{0, 0}}, &notes)
	diags := fmt.Sprint(notes)
	for _, want := range []string{"no field or method Hiden (did you mean Hidden?)", "no field or method Wid (did you mean Wide?)", "no field or method Contrl (did you mean Control?)"} {
		if !strings.Contains(diags, want) {
			t.Errorf("diagnostics lack %q: %s", want, diags)
		}
	}
	if strings.Count(diags, "no field or method") != 3 {
		t.Errorf("a correct name is reported: %s", diags)
	}
}
