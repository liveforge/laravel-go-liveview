package devtool

import (
	"os"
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
