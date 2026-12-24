package devtool

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A Go file's liveui import becomes the ui package; an alias goes, its
// uses becoming ui.X, unless the file has a ui of its own.
func TestFoldGo(t *testing.T) {
	cases := []struct{ name, in, want string }{
		{"alias", "package p\n\nimport lu \"github.com/liveforge/liveui/components\"\n\nvar q lu.TableQuery\n\nfunc f() { _ = lu.QueryOf(nil); lu := 1; _ = lu }\n",
			"package p\n\nimport \"github.com/liveforge/laravel-go-liveview/ui\"\n\nvar q ui.TableQuery\n\nfunc f() { _ = ui.QueryOf(nil); lu := 1; _ = lu }\n"},
		{"no alias", "package p\n\nimport \"github.com/liveforge/liveui/components\"\n\nvar t = components.Toast{Tone: components.Success}\n",
			"package p\n\nimport \"github.com/liveforge/laravel-go-liveview/ui\"\n\nvar t = ui.Toast{Tone: ui.Success}\n"},
		{"blank: livelaravel brings the kit", "package p\n\nimport _ \"github.com/liveforge/liveui/components\"\n\nvar x = 1\n",
			"package p\n\nvar x = 1\n"},
		{"blank in a block", "package p\n\nimport (\n\t\"fmt\"\n\n\t_ \"github.com/liveforge/liveui/components\"\n)\n\nvar _ = fmt.Sprint\n",
			"package p\n\nimport (\n\t\"fmt\"\n)\n\nvar _ = fmt.Sprint\n"},
		{"ui taken", "package p\n\nimport (\n\tlui \"github.com/liveforge/liveui/components\"\n\t\"example.com/x/ui\"\n)\n\nvar a, b = lui.Success, ui.X\n",
			"package p\n\nimport (\n\t\"example.com/x/ui\"\n\tlui \"github.com/liveforge/laravel-go-liveview/ui\"\n)\n\nvar a, b = lui.Success, ui.X\n"},
	}
	for _, c := range cases {
		got, changed := foldGo([]byte(c.in))
		if !changed || string(got) != c.want {
			t.Errorf("%s:\n%s\nwant:\n%s", c.name, got, c.want)
		}
	}
	if _, changed := foldGo([]byte("package p\n\nimport \"fmt\"\n")); changed {
		t.Error("a file without liveui changed")
	}
}

// Templates import "live/ui", a LiveuiDialog is a LiveDialog, and
// stylesheets import the library's npm package.
func TestFoldTemplateAndCSS(t *testing.T) {
	got, _ := foldTemplate([]byte("<script setup>\n  import { Card } from \"github.com/liveforge/liveui/components\"\n  import LiveuiDialog from 'github.com/liveforge/liveui/components'\n</script>\n<Card /><LiveuiDialog></LiveuiDialog>"))
	want := "<script setup>\n  import { Card } from \"live/ui\"\n  import LiveDialog from 'live/ui'\n</script>\n<Card /><LiveDialog></LiveDialog>"
	if string(got) != want {
		t.Errorf("template:\n%s\nwant:\n%s", got, want)
	}
	got, _ = foldCSS([]byte("@import \"tailwindcss\";\n@import 'liveui/css/theme.css';\n@import \"liveui/css\";\n"))
	want = "@import \"tailwindcss\";\n@import 'laravel-go-liveview/ui/css/theme.css';\n@import \"laravel-go-liveview/ui/css\";\n"
	if string(got) != want {
		t.Errorf("css:\n%s\nwant:\n%s", got, want)
	}
}

// foldModules drops the folded modules from go.mod and rewrites the app.
func TestFoldModules(t *testing.T) {
	root := t.TempDir()
	write := func(name, src string) {
		p := filepath.Join(root, name)
		os.MkdirAll(filepath.Dir(p), 0o755)
		os.WriteFile(p, []byte(src), 0o644)
	}
	write("go.mod", "module app\n\ngo 1.27\n\nrequire (\n\tgithub.com/liveforge/laravel-go-liveview v0.21.5\n\tgithub.com/liveforge/laravel-go-liveview/laravel v0.21.5\n\tgithub.com/liveforge/liveui v0.5.0\n)\n\nreplace github.com/liveforge/liveui => ../liveui\n")
	write("pages/p.go", "package pages\n\nimport lu \"github.com/liveforge/liveui/components\"\n\nvar _ lu.TableQuery\n")
	write("pages/p.html", "<script setup>\nimport { Card } from \"github.com/liveforge/liveui/components\"\n</script>\n<Card />")
	write("resources/css/app.css", "@import \"liveui/css\";\n")
	write("node_modules/liveui/x.html", "github.com/liveforge/liveui/components")
	if !needsFold(root) {
		t.Fatal("needsFold: false")
	}
	var out strings.Builder
	if err := foldModules(root, &out); err != nil {
		t.Fatal(err)
	}
	gomod, _ := os.ReadFile(filepath.Join(root, "go.mod"))
	if strings.Contains(string(gomod), "/laravel ") || strings.Contains(string(gomod), "liveui") || !strings.Contains(string(gomod), modPath+" v0.21.5") {
		t.Errorf("go.mod:\n%s", gomod)
	}
	for name, want := range map[string]string{
		"pages/p.go":                 "import \"github.com/liveforge/laravel-go-liveview/ui\"\n\nvar _ ui.TableQuery",
		"pages/p.html":               `from "live/ui"`,
		"resources/css/app.css":      `"laravel-go-liveview/ui/css"`,
		"node_modules/liveui/x.html": "github.com/liveforge/liveui/components",
	} {
		if b, _ := os.ReadFile(filepath.Join(root, name)); !strings.Contains(string(b), want) {
			t.Errorf("%s:\n%s\nwant %q", name, b, want)
		}
	}
	if needsFold(root) {
		t.Error("needsFold after folding")
	}
	if !foldsInto("latest") || !foldsInto("v0.22.0") || !foldsInto("v0.23.1") || foldsInto("v0.21.5") || !foldsInto("v0.1.1") || foldsInto("v0.1.0") || foldsInto("v0.2.0") {
		t.Error("foldsInto")
	}
}

// live/ is short for the library's module, and liveui's old package is
// its ui, as the engine reads them.
func TestGoSpec(t *testing.T) {
	for in, want := range map[string]string{
		"live/ui":                                "github.com/liveforge/laravel-go-liveview/ui",
		"github.com/liveforge/liveui/components": "github.com/liveforge/laravel-go-liveview/ui",
		"github.com/acme/kit":                    "github.com/acme/kit",
		"vue":                                    "vue",
		"live":                                   "live",
	} {
		if got := goSpec(in); got != want {
			t.Errorf("goSpec(%q) = %q, want %q", in, got, want)
		}
	}
	if !goPackage("live/ui") || !namedGoImport("live/ui") || goPackage("vue") {
		t.Error("goPackage: live/ui is a Go package, vue isn't")
	}
	if shortSpec(uiPath) != "live/ui" || shortSpec("github.com/acme/kit") != "github.com/acme/kit" {
		t.Error("shortSpec")
	}
	if kitTagName(modPath) != "live" || kitAlias(uiPath) != "live" {
		t.Error("the library's kit name is live")
	}
}

// The editor completes the library's ui package as live/ui, and its
// components after from "live/ui", as it does a kit's.
func TestLSPCompletesTheUIPackage(t *testing.T) {
	root := t.TempDir()
	lib, _ := filepath.Abs("../..")
	os.WriteFile(filepath.Join(root, "go.mod"), []byte("module app\n\ngo 1.27\n\nrequire "+modPath+" v0.0.0\n\nreplace "+modPath+" => "+lib+"\n"), 0o644)
	c := start(t, root)
	uri := pathURI(filepath.Join(root, "handlers", "pages", "home", "home.html"))
	text := "<main></main>\n<script setup>\n  import { Bu } from \"live/ui\"\n  import X from \"live/\n  import {\n    Card,\n    Dia\n  } from \"live/ui\"\n</script>\n<Card />\n"
	c.notify("textDocument/didOpen", map[string]any{"textDocument": map[string]any{"uri": uri, "languageId": "html", "version": 1, "text": text}})
	at := func(line, ch int) string {
		return string(c.call("textDocument/completion", map[string]any{"textDocument": map[string]any{"uri": uri}, "position": position{line, ch}}, nil))
	}
	if got := at(2, 13); !strings.Contains(got, `"label":"Button"`) || !strings.Contains(got, `"detail":"live/ui"`) {
		t.Errorf("import { Bu } from live/ui: %s", got)
	}
	if got := at(3, 22); !strings.Contains(got, `"label":"live/ui"`) || !strings.Contains(got, `"newText":"live/ui"`) || strings.Contains(got, "examples") {
		t.Errorf("from \"live/: %s", got)
	}
	if got := at(6, 7); !strings.Contains(got, `"label":"Dialog"`) || strings.Contains(got, `"label":"Card"`) {
		t.Errorf("braces over several lines: %s", got)
	}
	// <Card> is the ui package's: its definition is card.html.
	got := string(c.call("textDocument/definition", map[string]any{"textDocument": map[string]any{"uri": uri}, "position": position{9, 2}}, nil))
	if !strings.Contains(got, filepath.ToSlash(filepath.Join(lib, "ui", "card"))) {
		t.Errorf("definition of <Card>: %s", got)
	}
}

// From v0.22.0 an app's go.mod names go.laravel.com and liveview's one
// module, not livelaravel's: the framework's helpers still complete.
func TestLSPKnowsLaravelFromTheOneModule(t *testing.T) {
	root := t.TempDir()
	os.WriteFile(filepath.Join(root, "go.mod"), []byte("module app\n\nrequire (\n\t"+modPath+" v0.22.0\n\tgo.laravel.com v0.3.0\n)\n"), 0o644)
	dir := filepath.Join(root, "resources", "views", "live")
	os.MkdirAll(dir, 0o755)
	os.WriteFile(filepath.Join(dir, "counter.go"), []byte("package live\n\ntype Counter struct{ Clicks int }\n"), 0o644)
	c := start(t, root)
	uri := pathURI(filepath.Join(dir, "counter.html"))
	c.notify("textDocument/didOpen", map[string]any{"textDocument": map[string]any{"uri": uri, "languageId": "html", "version": 1, "text": "{{cs}}"}})
	res := c.call("textDocument/completion", map[string]any{"textDocument": map[string]any{"uri": uri}, "position": position{0, 4}}, nil)
	if !strings.Contains(string(res), `"label":"csrfField"`) {
		t.Errorf("no framework helpers: %s", res)
	}
}

// The numbers started again at v0.1.1, after v0.30.2.
func TestRenumberedVersionsComeLast(t *testing.T) {
	order := []string{"v0.1.0", "v0.2.0", "v0.21.5", "v0.22.0", "v0.30.2", "v0.1.1", "v0.1.2-0.20261224000000-abcdef123456", "v0.1.2", "v0.1.10", "v0.31.0", "v1.0.0"}
	for i, a := range order {
		for j, b := range order {
			if got := libLess(a, b); got != (i < j) {
				t.Errorf("libLess(%s, %s) = %v", a, b, got)
			}
		}
	}
}
