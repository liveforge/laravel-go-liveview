package devtool

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A page script's names in the editor (#147): its refs are variables of
// the template's expressions, its functions the handlers of lowercase
// @events, with no false reports.
func TestLSPPageScript(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "resources", "views", "live")
	os.MkdirAll(dir, 0o755)
	os.WriteFile(filepath.Join(root, "go.mod"), []byte("module app\n"), 0o644)
	os.WriteFile(filepath.Join(dir, "levels.go"), []byte(`package live

import "context"

type Levels struct {
	Notice string
}

func (p *Levels) Save(ctx context.Context) error { return nil }
`), 0o644)
	c := start(t, root)
	uri := pathURI(filepath.Join(dir, "levels.html"))
	lines := []string{
		`<script setup>`, // 0
		`  const open = ref(false)`,
		`  const title = computed(() => open.value ? "Close" : "Open")`,
		`  function add() { open.value = true }`,
		`</script>`,                                           // 4
		`<p>{{ title }} {{ open }} {{ Notice }} {{ op }}</p>`, // 5
		`<button @click="add">a</button><button @click="open = !open">t</button><button @click="Save">s</button>`, // 6
		`<button @click="ad">x</button>`, // 7
	}
	text := strings.Join(lines, "\n")
	var notes []map[string]any
	c.notify("textDocument/didOpen", map[string]any{"textDocument": map[string]any{"uri": uri, "languageId": "html", "version": 1, "text": text}})
	at := func(line, col int) map[string]any {
		return map[string]any{"textDocument": map[string]any{"uri": uri}, "position": position{line, col}}
	}
	col := func(line int, s string) int { return strings.Index(lines[line], s) }

	res := string(c.call("textDocument/completion", at(5, col(5, "op }}")+2), &notes))
	if !strings.Contains(res, `"label":"open"`) {
		t.Errorf("completion of a ref: %s", res)
	}
	diags := fmt.Sprint(notes)
	if !strings.Contains(diags, "the script has no function ad (did you mean add?)") {
		t.Errorf("an unknown function isn't reported: %s", diags)
	}
	for _, bad := range []string{"no field or method open", "no field or method title", "no handler add", "no handler open", "no handler Save"} {
		if strings.Contains(diags, bad) {
			t.Errorf("a valid name is reported (%s): %s", bad, diags)
		}
	}
	res = string(c.call("textDocument/definition", at(5, col(5, "open }}")+1), nil))
	if !strings.Contains(res, "levels.html") || !strings.Contains(res, `"line":1`) {
		t.Errorf("definition of a ref: %s", res)
	}
	res = string(c.call("textDocument/completion", at(6, col(6, `add"`)+1), nil))
	if !strings.Contains(res, `"label":"add"`) || !strings.Contains(res, "the page script's function") {
		t.Errorf("handler completion: %s", res)
	}
}
