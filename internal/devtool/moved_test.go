package devtool

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestMoveImportsToLiveforge(t *testing.T) {
	root := t.TempDir()
	files := map[string]string{
		"go.mod":                     "module app\n\ngo 1.26\n\nrequire (\n\tgithub.com/paulmanoni/laravel-go-liveview v0.18.12\n\tgithub.com/paulmanoni/laravel-go-liveview/laravel v0.18.12\n\tgithub.com/paulmanoni/liveui v0.0.0-20261215100002-21d9afd7e418\n)\n",
		"main.go":                    "package main\n\nimport _ \"github.com/paulmanoni/laravel-go-liveview/laravel\"\n",
		"pages/home.html":            "<script setup>\nimport Dialog from \"github.com/paulmanoni/liveui/dialog\"\n</script>\n",
		"package.json":               "{\"devDependencies\": {\"laravel-go-liveview\": \"github:paulmanoni/laravel-go-liveview#v0.18.12\", \"liveui\": \"github:paulmanoni/liveui#21d9afd7e418\"}}\n",
		"node_modules/x/x.js":        "github.com/paulmanoni/liveui",
		"resources/js/live.ts":       "import 'laravel-go-liveview';\n",
		"public/zz_live_register.go": "package public\n\nimport _live \"github.com/paulmanoni/laravel-go-liveview\"\n",
		"public/build/app.js":        "github.com/paulmanoni/laravel-go-liveview",
	}
	for name, src := range files {
		p := filepath.Join(root, name)
		os.MkdirAll(filepath.Dir(p), 0o755)
		os.WriteFile(p, []byte(src), 0o644)
	}
	var out bytes.Buffer
	moved, err := moveImports(root, &out)
	if err != nil {
		t.Fatal(err)
	}
	if want := "github.com/liveforge/laravel-go-liveview github.com/liveforge/laravel-go-liveview/laravel github.com/liveforge/liveui"; strings.Join(moved, " ") != want {
		t.Errorf("moved: %v", moved)
	}
	read := func(name string) string { b, _ := os.ReadFile(filepath.Join(root, name)); return string(b) }
	for _, name := range []string{"main.go", "pages/home.html", "package.json", "public/zz_live_register.go"} {
		if got := read(name); strings.Contains(got, "paulmanoni") || !strings.Contains(got, "liveforge/") {
			t.Errorf("%s:\n%s", name, got)
		}
	}
	if strings.Contains(read("go.mod"), "paulmanoni") {
		t.Errorf("go.mod:\n%s", read("go.mod"))
	}
	if !strings.Contains(read("node_modules/x/x.js"), "paulmanoni") || !strings.Contains(read("public/build/app.js"), "paulmanoni") {
		t.Error("rewrote node_modules or built assets")
	}
	if !strings.Contains(out.String(), "4 file(s) rewritten") {
		t.Errorf("output:\n%s", out.String())
	}
	out.Reset()
	if moved, err := moveImports(root, &out); err != nil || out.Len() != 0 || moved != nil {
		t.Errorf("second run: %v %q", err, out.String())
	}
}

// An option isn't a version: upgrade stops before it moves anything.
func TestUpgradeRefusesAnOption(t *testing.T) {
	root := t.TempDir()
	mod := "module app\n\nrequire github.com/paulmanoni/laravel-go-liveview v0.18.12\n"
	os.WriteFile(filepath.Join(root, "go.mod"), []byte(mod), 0o644)
	os.WriteFile(filepath.Join(root, "main.go"), []byte("package main\n\nimport _ \"github.com/paulmanoni/laravel-go-liveview\"\n"), 0o644)
	err := upgrade(newOverlay(root), []string{"--help"})
	if err == nil || !strings.Contains(err.Error(), "usage") {
		t.Fatalf("err = %v", err)
	}
	if got, _ := os.ReadFile(filepath.Join(root, "go.mod")); string(got) != mod {
		t.Errorf("go.mod changed:\n%s", got)
	}
}
