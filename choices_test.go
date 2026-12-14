package live

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
)

// With Dev, Config.Choices land in .live/choices.json at the module's
// root for the editor, sorted, by function and argument.
func TestChoicesAreWrittenForTheEditor(t *testing.T) {
	root := t.TempDir()
	os.WriteFile(filepath.Join(root, "go.mod"), []byte("module app\n"), 0o644)
	os.MkdirAll(filepath.Join(root, "web"), 0o755)
	t.Chdir(filepath.Join(root, "web"))
	choices := map[string]func() []string{
		"icon":    func() []string { return []string{"tick", "delete-02", "tick"} },
		"badge:2": func() []string { return []string{"info"} },
	}
	files := fstest.MapFS{"p.html": {Data: []byte(`<p></p>`)}}
	if _, err := New(Config{Templates: files, Choices: choices}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, ".live", "choices.json")); err == nil {
		t.Fatal("written without Dev")
	}
	if _, err := New(Config{Templates: files, Choices: choices, Dev: true}); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(root, ".live", "choices.json"))
	if err != nil {
		t.Fatal(err)
	}
	got := strings.Join(strings.Fields(string(b)), "")
	if want := `{"badge":{"2":["info"]},"icon":{"1":["delete-02","tick"]}}`; got != want {
		t.Fatalf("choices.json = %s, want %s", got, want)
	}
}
