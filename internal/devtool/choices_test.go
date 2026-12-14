package devtool

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Inside a string argument of a function the app gives choices for, the
// choices complete, in Go syntax and the template language.
func TestLSPChoices(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "resources", "views")
	os.MkdirAll(dir, 0o755)
	os.MkdirAll(filepath.Join(root, ".live"), 0o755)
	os.WriteFile(filepath.Join(root, "go.mod"), []byte("module app\n"), 0o644)
	os.WriteFile(filepath.Join(dir, "board.go"), []byte("package views\n\ntype Board struct{ Title string }\n"), 0o644)
	os.WriteFile(filepath.Join(root, ".live", "choices.json"), []byte(`{"icon":{"1":["delete-02","tick-02"]},"badge":{"2":["info","danger"]}}`), 0o644)
	c := start(t, root)
	uri := pathURI(filepath.Join(dir, "board.html"))
	lines := []string{
		`{{ icon("de", "size-4") }}`,      // 0
		`{{icon "de" "size-4"}}`,          // 1
		`{{ badge(Title, "in") }}`,        // 2
		`{{ icon("x", "si") }}`,           // 3: the second argument has none
		`<b :x='icon("t")'></b>`,          // 4
		`{{ if Title == "de" }}{{ end }}`, // 5: not an argument
	}
	text := strings.Join(lines, "\n")
	c.notify("textDocument/didOpen", map[string]any{"textDocument": map[string]any{"uri": uri, "languageId": "html", "version": 1, "text": text}})
	complete := func(line int, after string) string {
		col := strings.Index(lines[line], after) + len(after)
		return string(c.call("textDocument/completion", map[string]any{"textDocument": map[string]any{"uri": uri}, "position": position{line, col}}, nil))
	}
	for _, tc := range []struct {
		line        int
		after, want string
	}{
		{0, `icon("de`, `"label":"delete-02"`},
		{1, `icon "de`, `"label":"delete-02"`},
		{2, `"in`, `"label":"info"`},
		{4, `icon("t`, `"label":"tick-02"`},
	} {
		if res := complete(tc.line, tc.after); !strings.Contains(res, tc.want) {
			t.Errorf("line %d: want %s: %s", tc.line, tc.want, res)
		}
	}
	// The whole string is replaced: from its quote to its closing quote.
	if res := complete(0, `icon("d`); !strings.Contains(res, `"start":{"line":0,"character":9},"end":{"line":0,"character":11}`) &&
		!strings.Contains(res, `"end":{"line":0,"character":11},"start":{"line":0,"character":9}`) {
		t.Errorf("range: %s", res)
	}
	for _, tc := range []struct {
		line  int
		after string
	}{{3, `"si`}, {5, `"de`}} {
		if res := complete(tc.line, tc.after); strings.Contains(res, "delete-02") {
			t.Errorf("line %d offers icons: %s", tc.line, res)
		}
	}
}
