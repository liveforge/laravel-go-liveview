package devtool

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A tag the template imports from a kit is the kit's component, even
// when the app has one of the same name, as the compiler takes it: the
// app's required props aren't asked for, and the kit's repeated slots
// and events are known.
func TestLSPAKitImportWinsOverTheAppsComponent(t *testing.T) {
	root := t.TempDir()
	write := func(name, src string) {
		p := filepath.Join(root, name)
		os.MkdirAll(filepath.Dir(p), 0o755)
		os.WriteFile(p, []byte(src), 0o644)
	}
	write("go.mod", "module app\n\ngo 1.26\n\nrequire example.com/kit v0.0.0\n\nreplace example.com/kit => ./kit\n")
	write("kit/go.mod", "module example.com/kit\n\ngo 1.26\n")
	write("kit/components/data_table.go", `package components

import (
	"context"

	live "github.com/liveforge/laravel-go-liveview"
)

type Column struct {
	Key   string
	Label string
	Cell  live.Slot[Cell]
}

type Cell struct {
	Row any `+"`live:\"row\"`"+`
}

// DataTable is the kit's.
type DataTable struct {
	live.LiveComponent
	Rows    any
	Columns []Column
}

func (d *DataTable) Search(ctx context.Context) error { return live.Emit(ctx, "query", 1) }
`)
	write("handlers/components/data_table.go", `package components

import live "github.com/liveforge/laravel-go-liveview"

type Column struct{ Key string }

// DataTable is the app's.
type DataTable struct {
	live.LiveComponent
	Columns []Column `+"`live:\",required\"`"+`
	State   string   `+"`live:\",required\"`"+`
}
`)
	c := start(t, root)
	uri := pathURI(filepath.Join(root, "handlers", "pages", "levels", "levels.html"))
	lines := []string{
		`<script setup>import { DataTable } from "example.com/kit/components"</script>`,   // 0
		`<DataTable :rows="Rows" @query="Load">`,                                          // 1
		`  <slot:column key="name" label="Name" v-slot="{ row }">{{ row }}</slot:column>`, // 2
		`</DataTable>`, // 3
	}
	var notes []map[string]any
	c.notify("textDocument/didOpen", map[string]any{"textDocument": map[string]any{"uri": uri, "languageId": "html", "version": 1, "text": strings.Join(lines, "\n")}})
	res := string(c.call("textDocument/hover", map[string]any{"textDocument": map[string]any{"uri": uri}, "position": position{1, 3}}, &notes))
	if !strings.Contains(res, "the kit's") || strings.Contains(res, "the app's") {
		t.Errorf("hover: %s", res)
	}
	diags := fmt.Sprint(notes)
	for _, bad := range []string{"is required", "has no slot", "no prop", "never emits", "emits no"} {
		if strings.Contains(diags, bad) {
			t.Errorf("diagnostics report %q: %s", bad, diags)
		}
	}
	c.call("shutdown", nil, nil)
	c.notify("exit", nil)
}
