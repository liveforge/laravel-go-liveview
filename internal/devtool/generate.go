package devtool

import (
	"bytes"
	"errors"
	"fmt"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"text/template"
	"unicode"
)

// Generate writes a new page, layout or component and prints what it wrote:
//
//	live new layout AdminLayout [--live] [dir]       admin_layout.go, admin_layout.html
//	live new page Orders [dir]                       orders.go, orders.html, orders_test.go
//	live new page Products --model=Product [dir]     the page of a model's rows, its form and a feature test
//	live new component Card [dir]                    card.go, card.html, card_test.go
//	live new component Chart --island=vue [dir]      chart.vue (or react, svelte)
//
// It never overwrites a file. dir is the current directory for a page, ./layouts for a layout,
// ./components for a component.
func Generate(args []string) error {
	var kind, name, dir, island, model string
	var rest []string
	stateful := false
	for _, a := range args {
		if a == "--live" || a == "-live" {
			stateful = true
			continue
		}
		if v, ok := strings.CutPrefix(a, "--island="); ok {
			island = v
			continue
		}
		if v, ok := strings.CutPrefix(a, "--model="); ok {
			model = v
			continue
		}
		rest = append(rest, a)
	}
	if len(rest) < 2 {
		return ErrUsage
	}
	kind, name = rest[0], rest[1]
	if len(rest) > 2 {
		dir = rest[2]
	}
	if !goName.MatchString(name) {
		return fmt.Errorf("new %s %s: name it as a Go type, like OrderList", kind, name)
	}
	if stateful && kind != "layout" {
		return fmt.Errorf("new %s: --live is for layouts", kind)
	}
	switch kind {
	case "page":
		if island != "" {
			return fmt.Errorf("new page: --island is for components")
		}
		if dir == "" {
			dir = "."
		}
		root, rootErr := moduleRoot()
		if model != "" {
			if rootErr != nil {
				return rootErr
			}
			return generateCRUD(root, dir, name, model)
		}
		if err := generate(dir, name, pageFiles); err != nil {
			return err
		}
		if rootErr == nil {
			if abs, err := filepath.Abs(dir); err == nil {
				if rel, err := filepath.Rel(root, abs); err == nil && !strings.HasPrefix(rel, "..") {
					routeHint(root, modulePath(root)+"/"+filepath.ToSlash(rel), packageOf(dir), name)
				}
			}
		}
		return nil
	case "layout":
		if island != "" {
			return fmt.Errorf("new layout: --island is for components")
		}
		if dir == "" {
			dir = "layouts"
		}
		if stateful {
			return generate(dir, name, liveLayoutScaffold)
		}
		return generate(dir, name, layoutScaffold)
	case "component":
		if dir == "" {
			dir = "components"
		}
		if island != "" {
			f, ok := islandFiles[island]
			if !ok {
				return fmt.Errorf("new component --island=%s: vue, react or svelte", island)
			}
			return generate(dir, name, []genFile{f})
		}
		return generate(dir, name, componentFiles)
	}
	return fmt.Errorf("new %s: page, component or layout", kind)
}

var goName = regexp.MustCompile(`^[A-Z][A-Za-z0-9]*$`)

type genFile struct {
	ext  string // "_test.go", ".html", …
	text string
}

type genData struct {
	Package, Name, Snake, Kebab, Title, Var string
}

func generate(dir, name string, files []genFile) error {
	snake := strings.ReplaceAll(kebab(name), "-", "_")
	d := genData{Package: packageOf(dir), Name: name, Snake: snake, Kebab: kebab(name), Title: words(name), Var: strings.ToLower(name[:1])}
	type out struct {
		path string
		data []byte
	}
	var outs []out
	for _, f := range files {
		p := filepath.Join(dir, snake+f.ext)
		if f.ext == ".vue" || f.ext == ".jsx" || f.ext == ".svelte" {
			p = filepath.Join(dir, d.Kebab+f.ext)
		}
		if _, err := os.Stat(p); err == nil {
			return fmt.Errorf("%s exists; nothing written", p)
		} else if !errors.Is(err, os.ErrNotExist) {
			return err
		}
		var b bytes.Buffer
		if err := template.Must(template.New("").Delims("[[", "]]").Parse(f.text)).Execute(&b, d); err != nil {
			return err
		}
		outs = append(outs, out{p, b.Bytes()})
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	for _, o := range outs {
		if err := os.WriteFile(o.path, o.data, 0o644); err != nil {
			return err
		}
		fmt.Println("live: wrote", o.path)
	}
	return nil
}

// packageOf is the package of dir's Go files, or one named after dir.
func packageOf(dir string) string {
	if ms, _ := filepath.Glob(filepath.Join(dir, "*.go")); len(ms) > 0 {
		for _, m := range ms {
			if f, err := parser.ParseFile(token.NewFileSet(), m, nil, parser.PackageClauseOnly); err == nil && !strings.HasSuffix(f.Name.Name, "_test") {
				return f.Name.Name
			}
		}
	}
	abs, _ := filepath.Abs(dir)
	base := strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			return unicode.ToLower(r)
		}
		return -1
	}, filepath.Base(abs))
	if base == "" || unicode.IsDigit(rune(base[0])) {
		return "main"
	}
	return base
}

// words is OrderList as "Order list".
func words(s string) string {
	w := strings.ReplaceAll(kebab(s), "-", " ")
	return strings.ToUpper(w[:1]) + w[1:]
}

var layoutScaffold = []genFile{{".go", `package [[.Package]]

import live "github.com/liveforge/laravel-go-liveview"

// [[.Name]] wraps a page as <[[.Name]] title="…">…</[[.Name]]>.
type [[.Name]] struct {
	live.Component
}
`}, {".html", `<!doctype html>
<html lang="en">
<head>
  <meta charset="utf-8">
  <title>{{ Title }}</title>
</head>
<body>
  <main>{{ Children }}</main>
</body>
</html>
`}}

var liveLayoutScaffold = []genFile{{".go", `package [[.Package]]

import live "github.com/liveforge/laravel-go-liveview"

// [[.Name]] wraps a page as <[[.Name]] title="…">…</[[.Name]]>. Its state
// stays while the browser moves between the pages that use it.
type [[.Name]] struct {
	live.Component
	MenuOpen live.State[bool]
}

func ([[.Var]] *[[.Name]]) ToggleMenu() {
	[[.Var]].MenuOpen.Set(![[.Var]].MenuOpen.Get())
}
`}, {".html", `<!doctype html>
<html lang="en">
<head>
  <meta charset="utf-8">
  <title>{{ Title }}</title>
</head>
<body>
  <button type="button" @click="ToggleMenu" aria-expanded='{{ MenuOpen ? "true" : "false" }}'>Menu</button>
  <nav :if="MenuOpen"><a href="/">Home</a></nav>
  <main>{{ Children }}</main>
</body>
</html>
`}}

var pageFiles = []genFile{{".go", `package [[.Package]]

import live "github.com/liveforge/laravel-go-liveview"

// [[.Name]] is a live page; [[.Snake]].html is its template.
type [[.Name]] struct {
	live.LiveComponent
	Count int
}

// Add runs on @click="Add".
func ([[.Var]] *[[.Name]]) Add() { [[.Var]].Count++ }
`}, {".html", `<main>
  <h1>[[.Title]]</h1>
  <p>Clicked {{ Count }} times</p>
  <button @click="Add">Add</button>
</main>
`}, {"_test.go", `package [[.Package]]

import (
	"net/http"
	"testing"

	live "github.com/liveforge/laravel-go-liveview"
	"github.com/liveforge/laravel-go-liveview/livetest"
)

// Run with the live command (live test ./...), which
// registers the page's template.
func Test[[.Name]](t *testing.T) {
	lv, err := live.New(live.Config{})
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	mux.Handle("/", lv.Page(func() any { return &[[.Name]]{} }))
	mux.Handle("/_live/", lv.Runtime())

	page := livetest.New(t, mux).Visit("/")
	page.Find("button").Click().AssertSee("Clicked 1 times")
	if n := livetest.State[*[[.Name]]](page).Count; n != 1 {
		t.Fatalf("Count is %d", n)
	}
}
`}}

var componentFiles = []genFile{{".go", `package [[.Package]]

import live "github.com/liveforge/laravel-go-liveview"

// [[.Name]] is a component: <[[.Name]] title="…">…</[[.Name]]>, after
// import [[.Name]] from "./[[.Snake]]" in the caller's setup script.
type [[.Name]] struct {
	live.Component
	Title    string ` + "`live:\",required\"`" + `
	Children live.Node
}
`}, {".html", `<section class="[[.Kebab]]">
  <h2>{{ Title }}</h2>
  {{ Children }}
</section>
`}, {"_test.go", `package [[.Package]]

import (
	"testing"

	live "github.com/liveforge/laravel-go-liveview"
	"github.com/liveforge/laravel-go-liveview/livetest"
)

// Run with the live command (live test ./...), which registers the
// component's template.
func Test[[.Name]](t *testing.T) {
	lv, err := live.New(live.Config{})
	if err != nil {
		t.Fatal(err)
	}
	livetest.Render(t, lv, &[[.Name]]{Title: "Hello"}).AssertSee("Hello")
}
`}}

var islandFiles = map[string]genFile{
	"vue": {".vue", `<script setup>
// <[[.Name]] :title="Title" /> after import [[.Name]] from "./[[.Kebab]].vue"
defineProps({ title: String })
</script>

<template>
  <div class="[[.Kebab]]">{{ title }}</div>
</template>
`},
	"react": {".jsx", `// <[[.Name]] :title="Title" /> after import [[.Name]] from "./[[.Kebab]].jsx"
export default function [[.Name]]({ title }) {
  return <div className="[[.Kebab]]">{title}</div>;
}
`},
	"svelte": {".svelte", `<!-- <[[.Name]] :title="Title" /> after import [[.Name]] from "./[[.Kebab]].svelte" -->
<script>
  export let title;
</script>

<div class="[[.Kebab]]">{title}</div>
`},
}
