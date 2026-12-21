package devtool

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// live:init sets up a stock Inertia app, and a second run changes
// nothing.
func TestInitSetsUpAnInertiaApp(t *testing.T) {
	root := t.TempDir()
	write := func(name, body string) {
		os.MkdirAll(filepath.Dir(filepath.Join(root, name)), 0o755)
		os.WriteFile(filepath.Join(root, name), []byte(body), 0o644)
	}
	lib, _ := filepath.Abs("../..")
	write("go.mod", "module app\n\ngo 1.27\n\nrequire "+modPath+" v0.0.0\n\nreplace "+modPath+" => "+lib+"\n")
	write("tsconfig.json", "{}\n")
	write("package.json", "{\n    \"private\": true,\n    \"devDependencies\": {\n        \"vite\": \"^7\"\n    }\n}\n")
	write("vite.config.ts", "import vue from '@vitejs/plugin-vue';\nimport laravel from 'laravel-vite-plugin';\nimport { defineConfig } from 'vite';\n\nexport default defineConfig({\n    plugins: [\n        laravel({\n            input: ['resources/css/app.css', 'resources/js/app.ts'],\n            refresh: true,\n        }),\n        vue(),\n    ],\n});\n")
	write(".air.toml", "tmp_dir = \"storage/framework/air\"\n\n[build]\ninclude_ext = [\"go\", \"html\"]\ndelay = 300\nkill_delay = \"3s\"\n")
	write(".gitignore", "/node_modules\n")
	write("handlers/pages/home/home.go", "package home\n")
	write("handlers/pages/home/home.html", "<main></main>\n")

	var out bytes.Buffer
	if err := initApp(root, false, &out); err != nil {
		t.Fatal(err)
	}
	read := func(name string) string { b, _ := os.ReadFile(filepath.Join(root, name)); return string(b) }

	var pkg struct{ DevDependencies map[string]string }
	if err := json.Unmarshal([]byte(read("package.json")), &pkg); err != nil {
		t.Fatalf("package.json: %v\n%s", err, read("package.json"))
	}
	if pkg.DevDependencies["laravel-go-liveview"] != "file:./.live/npm/laravel-go-liveview" || pkg.DevDependencies["vite"] == "" {
		t.Errorf("package.json: %s", read("package.json"))
	}
	// The npm package is copied from the Go module.
	for _, f := range []string{"package.json", "client/vite.js", "ui/dialog.js", "ui/css/ui.css", "live-kit.json"} {
		if _, err := os.Stat(filepath.Join(root, ".live/npm/laravel-go-liveview", f)); err != nil {
			t.Errorf("the copy lacks %s", f)
		}
	}
	vite := read("vite.config.ts")
	for _, want := range []string{
		"import live from 'laravel-go-liveview/vite';\n",
		"plugins: [\n        live({ entry: /resources[\\\\/]js[\\\\/]live\\.ts$/ }),\n        laravel({",
		"input: ['resources/css/app.css', 'resources/js/app.ts', 'resources/js/live.ts'],",
	} {
		if !strings.Contains(vite, want) {
			t.Errorf("vite.config.ts lacks %q:\n%s", want, vite)
		}
	}
	if !strings.Contains(read("resources/js/live.ts"), "live pages' entry") {
		t.Errorf("live.ts: %q", read("resources/js/live.ts"))
	}
	air := read(".air.toml")
	if !strings.Contains(air, `exclude_regex = ["handlers/.*\\.html$"]`) || !strings.Contains(air, `kill_delay = "500ms"`) {
		t.Errorf(".air.toml:\n%s", air)
	}
	if gi := read(".gitignore"); !strings.Contains(gi, "/.live\n") || !strings.Contains(gi, "/public/live-islands.json\n") {
		t.Errorf(".gitignore:\n%s", gi)
	}
	for _, want := range []string{"register the package in bootstrap/app.go", `{{vite "resources/css/app.css" "resources/js/live.ts"}}`} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("output lacks %q:\n%s", want, out.String())
		}
	}

	// Again: nothing changes.
	before := map[string]string{}
	for _, n := range []string{"package.json", "vite.config.ts", ".air.toml", ".gitignore", "resources/js/live.ts"} {
		before[n] = read(n)
	}
	out.Reset()
	if err := initApp(root, false, &out); err != nil {
		t.Fatal(err)
	}
	for n, b := range before {
		if read(n) != b {
			t.Errorf("a second run changed %s:\n%s", n, read(n))
		}
	}
}
