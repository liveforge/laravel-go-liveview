package devtool

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The npm package is copied from the Go module: what its package.json
// "files" lists, once per version; from a replace, again when it changed.
func TestSyncNPMCopiesFromTheGoModule(t *testing.T) {
	lib := t.TempDir()
	put := func(name, body string) {
		p := filepath.Join(lib, name)
		os.MkdirAll(filepath.Dir(p), 0o755)
		os.WriteFile(p, []byte(body), 0o444) // the module cache's are read-only
	}
	put("package.json", `{"name":"laravel-go-liveview","files":["client/","ui/*.js","ui/css/","live-kit.json"]}`)
	put("client/vite.js", "export default 1")
	put("ui/dialog.js", "dialog")
	put("ui/dialog.go", "package ui")
	put("ui/css/ui.css", "@source;")
	put("live-kit.json", "{}")
	put("go.mod", "module x")

	root := t.TempDir()
	os.WriteFile(filepath.Join(root, "go.mod"), []byte("module app\n"), 0o644)
	version := "v0.23.0"
	old := libraryModule
	libraryModule = func(string) (string, string, error) { return version, lib, nil }
	t.Cleanup(func() { libraryModule = old })

	got, changed, err := syncNPM(root)
	if err != nil || got != "v0.23.0" || !changed {
		t.Fatalf("syncNPM: %q %v %v", got, changed, err)
	}
	dest := filepath.Join(root, ".live/npm/laravel-go-liveview")
	for _, f := range []string{"package.json", "client/vite.js", "ui/dialog.js", "ui/css/ui.css", "live-kit.json"} {
		if _, err := os.Stat(filepath.Join(dest, f)); err != nil {
			t.Errorf("the copy lacks %s", f)
		}
	}
	for _, f := range []string{"ui/dialog.go", "go.mod"} {
		if _, err := os.Stat(filepath.Join(dest, f)); err == nil {
			t.Errorf("the copy has %s, which the npm package doesn't list", f)
		}
	}
	if _, changed, _ := syncNPM(root); changed {
		t.Error("the same version was copied again")
	}

	// A replace's folder: copied when its files change, not otherwise.
	version = "(replaced)"
	if _, changed, _ := syncNPM(root); !changed {
		t.Error("a replace's first copy wasn't written")
	}
	if _, changed, _ := syncNPM(root); changed {
		t.Error("an unchanged replace was copied again")
	}
	os.Chmod(filepath.Join(lib, "ui/dialog.js"), 0o644)
	os.WriteFile(filepath.Join(lib, "ui/dialog.js"), []byte("dialog, edited"), 0o644)
	if _, changed, _ := syncNPM(root); !changed {
		t.Error("an edit in the replace wasn't copied")
	}
	if b, _ := os.ReadFile(filepath.Join(dest, "ui/dialog.js")); string(b) != "dialog, edited" {
		t.Errorf("the copy holds %q", b)
	}
}

// package.json links to the copy: it moves an install from GitHub, and
// leaves another local link (a checkout) as the app has it.
func TestInitPackageJSONLinksTheCopy(t *testing.T) {
	for in, want := range map[string]string{
		`{"devDependencies": {"laravel-go-liveview": "github:liveforge/laravel-go-liveview#v0.22.0", "vite": "^7"}}`: `"laravel-go-liveview": "file:./.live/npm/laravel-go-liveview"`,
		`{"devDependencies": {"laravel-go-liveview": "file:../liveview"}}`:                                           `"laravel-go-liveview": "file:../liveview"`,
		`{"devDependencies": {"vite": "^7"}}`:                                                                        `"laravel-go-liveview": "file:./.live/npm/laravel-go-liveview"`,
	} {
		root := t.TempDir()
		os.WriteFile(filepath.Join(root, "package.json"), []byte(in), 0o644)
		if _, err := initPackageJSON(newEdits(root, false), root); err != nil {
			t.Fatal(err)
		}
		b, _ := os.ReadFile(filepath.Join(root, "package.json"))
		if !strings.Contains(string(b), want) || strings.Contains(string(b), "github:") {
			t.Errorf("%s\n→ %s\nwant %s", in, b, want)
		}
	}
}

// live sync makes the copy and points package.json at it, for CI that
// runs npm ci first.
func TestLiveSync(t *testing.T) {
	root := t.TempDir()
	os.WriteFile(filepath.Join(root, "go.mod"), []byte("module app\n"), 0o644)
	os.WriteFile(filepath.Join(root, "package.json"), []byte(`{"devDependencies": {"laravel-go-liveview": "github:liveforge/laravel-go-liveview#v0.22.0"}}`), 0o644)
	stubLibrary(t, "v0.23.0")
	var out bytes.Buffer
	if err := syncCommand(root, &out); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "laravel-go-liveview v0.23.0 copied to .live/npm/laravel-go-liveview") || !strings.Contains(out.String(), "run npm install") {
		t.Errorf("output:\n%s", out.String())
	}
	if npmSpecOf(root) != npmSpec {
		t.Errorf("package.json installs %q", npmSpecOf(root))
	}
}
