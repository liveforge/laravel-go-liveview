package live

import "testing"

// A page script is told apart from imports in any form: one per line, in
// braces, or in braces over several lines.
func TestHasPageScriptAfterImports(t *testing.T) {
	for _, imports := range []string{
		`import Button from "github.com/liveforge/liveui/components"`,
		`import { Button, Dialog } from "github.com/liveforge/liveui/components";`,
		"import {\n    Button,\n    Card,\n    Dialog\n  } from \"github.com/liveforge/liveui/components\"",
		"import ui from \"github.com/liveforge/liveui/components\"\nimport {\n  Row,\n  Col\n} from './grid'",
	} {
		src := "<script setup>\n  " + imports + "\n  const open = ref(false)\n</script>\n<main><Button @click=\"open = true\" /></main>"
		if !hasPageScript(src) {
			t.Errorf("no page script found after\n%s", imports)
		}
	}
	if hasPageScript("<script setup>\n  import {\n    Button\n  } from \"x\"\n</script>\n<main></main>") {
		t.Error("imports alone are a page script")
	}
}
