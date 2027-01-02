package devtool

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// A module nested in another keeps its registration files when the outer
// one registers: they are the inner module's to keep.
func TestRemoveStaleLeavesANestedModule(t *testing.T) {
	root := t.TempDir()
	stale := filepath.Join(root, "old", "zz_live_register.go")
	inner := filepath.Join(root, "examples", "pages", "zz_live_register.go")
	for _, f := range []string{stale, inner} {
		os.MkdirAll(filepath.Dir(f), 0o755)
		os.WriteFile(f, []byte(generatedHeader+"\n\npackage x\n"), 0o644)
	}
	os.WriteFile(filepath.Join(root, "examples", "go.mod"), []byte("module app\n"), 0o644)
	removeStale(root, map[string]bool{})
	if _, err := os.Stat(stale); err == nil {
		t.Error("the outer module's stale file stayed")
	}
	if _, err := os.Stat(inner); err != nil {
		t.Error("the nested module's file was removed")
	}
}

// A template's <script setup src> is embedded with the templates.
func TestSetupScriptsAreEmbedded(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "picker.html"), []byte(`<input><script setup src="./picker.js"></script>`), 0o644)
	os.WriteFile(filepath.Join(dir, "card.html"), []byte(`<div></div><script setup src="./gone.js"></script>`), 0o644)
	os.WriteFile(filepath.Join(dir, "picker.js"), []byte(`export default () => {}`), 0o644)
	src := string(source(unit{dir: dir, pkg: "components", html: true, types: []string{"Picker"}}, true))
	if !strings.Contains(src, "//go:embed *.html picker.js\n") {
		t.Errorf("embed line: %s", src)
	}
}

// A build alone on a server serves what its pages' scripts import: files
// of other folders, and what those import.
func TestImportedScriptsAreEmbedded(t *testing.T) {
	root := t.TempDir()
	liveRoot, _ := filepath.Abs("../..")
	sum, _ := os.ReadFile(filepath.Join(liveRoot, "go.sum"))
	write(t, root, map[string]string{
		"go.mod": "module example.com/app\n\ngo 1.26\n\nrequire github.com/liveforge/laravel-go-liveview v0.0.0\n\nreplace github.com/liveforge/laravel-go-liveview => " + liveRoot + "\n",
		"go.sum": string(sum),
		"main.go": `package main

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"

	live "github.com/liveforge/laravel-go-liveview"

	"example.com/app/pages/links"
)

func main() {
	e, err := live.New(live.Config{})
	if err != nil {
		fmt.Println("err:", err)
		return
	}
	rec := httptest.NewRecorder()
	e.Page(live.Proto(&links.Links{})).ServeHTTP(rec, httptest.NewRequest("GET", "/", nil))
	for _, file := range []string{"components/dialog.js", "components/focus.mjs", "components/unused.js"} {
		rec := httptest.NewRecorder()
		e.Runtime().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/_live/f/example.com/app/"+file, nil))
		fmt.Println(file, rec.Code, strings.Contains(rec.Body.String(), "export"))
	}
}
`,
		"components/card.go":   "package components\n\nimport live \"github.com/liveforge/laravel-go-liveview\"\n\ntype Card struct{ live.Component }\n",
		"components/card.html": "<div></div>",
		"components/dialog.js": "import { focus } from './focus.mjs';\nexport const close = () => focus();\n",
		"components/focus.mjs": "export const focus = () => {};\n",
		"components/unused.js": "export const unused = 1;\n",
		"pages/links/links.go": "package links\n\nimport live \"github.com/liveforge/laravel-go-liveview\"\n\ntype Links struct{ live.LiveComponent }\n",
		"pages/links/links.html": `<button @click="hide">x</button>
<script setup>
import { close } from "../../components/dialog.js"
const open = ref(false)
function hide() { close(); open.value = false }
</script>`,
	})
	for _, v := range []string{"GOCACHE", "GOMODCACHE"} {
		out, _ := exec.Command("go", "env", v).Output()
		t.Setenv(v, strings.TrimSpace(string(out)))
	}
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	o := newOverlay(root)
	if _, err := o.refresh(); err != nil {
		t.Fatal(err)
	}
	if changed, _ := o.refresh(); changed {
		t.Error("the embedded scripts change from one scan to the next")
	}
	cmd := exec.Command("go", "run", "-overlay="+o.file(), ".")
	cmd.Dir = root
	cmd.Env = append(os.Environ(), "GOWORK=off", "GOFLAGS=-mod=mod")
	out, err := cmd.CombinedOutput()
	want := "components/dialog.js 200 true\ncomponents/focus.mjs 200 true\ncomponents/unused.js 404 false\n"
	if err != nil || !strings.HasSuffix(string(out), want) {
		t.Fatalf("go run: %v\n%s\nwant %s", err, out, want)
	}
}
