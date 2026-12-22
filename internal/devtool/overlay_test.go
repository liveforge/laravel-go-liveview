package devtool

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func write(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	for name, src := range files {
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

const app = `package main

import (
	"fmt"
	"testing/fstest"

	live "github.com/liveforge/laravel-go-liveview"
)

type Button struct {
	live.Component
	Children live.Node
}

type Badge struct {
	live.Component
	N int
}

var _ = live.Register[Badge]() // registered by hand: left alone

func main() {
	_, err := live.New(live.Config{Templates: fstest.MapFS{
		"components/button.html": {Data: []byte("<button>{{.Children}}</button>")},
		"components/badge.html":  {Data: []byte("<b>{{.N}}</b>")},
		"page.html":              {Data: []byte("<script setup>import Button from \"./components/button\"; import Badge from \"./components/badge\"</script><Button>ok <Badge n=\"2\" /></Button>")},
	}})
	fmt.Println("err:", err)
}
`

func TestOverlay(t *testing.T) {
	root := t.TempDir()
	liveRoot, _ := filepath.Abs("../..")
	sum, _ := os.ReadFile(filepath.Join(liveRoot, "go.sum"))
	write(t, root, map[string]string{
		"go.mod":  "module example.com/app\n\ngo 1.26\n\nrequire github.com/liveforge/laravel-go-liveview v0.0.0\n\nreplace github.com/liveforge/laravel-go-liveview => " + liveRoot + "\n",
		"go.sum":  string(sum),
		"main.go": app,
		"inner/inner.go": `package inner

import lv "github.com/liveforge/laravel-go-liveview"

type Row struct{ lv.LiveComponent }

func local() { type Hidden struct{ lv.Component } }
`,
		"inner/shell.go": "package inner\n\nimport lv \"github.com/liveforge/laravel-go-liveview\"\n\ntype Shell struct {\n\tlv.Layout\n\tChildren lv.Node\n}\n",
		"site/site.go":   "package site\n\nimport (\n\tlive \"github.com/liveforge/laravel-go-liveview\"\n\t\"example.com/app/inner\"\n)\n\ntype Site struct {\n\tinner.Shell\n\tChildren live.Node\n}\n\ntype Plain struct{ inner.Other }\n",
		"inner/other.go": "package inner\n\ntype Other struct{}\n",
		"other/go.mod":   "module example.com/other\n",
		"other/other.go": "package other\n\nimport live \"github.com/liveforge/laravel-go-liveview\"\n\ntype Skip struct{ live.Component }\n",
	})
	units, err := scan(root)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, u := range units {
		rel, _ := filepath.Rel(root, u.dir)
		got = append(got, rel+":"+u.pkg+":"+strings.Join(u.types, ","))
	}
	if want := ".:main:Button inner:inner:Row,Shell site:site:Site"; strings.Join(got, " ") != want {
		t.Fatalf("scan: got %q, want %q", strings.Join(got, " "), want)
	}

	// Only the overlay moves to a temp dir: go keeps its own caches.
	for _, v := range []string{"GOCACHE", "GOMODCACHE"} {
		out, _ := exec.Command("go", "env", v).Output()
		t.Setenv(v, strings.TrimSpace(string(out)))
	}
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	o := newOverlay(root)
	if changed, err := o.refresh(); err != nil || !changed {
		t.Fatalf("first refresh: %v %v", changed, err)
	}
	if changed, _ := o.refresh(); changed {
		t.Fatal("second refresh rewrote the overlay")
	}
	cmd := exec.Command("go", "run", "-overlay="+o.file(), ".")
	cmd.Dir = root
	cmd.Env = append(os.Environ(), "GOWORK=off", "GOFLAGS=-mod=mod")
	out, err := cmd.CombinedOutput()
	if err != nil || !strings.Contains(string(out), "err: <nil>") {
		t.Fatalf("go run: %v\n%s", err, out)
	}
	if _, err := os.Stat(filepath.Join(root, "zz_live_register.go")); !os.IsNotExist(err) {
		t.Fatal("wrote into the project")
	}

	// A removed component leaves the overlay; the old file goes.
	os.Remove(filepath.Join(root, "site", "site.go"))
	before, _ := os.ReadDir(o.dir)
	if changed, _ := o.refresh(); !changed {
		t.Fatal("removal not noticed")
	}
	after, _ := os.ReadDir(o.dir)
	if len(after) != len(before)-1 {
		t.Fatalf("stale file kept: %d -> %d entries", len(before), len(after))
	}
}

// In a module whose go is vuka's shim, which builds with an overlay of
// its own, the registration files go into the packages, so any build
// registers the components.
func TestOverlayInTree(t *testing.T) {
	root := t.TempDir()
	liveRoot, _ := filepath.Abs("../..")
	sum, _ := os.ReadFile(filepath.Join(liveRoot, "go.sum"))
	write(t, root, map[string]string{
		"go.mod":       "module example.com/app\n\ngo 1.26\n\nrequire github.com/liveforge/laravel-go-liveview v0.0.0\n\nreplace github.com/liveforge/laravel-go-liveview => " + liveRoot + "\n\n// github.com/vuka-lang/vuka/v2 stands for the vuka requirement\n",
		"go.sum":       string(sum),
		"main.go":      app,
		"site/site.go": "package site\n\nimport live \"github.com/liveforge/laravel-go-liveview\"\n\ntype Site struct{ live.Component }\n",
		// The project's own file of that name stays as it is.
		"mine/zz_live_register.go": "package mine\n\n// hand-written\n",
		"mine/mine.go":             "package mine\n\nimport live \"github.com/liveforge/laravel-go-liveview\"\n\ntype Mine struct{ live.Component }\n",
		// Templates beside a package's structs are registered with it.
		"cards/card.go":   "package cards\n\nimport live \"github.com/liveforge/laravel-go-liveview\"\n\ntype Card struct{ live.Component }\n\nvar _ = live.Register[Card]()\n",
		"cards/card.html": "<div>card</div>\n",
	})
	for _, v := range []string{"GOCACHE", "GOMODCACHE"} {
		out, _ := exec.Command("go", "env", v).Output()
		t.Setenv(v, strings.TrimSpace(string(out)))
	}
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	o := newOverlay(root)
	if !o.inTree {
		t.Fatal("a vuka module isn't in-tree")
	}
	if changed, err := o.refresh(); err != nil || !changed {
		t.Fatalf("first refresh: %v %v", changed, err)
	}
	if changed, _ := o.refresh(); changed {
		t.Fatal("second refresh rewrote the files")
	}
	gen, err := os.ReadFile(filepath.Join(root, "zz_live_register.go"))
	if err != nil || !strings.Contains(string(gen), "_live.Register[Button]()") {
		t.Fatalf("main's file: %s %v", gen, err)
	}
	cards, err := os.ReadFile(filepath.Join(root, "cards", "zz_live_register.go"))
	if err != nil || !strings.Contains(string(cards), "//go:embed *.html") || !strings.Contains(string(cards), "_live.Files(_liveFiles)") || strings.Contains(string(cards), "Register[Card]") {
		t.Fatalf("cards' file: %s %v", cards, err)
	}
	vet := exec.Command("go", "vet", "./cards")
	vet.Dir = root
	vet.Env = append(os.Environ(), "GOWORK=off", "GOFLAGS=-mod=mod")
	if out, err := vet.CombinedOutput(); err != nil {
		t.Fatalf("go vet ./cards: %v\n%s", err, out)
	}
	if mine, _ := os.ReadFile(filepath.Join(root, "mine", "zz_live_register.go")); string(mine) != "package mine\n\n// hand-written\n" {
		t.Fatalf("overwrote the project's file: %s", mine)
	}
	// main imports the component packages, which nothing else imports.
	imp, err := os.ReadFile(filepath.Join(root, importsFile))
	if err != nil || !strings.Contains(string(imp), `_ "example.com/app/cards"`) || !strings.Contains(string(imp), `_ "example.com/app/site"`) {
		t.Fatalf("main's imports: %s %v", imp, err)
	}
	// This app's templates are in Config.Templates, which a linked
	// co-located package (cards) refuses: leave the imports out.
	os.Remove(filepath.Join(root, importsFile))
	// A plain go run, with no overlay, registers the components.
	cmd := exec.Command("go", "run", ".")
	cmd.Dir = root
	cmd.Env = append(os.Environ(), "GOWORK=off", "GOFLAGS=-mod=mod")
	out, err := cmd.CombinedOutput()
	if err != nil || !strings.Contains(string(out), "err: <nil>") {
		t.Fatalf("go run: %v\n%s", err, out)
	}
	// A removed component's file goes.
	os.Remove(filepath.Join(root, "site", "site.go"))
	if changed, _ := o.refresh(); !changed {
		t.Fatal("removal not noticed")
	}
	if _, err := os.Stat(filepath.Join(root, "site", "zz_live_register.go")); !os.IsNotExist(err) {
		t.Fatal("stale file kept")
	}
}

// The embed.FS in public/ is registered with live.Public, unless the app
// does it itself; an .html there is a public file, not a template.
func TestScanPublic(t *testing.T) {
	root := t.TempDir()
	write(t, root, map[string]string{
		"go.mod":            "module example.com/app\n",
		"public/index.html": "<p>hi</p>",
		"public/embed.go":   "package public\n\nimport \"embed\"\n\n//go:embed all:*\nvar files embed.FS\n",
		"other/embed.go":    "package other\n\nimport \"embed\"\n\n//go:embed *.txt\nvar files embed.FS\n",
	})
	units, err := scan(root)
	if err != nil || len(units) != 1 || units[0].public != "files" || units[0].html || units[0].pkg != "public" {
		t.Fatalf("%+v %v", units, err)
	}
	if src := string(source(units[0], false)); !strings.Contains(src, "_ = _live.Public(files)") || strings.Contains(src, "embed") && strings.Contains(src, "_liveFiles") {
		t.Fatalf("%s", src)
	}
	write(t, root, map[string]string{
		"public/live.go": "package public\n\nimport live \"github.com/liveforge/laravel-go-liveview\"\n\nvar _ = live.Public(files)\n",
	})
	if units, _ := scan(root); len(units) != 0 {
		t.Fatalf("registered by hand: %+v", units)
	}
}

// Outside vuka, registration files an in-tree run left in the packages
// are removed: the overlay carries them, at build time only.
func TestOverlayRemovesInTree(t *testing.T) {
	root := t.TempDir()
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	write(t, root, map[string]string{
		"go.mod":                    "module example.com/app\n",
		"mine/zz_live_register.go":  "package mine\n\n// hand-written\n",
		"cards/zz_live_register.go": generatedHeader + "\n\npackage cards\n",
	})
	o := newOverlay(root)
	if _, err := o.refresh(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, "cards", "zz_live_register.go")); err == nil {
		t.Fatal("the generated file stayed in the package")
	}
	if _, err := os.Stat(filepath.Join(root, "mine", "zz_live_register.go")); err != nil {
		t.Fatal("the project's own file was removed")
	}
}

// live register writes the files into the packages; later runs see them
// and keep them there, so plain go commands register the components.
func TestRegisterInTree(t *testing.T) {
	root := t.TempDir()
	write(t, root, map[string]string{
		"go.mod":          "module example.com/app\n",
		"main.go":         "package main\n\nimport _ \"example.com/app/ui\"\n\nfunc main() {}\n",
		"ui/card.go":      "package ui\n\nimport live \"github.com/liveforge/laravel-go-liveview\"\n\ntype Card struct{ live.Component }\n",
		"pages/orders.go": "package pages\n\nimport live \"github.com/liveforge/laravel-go-liveview\"\n\ntype Orders struct{ live.LiveComponent }\n",
	})
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	if newOverlay(root).inTree {
		t.Fatal("in-tree before live register")
	}
	o := newOverlay(root)
	o.inTree = true
	if _, err := o.refresh(); err != nil {
		t.Fatal(err)
	}
	if !newOverlay(root).inTree {
		t.Fatal("the written files don't keep it in-tree")
	}
	imp, err := os.ReadFile(filepath.Join(root, importsFile))
	if err != nil || !strings.Contains(string(imp), `_ "example.com/app/pages"`) || !strings.Contains(string(imp), `_ "example.com/app/ui"`) {
		t.Fatalf("imports: %s %v", imp, err)
	}
}

// Starting dev after live register migrates both the page and the main
// imports file. Subsequent watcher refreshes must stay in overlay mode.
func TestDevPrefersOverlay(t *testing.T) {
	root := t.TempDir()
	write(t, root, map[string]string{
		"go.mod":  "module example.com/app\n\ngo 1.27\n",
		"main.go": "package main\nimport _ \"github.com/liveforge/laravel-go-liveview\"\nfunc main() {}\n",
		"handlers/pages/admin/academiclevels/page.go":              "package academiclevels\nimport live \"github.com/liveforge/laravel-go-liveview\"\ntype AcademicLevels struct{ live.LiveComponent }\n",
		"handlers/pages/admin/academiclevels/academic_levels.html": "<main>Levels</main>",
		"custom/zz_live_register.go":                               "package custom\n",
		"other/go.mod":                                             "module example.com/other\n",
		"other/zz_live_register.go":                                generatedHeader + "\npackage other\n",
	})
	o := newOverlay(root)
	o.inTree = true
	if _, err := o.refresh(); err != nil {
		t.Fatal(err)
	}
	o = newOverlay(root)
	if !o.inTree {
		t.Fatal("missing generated registrations before dev")
	}
	if err := o.prepareDev(); err != nil {
		t.Fatal(err)
	}
	if changed, err := o.refresh(); err != nil || changed {
		t.Fatalf("watcher refresh: changed=%v err=%v", changed, err)
	}
	for _, name := range []string{importsFile, "handlers/pages/admin/academiclevels/zz_live_register.go"} {
		if _, err := os.Stat(filepath.Join(root, name)); !os.IsNotExist(err) {
			t.Fatalf("%s still on disk: %v", name, err)
		}
	}
	for _, name := range []string{"custom/zz_live_register.go", "other/zz_live_register.go"} {
		if _, err := os.Stat(filepath.Join(root, name)); err != nil {
			t.Fatal(err)
		}
	}
	c := exec.Command("go", "list", "-find", "-f", "{{.GoFiles}}", ".", "./handlers/pages/admin/academiclevels")
	c.Dir = root
	c.Env = withOverlay(append(os.Environ(), "GOWORK=off"), o.file())
	out, err := c.CombinedOutput()
	if err != nil || !strings.Contains(string(out), importsFile) || !strings.Contains(string(out), "zz_live_register.go") {
		t.Fatalf("go list with dev GOFLAGS: %v %s", err, out)
	}
}

func TestDevKeepsRegistrationsIfOverlayWriteFails(t *testing.T) {
	root := t.TempDir()
	write(t, root, map[string]string{"go.mod": "module example.com/app\n", "zz_live_register.go": generatedHeader + "\npackage main\n"})
	o := newOverlay(root)
	o.dir = t.TempDir()
	if err := os.Mkdir(o.file(), 0755); err != nil {
		t.Fatal(err)
	}
	if err := o.prepareDev(); err == nil {
		t.Fatal("expected an overlay write failure")
	}
	if !ours(filepath.Join(root, "zz_live_register.go")) {
		t.Fatal("removed the registration before writing the overlay")
	}
}
