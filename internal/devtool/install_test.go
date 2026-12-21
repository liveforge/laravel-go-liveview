package devtool

import (
	"bytes"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const stockApp = `package bootstrap

import (
	laravel "go.laravel.com"

	"app/resources"
	"app/routes"
)

// Options are the application's options.
func Options() laravel.Options {
	return laravel.Options{
		Views:  resources.Views,
		Routes: routes.Web,
	}
}
`

// newApp writes a stock Inertia app of the framework's starter kit, which
// requires the library at v0.18.11 already (live install's go get is
// network work, not tested here).
func newApp(t *testing.T) (root string, write func(name, body string), read func(name string) string) {
	t.Helper()
	root = t.TempDir()
	write = func(name, body string) {
		os.MkdirAll(filepath.Dir(filepath.Join(root, name)), 0o755)
		os.WriteFile(filepath.Join(root, name), []byte(body), 0o644)
	}
	read = func(name string) string { b, _ := os.ReadFile(filepath.Join(root, name)); return string(b) }
	stubLibrary(t, "v0.18.11")
	write("go.mod", "module app\n\ngo 1.26\n\nrequire (\n\tgithub.com/liveforge/laravel-go-liveview v0.18.11\n\tgithub.com/liveforge/laravel-go-liveview/laravel v0.18.11\n\tgo.laravel.com v0.3.0\n)\n")
	write("bootstrap/app.go", stockApp)
	write("resources/resources.go", "package resources\n\nimport \"embed\"\n\n//go:embed views\nvar files embed.FS\n\nvar Views = files\n")
	write("resources/css/app.css", "@import 'tailwindcss';\n")
	write("tsconfig.json", "{}\n")
	write("package.json", "{\n  \"private\": true,\n  \"devDependencies\": {\n    \"vite\": \"^7\"\n  }\n}\n")
	write("vite.config.ts", "import laravel from 'laravel-vite-plugin';\nimport { defineConfig } from 'vite';\n\nexport default defineConfig({\n  plugins: [\n    laravel({\n      input: ['resources/css/app.css', 'resources/js/app.ts'],\n    }),\n  ],\n});\n")
	write(".air.toml", "[build]\nkill_delay = \"3s\"\n")
	write(".gitignore", "/node_modules\n")
	return root, write, read
}

// stubLibrary has the npm package copied from this checkout, as go.mod's
// version of the library.
func stubLibrary(t *testing.T, v string) {
	lib, _ := filepath.Abs("../..")
	old := libraryModule
	libraryModule = func(string) (string, string, error) { return v, lib, nil }
	t.Cleanup(func() { libraryModule = old })
}

func stubCLI(t *testing.T, v string) {
	old := cliVersion
	cliVersion = func() string { return v }
	t.Cleanup(func() { cliVersion = old })
}

// A dry run shows every step and writes nothing; the run makes them, and
// an app with nothing left is said to be installed.
func TestInstallSetsUpAFreshApp(t *testing.T) {
	root, _, read := newApp(t)
	stubCLI(t, "")
	before := read("bootstrap/app.go") + read("package.json") + read("vite.config.ts")

	var out bytes.Buffer
	if err := install(root, []string{"--dry-run"}, &out); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"nothing is written", "✓ go.mod requires github.com/liveforge/laravel-go-liveview v0.18.11",
		"+ handlers/layouts/app_layout.go and .html", "+ vite.config.ts: live() plugin",
		"+++ handlers/layouts/app_layout.html (new)", `+   {{ vite("resources/css/app.css", "resources/js/live.ts") }}`,
		"--- bootstrap/app.go", `+ 		Packages: []laravel.Package{livelaravel.New(livelaravel.Config{Templates: resources.Views, Vite: true})},`,
		`+ 	_ "app/handlers/layouts"`, `+ 	livelaravel "github.com/liveforge/laravel-go-liveview/laravel"`,
		"+ package.json: laravel-go-liveview from .live/npm/laravel-go-liveview",
		"→ go install github.com/liveforge/laravel-go-liveview/cmd/live@v0.18.11", "→ npm install",
	} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("dry run lacks %q:\n%s", want, out.String())
		}
	}
	if after := read("bootstrap/app.go") + read("package.json") + read("vite.config.ts"); after != before || read("handlers/layouts/app_layout.go") != "" {
		t.Fatal("a dry run wrote files")
	}

	// The file steps, as install makes them (it then runs npm install, go
	// install and go build).
	out.Reset()
	s := &setup{root: root, module: "app", version: "v0.18.11", e: newEdits(root, false), w: &out}
	if err := s.run(); err != nil {
		t.Fatal(err)
	}
	if s.todo != 0 {
		t.Errorf("steps left to do by hand:\n%s", out.String())
	}
	app := read("bootstrap/app.go")
	if _, err := parser.ParseFile(token.NewFileSet(), "app.go", app, 0); err != nil {
		t.Fatalf("bootstrap/app.go doesn't parse: %v\n%s", err, app)
	}
	if !strings.Contains(app, "// Options are the application's options.") {
		t.Errorf("bootstrap/app.go lost its comment:\n%s", app)
	}
	if !strings.Contains(read("handlers/layouts/app_layout.go"), "live.Layout") || !strings.Contains(read("vite.config.ts"), "live({") {
		t.Errorf("layout or vite.config.ts not set up")
	}

	// Installed: nothing to change.
	// npm install links node_modules to the copy.
	os.MkdirAll(filepath.Join(root, "node_modules"), 0o755)
	if err := os.Symlink("../.live/npm/laravel-go-liveview", filepath.Join(root, "node_modules", "laravel-go-liveview")); err != nil {
		t.Fatal(err)
	}
	stubCLI(t, "v0.18.11")
	out.Reset()
	if err := install(root, []string{"--dry-run"}, &out); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "liveview v0.18.11 is already installed; nothing to change") {
		t.Errorf("an installed app isn't seen as installed:\n%s", out.String())
	}
	out.Reset()
	if err := doctor(root, &out); err != nil {
		t.Fatalf("%v\n%s", err, out.String())
	}
	if !strings.Contains(out.String(), "live doctor: all good") {
		t.Errorf("doctor:\n%s", out.String())
	}
}

// An app set up by hand, as one from before live install: its own
// registration is kept, and its one layout gains the entry.
func TestInstallFinishesAnExistingSetup(t *testing.T) {
	root, write, read := newApp(t)
	stubCLI(t, "v0.18.11")
	write("handlers/pages/live.go", "package pages\n\nvar Live = livelaravel.New(livelaravel.Config{Vite: true})\n")
	write("handlers/layouts/admin_layout.go", "package layouts\n\ntype AdminLayout struct {\n\tlive.Layout\n}\n")
	write("handlers/layouts/admin_layout.html", "<html>\n<head>\n    {{ vite(\"resources/css/app.css\") }}\n</head>\n</html>\n")

	var out bytes.Buffer
	s := &setup{root: root, module: "app", version: "v0.18.11", e: newEdits(root, false), w: &out}
	if err := s.run(); err != nil {
		t.Fatal(err)
	}
	if read("bootstrap/app.go") != stockApp {
		t.Errorf("an app that registers the package elsewhere had bootstrap/app.go changed:\n%s", read("bootstrap/app.go"))
	}
	if got := read("handlers/layouts/admin_layout.html"); !strings.Contains(got, `{{ vite("resources/css/app.css", "resources/js/live.ts") }}`) {
		t.Errorf("layout:\n%s", got)
	}
	if read("handlers/layouts/app_layout.go") != "" {
		t.Error("a layout was created beside the app's own")
	}
}

func TestDoctorNamesEachProblem(t *testing.T) {
	root, write, _ := newApp(t)
	stubCLI(t, "v0.18.9")
	write("package.json", "{\n  \"devDependencies\": {\n    \"laravel-go-liveview\": \"github:liveforge/laravel-go-liveview#v0.18.10\"\n  }\n}\n")
	var out bytes.Buffer
	err := doctor(root, &out)
	if err == nil {
		t.Fatalf("doctor found nothing:\n%s", out.String())
	}
	for _, want := range []string{
		"✓ go.mod: github.com/liveforge/laravel-go-liveview and github.com/liveforge/laravel-go-liveview/laravel v0.18.11",
		"✗ package.json installs laravel-go-liveview from github:liveforge/laravel-go-liveview#v0.18.10, not from the Go module → laravel live:upgrade",
		"✗ node_modules lacks laravel-go-liveview → npm install",
		"✗ the live command is v0.18.9, go.mod has v0.18.11 → laravel live:upgrade v0.18.11",
		"✗ setup: live install would change",
	} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("doctor lacks %q:\n%s", want, out.String())
		}
	}
	if b, _ := os.ReadFile(filepath.Join(root, "bootstrap", "app.go")); string(b) != stockApp {
		t.Error("doctor changed a file")
	}
}

func TestAddPackage(t *testing.T) {
	for name, c := range map[string]struct{ src, want string }{
		"packages listed": {
			strings.Replace(stockApp, "Routes: routes.Web,", "Routes: routes.Web,\n\t\tPackages: []laravel.Package{gql.Package()},", 1),
			"Packages: []laravel.Package{gql.Package(), livelaravel.New(livelaravel.Config{Templates: resources.Views, Vite: true})},",
		},
		"empty list": {
			strings.Replace(stockApp, "Routes: routes.Web,", "Routes: routes.Web,\n\t\tPackages: []laravel.Package{},", 1),
			"Packages: []laravel.Package{livelaravel.New(livelaravel.Config{Templates: resources.Views, Vite: true})},",
		},
	} {
		out, why := addPackage([]byte(c.src), "app", true, true, "")
		if why != "" || !strings.Contains(string(out), c.want) || !strings.Contains(string(out), `livelaravel "github.com/liveforge/laravel-go-liveview/laravel"`) {
			t.Errorf("%s: %s\n%s", name, why, out)
		}
	}
	if _, why := addPackage([]byte("package bootstrap\n\nfunc Options() {}\n"), "app", true, true, ""); !strings.Contains(why, "register the package") {
		t.Errorf("no laravel.Options: %q", why)
	}
}

func TestAddEntry(t *testing.T) {
	for in, want := range map[string]string{
		`{{vite "resources/css/app.css"}}`:    `{{vite "resources/css/app.css" "resources/js/live.ts"}}`,
		`{{ vite("resources/css/app.css") }}`: `{{ vite("resources/css/app.css", "resources/js/live.ts") }}`,
		"<head>\n  <title>x</title>\n</head>": "<head>\n  <title>x</title>\n  {{ vite(\"resources/js/live.ts\") }}\n</head>",
		`{{- vite "a.css" -}}`:                `{{- vite "a.css" "resources/js/live.ts" -}}`,
	} {
		if got, ok := addEntry(in, "resources/js/live.ts"); !ok || got != want {
			t.Errorf("%s:\n got %s\nwant %s", in, got, want)
		}
	}
}

func TestBinaryVersion(t *testing.T) {
	out := "/Users/x/go/bin/live: go1.27.3\n\tpath\tgithub.com/liveforge/laravel-go-liveview/cmd/live\n\tmod\tgithub.com/liveforge/laravel-go-liveview\tv0.18.10\th1:abc=\n\tdep\tgolang.org/x/net\tv0.65.0\n"
	if got := binaryVersion(out); got != "v0.18.10" {
		t.Errorf("binaryVersion = %q", got)
	}
}

func TestInstallArgs(t *testing.T) {
	for args, want := range map[string]bool{"": true, "--dry-run": true, "--version v1": true, "-n --version=v1": true, "./cmd/x": false, "-v ./...": false} {
		if got := installArgs(strings.Fields(args)); got != want {
			t.Errorf("%q: %v", args, got)
		}
	}
}
