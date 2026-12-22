package devtool

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The editor knows, on a component's tag, the props of the component at
// the root of its template, which its attributes pass on to.
func TestLSPComponentRoot(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "resources", "views", "live")
	os.MkdirAll(dir, 0o755)
	write := func(name, src string) { os.WriteFile(filepath.Join(dir, name), []byte(src), 0o644) }
	os.WriteFile(filepath.Join(root, "go.mod"), []byte("module app\n"), 0o644)
	head := "package live\n\nimport live \"github.com/liveforge/laravel-go-liveview\"\n\n"
	write("box.go", head+"type BoxSize string\n\nconst Small BoxSize = \"sm\"\n\nfunc (BoxSize) Values() []BoxSize { return []BoxSize{Small} }\n\ntype Box struct {\n\tlive.Component\n\tOpen live.State[bool]\n\tSize BoxSize // how wide\n\tNeed string `live:\",required\"`\n}\n")
	write("box.html", "<div></div>")
	write("order_box.go", head+"type OrderBox struct {\n\tlive.Component\n\tID int\n}\n")
	write("order_box.html", "<script setup>\nimport Box from \"./box\"\n</script>\n<!-- the box -->\n<Box need=\"x\"><p attr>1</p></Box>")
	c := start(t, root)
	uri := pathURI(filepath.Join(dir, "page.html"))
	text := "<script setup>\nimport OrderBox from \"./order_box\"\n</script>\n<OrderBox size=\"big\" />\n<OrderBox  />"
	var notes []map[string]any
	c.notify("textDocument/didOpen", map[string]any{"textDocument": map[string]any{"uri": uri, "languageId": "html", "version": 1, "text": text}})
	ask := func(method string, line, col int) string {
		res := c.call("textDocument/"+method, map[string]any{"textDocument": map[string]any{"uri": uri}, "position": position{line, col}}, &notes)
		return string(json.RawMessage(res))
	}
	if res := ask("completion", 4, 10); !strings.Contains(res, `"label":"size"`) || !strings.Contains(res, `"label":"id"`) || strings.Contains(res, `"label":"open"`) {
		t.Errorf("completion: %s", res)
	}
	if res := ask("hover", 3, 12); !strings.Contains(res, "Size BoxSize") || !strings.Contains(res, "how wide") {
		t.Errorf("hover: %s", res)
	}
	if res := ask("definition", 3, 12); !strings.Contains(res, "/box.go") {
		t.Errorf("definition: %s", res)
	}
	d := fmt.Sprint(notes)
	if !strings.Contains(d, `"big" isn't a BoxSize`) || strings.Contains(d, "is required") {
		t.Errorf("diagnostics: %s", d)
	}
}
