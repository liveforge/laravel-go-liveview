package devtool

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const kitMod = "example.com/liveui"

// fakeKit is a kit shaped like liveui, where go mod download would put it.
func fakeKit(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	files := map[string]string{
		"go.mod":                        "module example.com/liveui\n\ngo 1.26\n\nrequire github.com/liveforge/laravel-go-liveview v0.18.12\n",
		"liveui.go":                     "// Package liveui is a kit.\npackage liveui\n",
		"live-kit.json":                 `{"module": "example.com/liveui"}`,
		"package.json":                  `{"name": "liveui", "repository": {"url": "https://github.com/acme/liveui.git"}, "dependencies": {"sweetalert2": "^11"}}`,
		"internal/icon/icon.go":         "package icon\n\nfunc SVG(name string) string { return name }\n",
		"dialog/dialog.go":              "package dialog\n\nimport (\n\tlive \"github.com/liveforge/laravel-go-liveview\"\n\n\t\"example.com/liveui/internal/icon\"\n)\n\ntype Dialog struct{ live.Component }\n\nfunc (d *Dialog) Close() string { return icon.SVG(\"close\") }\n",
		"dialog/dialog.html":            "<dialog>\n  <script setup>\n    import { openDialog } from \"../js/dialog\";\n  </script>\n</dialog>\n",
		"dialog/confirm_action.go":      "package dialog\n\nimport live \"github.com/liveforge/laravel-go-liveview\"\n\ntype ConfirmAction struct{ live.LiveComponent }\n",
		"dialog/confirm_action.html":    "<div></div>\n",
		"dialog/zz_live_register.go":    "package dialog\n",
		"dialog/dialog_test.go":         "package dialog\n",
		"document/document_viewer.go":   "package document\n\nimport live \"github.com/liveforge/laravel-go-liveview\"\n\ntype DocumentViewer struct{ live.LiveComponent }\n",
		"document/document_viewer.html": "<span>\n  <script setup>\n    import Dialog from \"example.com/liveui/dialog\"\n  </script>\n  <Dialog />\n</span>\n",
		"js/dialog.ts":                  "import { a } from './util';\nexport const openDialog = a;\n",
		"js/util.ts":                    "export const a = 1;\n",
		"js/unused.ts":                  "export {};\n",
	}
	for name, src := range files {
		p := filepath.Join(dir, name)
		os.MkdirAll(filepath.Dir(p), 0o755)
		os.WriteFile(p, []byte(src), 0o644)
	}
	old := downloadKit
	downloadKit = func(root, mod, version string) (string, string, error) {
		if mod != kitMod {
			t.Fatalf("downloaded %s", mod)
		}
		return dir, "v0.2.0", nil
	}
	t.Cleanup(func() { downloadKit = old })
	return dir
}

func kitApp(t *testing.T) (root string, read func(string) string) {
	t.Helper()
	root = t.TempDir()
	files := map[string]string{
		"go.mod":                         "module app\n\ngo 1.26\n\nrequire example.com/liveui v0.2.0\n",
		"handlers/pages/live.go":         "package pages\n\nimport (\n\t_ \"example.com/liveui/dialog\"\n\t_ \"example.com/liveui/document\"\n)\n",
		"handlers/pages/home/home.go":    "package home\n\nimport live \"github.com/liveforge/laravel-go-liveview\"\n\ntype Home struct{ live.Component }\n",
		"handlers/pages/home/home.html":  "<main>\n  <script setup>\n    import LiveuiDialog from \"example.com/liveui/dialog\"\n    import DocumentViewer from \"example.com/liveui/document\"\n  </script>\n  <LiveuiDialog :open=\"Open\">x</LiveuiDialog>\n  <DocumentViewer />\n</main>\n",
		"package.json":                   "{\n  \"devDependencies\": {}\n}\n",
		"handlers/pages/home/about.html": "<main>\n  <script setup>\n    import { LiveuiDialog, ConfirmAction } from \"example.com/liveui/dialog\"\n  </script>\n  <LiveuiDialog /><ConfirmAction />\n</main>\n",
	}
	for name, src := range files {
		p := filepath.Join(root, name)
		os.MkdirAll(filepath.Dir(p), 0o755)
		os.WriteFile(p, []byte(src), 0o644)
	}
	return root, func(name string) string { b, _ := os.ReadFile(filepath.Join(root, name)); return string(b) }
}

func TestLiveAddCopiesAComponentWithWhatItNeeds(t *testing.T) {
	fakeKit(t)
	root, read := kitApp(t)
	before := read("handlers/pages/home/home.html")

	var out bytes.Buffer
	if err := add(root, []string{"document", "--dry-run", "--from", kitMod}, &out); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"+ handlers/components/document: DocumentViewer",
		"+ handlers/components/dialog: ConfirmAction, Dialog",
		"+ handlers/components/internal/icon",
		"+++ handlers/components/js/util.ts (new)",
		`→ the copies' scripts import sweetalert2: npm install sweetalert2`,
		"npm install github:acme/liveui#v0.2.0",
	} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("dry run lacks %q:\n%s", want, out.String())
		}
	}
	if read("handlers/components/document/document_viewer.go") != "" || read("handlers/pages/home/home.html") != before {
		t.Fatal("a dry run wrote")
	}

	out.Reset()
	if err := add(root, []string{"document", "--from", kitMod}, &out); err != nil {
		t.Fatal(err)
	}
	dlg := read("handlers/components/dialog/dialog.go")
	if !strings.HasPrefix(dlg, "// live:add example.com/liveui dialog v0.2.0\n") || !strings.Contains(dlg, `"app/handlers/components/internal/icon"`) {
		t.Errorf("dialog.go:\n%s", dlg)
	}
	if got := read("handlers/components/document/document_viewer.html"); !strings.Contains(got, `import Dialog from "@/handlers/components/dialog/dialog"`) {
		t.Errorf("the copy's template import:\n%s", got)
	}
	if read("handlers/components/js/dialog.ts") == "" || read("handlers/components/js/util.ts") == "" || read("handlers/components/js/unused.ts") != "" {
		t.Error("scripts: the ones the templates load, and only those")
	}
	if read("handlers/components/dialog/zz_live_register.go") != "" || read("handlers/components/dialog/dialog_test.go") != "" {
		t.Error("copied a registration or test file")
	}
	home := read("handlers/pages/home/home.html")
	for _, want := range []string{`import Dialog from "@/handlers/components/dialog/dialog"`, `import DocumentViewer from "@/handlers/components/document/document_viewer"`, `<Dialog :open="Open">x</Dialog>`} {
		if !strings.Contains(home, want) {
			t.Errorf("home.html lacks %q:\n%s", want, home)
		}
	}
	// import { … } of a copied package: an import a line, each from its copy.
	about := read("handlers/pages/home/about.html")
	for _, want := range []string{"\n    import Dialog from \"@/handlers/components/dialog/dialog\"\n    import ConfirmAction from \"@/handlers/components/dialog/confirm_action\"\n", "<Dialog /><ConfirmAction />"} {
		if !strings.Contains(about, want) {
			t.Errorf("about.html lacks %q:\n%s", want, about)
		}
	}
	if got := read("handlers/pages/live.go"); !strings.Contains(got, `_ "app/handlers/components/dialog"`) || strings.Contains(got, "example.com/liveui") {
		t.Errorf("live.go:\n%s", got)
	}

	// Again: already copied, nothing changes.
	out.Reset()
	if err := add(root, []string{"document", "--from", kitMod}, &out); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "copied from v0.2.0 already") || !strings.Contains(out.String(), "nothing to change") {
		t.Errorf("second run:\n%s", out.String())
	}
	if cs := copiedPackages(root); len(cs) != 3 || cs[0].mod != kitMod {
		t.Errorf("copiedPackages: %+v", cs)
	}
}

func TestLiveAddRefusesANameTheAppHas(t *testing.T) {
	fakeKit(t)
	root, _ := kitApp(t)
	os.MkdirAll(filepath.Join(root, "handlers/components"), 0o755)
	os.WriteFile(filepath.Join(root, "handlers/components/dialog.go"), []byte("package components\n\nimport live \"github.com/liveforge/laravel-go-liveview\"\n\ntype Dialog struct{ live.Component }\n"), 0o644)
	os.WriteFile(filepath.Join(root, "handlers/components/zz_live_register.go"), []byte("package components\n\nvar _ = live.Register[Dialog]()\n"), 0o644)
	err := add(root, []string{"confirm-action", "--from=" + kitMod}, &bytes.Buffer{})
	if err == nil || !strings.Contains(err.Error(), "the app has a Dialog of its own (handlers/components)") {
		t.Fatalf("got %v", err)
	}
}

func TestLiveAddList(t *testing.T) {
	fakeKit(t)
	root, _ := kitApp(t)
	var out bytes.Buffer
	if err := add(root, []string{"--list", "--from", kitMod}, &out); err != nil {
		t.Fatal(err)
	}
	if want := "example.com/liveui v0.2.0:\n  dialog    ConfirmAction, Dialog\n  document  DocumentViewer\n"; out.String() != want {
		t.Errorf("--list:\n%s", out.String())
	}
	if err := add(root, []string{"nope", "--from", kitMod}, &out); err == nil || !strings.Contains(err.Error(), "no component or package nope") {
		t.Errorf("unknown name: %v", err)
	}
}

func TestSemverLess(t *testing.T) {
	for _, c := range [][2]string{{"v0.18.9", "v0.18.12"}, {"v0.18.12", "v0.19.0"}, {"v1.0.0-rc1", "v1.0.0"}, {"v0.0.0-20261215095334-67d1130c81cf", "v0.1.0"}} {
		if !semverLess(c[0], c[1]) || semverLess(c[1], c[0]) {
			t.Errorf("%s < %s", c[0], c[1])
		}
	}
}

func TestKitChangedComparesTheCopiedFiles(t *testing.T) {
	v1 := fakeKit(t)
	v2 := t.TempDir()
	os.CopyFS(v2, os.DirFS(v1))
	os.WriteFile(filepath.Join(v2, "README.md"), []byte("docs only\n"), 0o644)
	v3 := t.TempDir()
	os.CopyFS(v3, os.DirFS(v1))
	os.WriteFile(filepath.Join(v3, "js/util.ts"), []byte("export const a = 2;\n"), 0o644)
	dirs := map[string]string{"v1": v1, "v2": v2, "v3": v3}
	downloadKit = func(root, mod, version string) (string, string, error) { return dirs[version], version, nil }
	if kitChanged("", kitMod, "dialog", "v1", "v2") {
		t.Error("a change outside the package counted")
	}
	if !kitChanged("", kitMod, "dialog", "v1", "v3") {
		t.Error("a change to a script dialog loads didn't count")
	}
	if kitChanged("", kitMod, "document", "v1", "v3") {
		t.Error("document doesn't load util.ts")
	}
}
