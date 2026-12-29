package devtool

import (
	"fmt"
	"go/ast"
	"go/format"
	"go/parser"
	"go/token"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime/debug"
	"strconv"
	"strings"
)

// install sets liveview up in a go.laravel.com app, or finishes a setup
// left part done: the Go modules, the package in bootstrap/app.go, a
// layout that loads the live entry, live:init's frontend setup, npm
// install and the live command. It looks first: a step already done is
// left alone, and an app with nothing left to do is said to be installed.
//
//	live install [--dry-run] [--version v0.1.1]
func install(root string, args []string, w io.Writer) error {
	dry, version := false, ""
	for i := 0; i < len(args); i++ {
		switch a := args[i]; {
		case a == "--dry-run" || a == "-n":
			dry = true
		case a == "--version" && i+1 < len(args):
			version = args[i+1]
			i++
		case strings.HasPrefix(a, "--version="):
			version = strings.TrimPrefix(a, "--version=")
		default:
			return fmt.Errorf("live install: unknown argument %s (usage: live install [--dry-run] [--version v0.1.1])", a)
		}
	}
	version = strings.TrimPrefix(version, "@")

	have := requiredVersions(root)
	needGet := have.lib == ""
	switch {
	case have.lib != "" && version != "" && version != have.lib:
		return fmt.Errorf("live install: the app has %s %s already; move it with laravel live:upgrade %s", modPath, have.lib, version)
	case have.lib != "":
		version = have.lib
	case version == "":
		if version = ownVersion(); version == "" {
			version = "latest"
		}
	}

	if dry {
		fmt.Fprintln(w, "live install --dry-run: nothing is written")
	} else {
		fmt.Fprintln(w, "live install")
	}
	if needGet {
		mods := []string{modPath + "@" + version} // one module, the adapter and ui kit in it
		if dry {
			fmt.Fprintf(w, "  → go get %s\n", strings.Join(mods, " "))
		} else {
			if err := step(root, directEnv(), "go", append([]string{"get"}, mods...)...); err != nil {
				return err
			}
			if have = requiredVersions(root); have.lib == "" {
				return fmt.Errorf("live install: go get didn't add %s to go.mod", modPath)
			}
			version = have.lib
		}
	} else {
		fmt.Fprintf(w, "  ✓ go.mod requires %s %s\n", modPath, version)
	}

	s := &setup{root: root, module: modulePath(root), version: version, e: newEdits(root, dry), w: w}
	if err := s.run(); err != nil {
		return err
	}

	cli := cliVersion()
	cliOK := cli == version
	npmOK := exists(filepath.Join(root, "node_modules", "laravel-go-liveview")) && (npmSpecOf(root) != npmSpec || npmLinked(root))
	if !needGet && !s.e.changed() && s.todo == 0 && cliOK && npmOK {
		fmt.Fprintf(w, "live install: liveview %s is already installed; nothing to change. live doctor checks it.\n", version)
		return nil
	}
	s.e.show(w)
	if dry {
		if !cliOK {
			fmt.Fprintf(w, "\n  → go install %s/cmd/live@%s\n", modPath, version)
		}
		if s.pkgChanged || !npmOK {
			fmt.Fprintln(w, "  → npm install")
		}
		fmt.Fprintln(w, "live install --dry-run: run live install to make these changes.")
		return nil
	}
	if s.pkgChanged || !npmOK {
		if err := step(root, nil, "npm", "install"); err != nil {
			return err
		}
	}
	if !cliOK {
		if err := step(root, directEnv(), "go", "install", modPath+"/cmd/live@"+version); err != nil {
			return err
		}
	}
	if err := step(root, nil, "go", "build", "./..."); err != nil {
		return err
	}
	if s.todo > 0 {
		fmt.Fprintf(w, "live install: done, with %d step(s) above (→) to finish by hand. Then start the app with laravel live:dev.\n", s.todo)
		return nil
	}
	fmt.Fprintf(w, "live install: liveview %s is installed. Start the app with laravel live:dev.\n", version)
	return nil
}

// setup is one run of the steps that edit files: install's, and doctor's
// in a dry run.
type setup struct {
	root, module, version string
	e                     *edits
	w                     io.Writer
	todo                  int
	pkgChanged            bool
}

func (s *setup) done(format string, args ...any) { s.e.report(s.w, true, format, args...) }
func (s *setup) have(format string, args ...any) { s.e.report(s.w, false, format, args...) }
func (s *setup) left(format string, args ...any) {
	s.todo++
	fmt.Fprintf(s.w, "  → "+format+"\n", args...)
}

func (s *setup) run() error {
	entry := liveEntry(s.root)
	layoutPkg, err := s.layout(entry)
	if err != nil {
		return err
	}
	if err := s.register(layoutPkg); err != nil {
		return err
	}
	if err := s.styles(); err != nil {
		return err
	}
	pkgChanged, todo, err := initSteps(s.e, s.root, s.w, false)
	s.pkgChanged, s.todo = pkgChanged, s.todo+todo
	return err
}

// styles adds the ui kit's styles to resources/css/app.css, with its
// default colours when the app has none of its own. An app whose styles
// are elsewhere, or that has the kit's already, is left alone.
func (s *setup) styles() error {
	p := filepath.Join(s.root, "resources", "css", "app.css")
	b, err := s.e.read(p)
	if err != nil || s.e.check {
		return nil
	}
	src := string(b)
	if strings.Contains(src, "laravel-go-liveview/ui/css") {
		s.have("resources/css/app.css has the ui kit's styles")
		return nil
	}
	m := tailwindImport.FindStringIndex(src)
	if m == nil {
		return nil // no Tailwind, which they need
	}
	add := ""
	if !strings.Contains(src, "--color-primary") {
		add = "\n@import 'laravel-go-liveview/ui/css/theme.css';"
	}
	add += "\n@import 'laravel-go-liveview/ui/css';"
	if err := s.e.write(p, []byte(src[:m[1]]+add+src[m[1]:])); err != nil {
		return err
	}
	s.done("resources/css/app.css: the ui kit's styles")
	return nil
}

var tailwindImport = regexp.MustCompile(`(?m)^@import\s+['"]tailwindcss['"][^;]*;`)

// liveEntry is the live pages' script entry.
func liveEntry(root string) string {
	if exists(filepath.Join(root, "tsconfig.json")) {
		return "resources/js/live.ts"
	}
	return "resources/js/live.js"
}

// register lists the package in bootstrap/app.go, and imports a layout
// package install created so it registers.
func (s *setup) register(layoutPkg string) error {
	registered := anyFileContains(s.root, ".go", "livelaravel.New(")
	if registered && layoutPkg == "" {
		s.have("livelaravel is registered")
		return nil
	}
	p := filepath.Join(s.root, "bootstrap", "app.go")
	src, err := s.e.read(p)
	if err != nil {
		s.left("register the package in your laravel.Options: livelaravel.New(livelaravel.Config{Templates: resources.Views, Vite: true})")
		return nil
	}
	views := regexp.MustCompile(`(?m)^var Views\b`).Match(readOr(filepath.Join(s.root, "resources", "resources.go")))
	out, why := addPackage(src, s.module, views, !registered, layoutPkg)
	if why != "" {
		s.left("%s", why)
		return nil
	}
	if err := s.e.write(p, out); err != nil {
		return err
	}
	if !registered {
		s.done("bootstrap/app.go: livelaravel.New in Packages")
	}
	if layoutPkg != "" {
		s.done("bootstrap/app.go: imports %s, so its layout registers", layoutPkg)
	}
	return nil
}

// layout makes sure a live layout loads entry: one install creates when
// the app has none (its package is returned, to import), or the app's one
// layout given the entry. Several layouts are left to the developer.
func (s *setup) layout(entry string) (string, error) {
	layouts := layoutFiles(s.root)
	for _, l := range layouts {
		if b, err := s.e.read(l); err == nil && strings.Contains(string(b), entry) {
			s.have("a layout loads %s", entry)
			return "", nil
		}
	}
	switch len(layouts) {
	case 0:
		dir := filepath.Join(s.root, "handlers", "layouts")
		css := ""
		if exists(filepath.Join(s.root, "resources", "css", "app.css")) {
			css = `"resources/css/app.css", `
		}
		goSrc := "package layouts\n\nimport live \"" + modPath + "\"\n\n" +
			"// AppLayout is the document the live pages render in: the only layout,\n" +
			"// so every page uses it. The page is its Children.\n" +
			"type AppLayout struct {\n\tlive.Layout\n\tTitle    string\n\tChildren live.Node\n}\n"
		html := "<script setup>\n  import { Toaster } from \"live/ui\"\n</script>\n<!doctype html>\n<html lang=\"en\">\n<head>\n" +
			"  <meta charset=\"utf-8\">\n  <meta name=\"viewport\" content=\"width=device-width, initial-scale=1\">\n" +
			"  <title>{{ Title != \"\" ? Title : config.App.Name }}</title>\n" +
			"  {{ vite(" + css + "\"" + entry + "\") }}\n</head>\n<body>\n  {{ Children }}\n  <Toaster :flash='session(\"status\")' />\n</body>\n</html>\n"
		if err := s.e.write(filepath.Join(dir, "app_layout.go"), []byte(goSrc)); err != nil {
			return "", err
		}
		if err := s.e.write(filepath.Join(dir, "app_layout.html"), []byte(html)); err != nil {
			return "", err
		}
		s.done("handlers/layouts/app_layout.go and .html: a layout that loads %s", entry)
		return s.module + "/handlers/layouts", nil
	case 1:
		b, err := s.e.read(layouts[0])
		if err != nil {
			return "", err
		}
		rel, _ := filepath.Rel(s.root, layouts[0])
		out, ok := addEntry(string(b), entry)
		if !ok {
			s.left("load the entry in %s's <head>: {{ vite(\"%s\") }}", rel, entry)
			return "", nil
		}
		if err := s.e.write(layouts[0], []byte(out)); err != nil {
			return "", err
		}
		s.done("%s loads %s", rel, entry)
		return "", nil
	default:
		var rels []string
		for _, l := range layouts {
			rel, _ := filepath.Rel(s.root, l)
			rels = append(rels, rel)
		}
		s.left("load %s in the <head> of the layouts that live pages use (%s)", entry, strings.Join(rels, ", "))
		return "", nil
	}
}

var (
	layoutField = regexp.MustCompile(`(?m)^\s*live\.Layout\s*$`)
	viteCall    = regexp.MustCompile(`\{\{-?\s*vite(\(|\s)`)
)

// layoutFiles are the templates of the app's live layouts: the .html
// beside a live.Layout or an ordinary component owning a document.
func layoutFiles(root string) []string {
	var out []string
	filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			if n := d.Name(); p != root && (strings.HasPrefix(n, ".") || n == "node_modules" || n == "vendor" || n == "storage" || n == "public") {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_test.go") {
			return nil
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return nil
		}
		if !layoutField.Match(b) {
			for _, c := range fileComponents(p) {
				if c.base != "" {
					continue
				}
				indexDocument(c)
				if c.Document {
					out = append(out, documentPath(c))
				}
			}
			return nil
		}
		if html := strings.TrimSuffix(p, ".go") + ".html"; exists(html) {
			out = append(out, html)
		}
		return nil
	})
	return out
}

// addEntry adds entry to a layout's vite call, or a call of its own
// before </head>.
func addEntry(src, entry string) (string, bool) {
	if loc := viteCall.FindStringIndex(src); loc != nil {
		end := strings.Index(src[loc[0]:], "}}")
		if end < 0 {
			return src, false
		}
		end += loc[0]
		body := src[loc[0]:end]
		trim := strings.TrimRight(body, " -")
		pad := body[len(trim):]
		if strings.HasSuffix(trim, ")") { // Go syntax: vite("a", "b")
			return src[:loc[0]] + strings.TrimSuffix(trim, ")") + `, "` + entry + `")` + pad + src[end:], true
		}
		return src[:loc[0]] + trim + ` "` + entry + `"` + pad + src[end:], true
	}
	i := strings.Index(strings.ToLower(src), "</head>")
	if i < 0 {
		return src, false
	}
	indent := lineIndent(src, i)
	return src[:i] + "  {{ vite(\"" + entry + "\") }}\n" + indent + src[i:], true
}

// addPackage lists livelaravel.New in bootstrap/app.go's
// laravel.Options Packages (pkg), and imports layoutPkg blank. It edits
// the source where the parser places things and gofmt's the result, so
// the file keeps its comments; why says what to do by hand when it can't.
//
// views says the app's resources package declares Views, the templates
// the framework's views use, which livelaravel reads too.
func addPackage(src []byte, module string, views, pkg bool, layoutPkg string) (out []byte, why string) {
	const by = "register the package in bootstrap/app.go's laravel.Options: Packages: []laravel.Package{livelaravel.New(livelaravel.Config{Templates: resources.Views, Vite: true})}"
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "app.go", src, parser.ParseComments)
	if err != nil {
		return nil, by
	}
	laravelName := ""
	imported := map[string]string{} // path → name in the file
	for _, im := range f.Imports {
		p, _ := strconv.Unquote(im.Path.Value)
		name := p[strings.LastIndex(p, "/")+1:]
		if im.Name != nil {
			name = im.Name.Name
		}
		imported[p] = name
		if p == "go.laravel.com" {
			laravelName = name
		}
	}
	if laravelName == "" {
		laravelName = "laravel"
	}

	type insert struct {
		at   int
		text string
	}
	var ins []insert
	var imports []string
	if pkg {
		resources, hasViews := module+"/resources", false
		if name, ok := imported[resources]; ok {
			resources, hasViews = name, true
		} else if hasViews = views; hasViews {
			imports = append(imports, `"`+module+`/resources"`)
			resources = "resources"
		}
		cfg := "livelaravel.Config{Vite: true}"
		if hasViews {
			cfg = "livelaravel.Config{Templates: " + resources + ".Views, Vite: true}"
		}
		call := "livelaravel.New(" + cfg + ")"
		var opts *ast.CompositeLit
		ast.Inspect(f, func(n ast.Node) bool {
			if cl, ok := n.(*ast.CompositeLit); ok && opts == nil {
				if sel, ok := cl.Type.(*ast.SelectorExpr); ok && sel.Sel.Name == "Options" {
					if x, ok := sel.X.(*ast.Ident); ok && x.Name == laravelName {
						opts = cl
						return false
					}
				}
			}
			return true
		})
		if opts == nil {
			return nil, by
		}
		var list *ast.CompositeLit
		for _, el := range opts.Elts {
			if kv, ok := el.(*ast.KeyValueExpr); ok {
				if k, ok := kv.Key.(*ast.Ident); ok && k.Name == "Packages" {
					if cl, ok := kv.Value.(*ast.CompositeLit); ok {
						list = cl
					} else {
						return nil, by
					}
				}
			}
		}
		switch {
		case list != nil && len(list.Elts) > 0:
			ins = append(ins, insert{fset.Position(list.Elts[len(list.Elts)-1].End()).Offset, ", " + call})
		case list != nil:
			ins = append(ins, insert{fset.Position(list.Rbrace).Offset, call})
		default:
			ins = append(ins, insert{fset.Position(opts.Lbrace).Offset + 1, "\nPackages: []" + laravelName + ".Package{" + call + "},"})
		}
		if _, ok := imported[modPath+"/laravel"]; !ok {
			imports = append(imports, `livelaravel "`+modPath+`/laravel"`)
		} else if imported[modPath+"/laravel"] != "livelaravel" {
			return nil, by
		}
	}
	if layoutPkg != "" {
		if _, ok := imported[layoutPkg]; !ok {
			imports = append(imports, `_ "`+layoutPkg+`"`)
		}
	}
	if len(imports) > 0 {
		var decl *ast.GenDecl
		for _, d := range f.Decls {
			if g, ok := d.(*ast.GenDecl); ok && g.Tok == token.IMPORT {
				decl = g
				break
			}
		}
		switch {
		case decl != nil && decl.Rparen.IsValid():
			ins = append(ins, insert{fset.Position(decl.Rparen).Offset, "\n" + strings.Join(imports, "\n") + "\n"})
		case decl != nil:
			ins = append(ins, insert{fset.Position(decl.End()).Offset, "\nimport (\n" + strings.Join(imports, "\n") + "\n)\n"})
		default:
			ins = append(ins, insert{fset.Position(f.Name.End()).Offset, "\n\nimport (\n" + strings.Join(imports, "\n") + "\n)\n"})
		}
	}
	// Later offsets first, so the earlier ones stay where they were.
	for i := 0; i < len(ins); i++ {
		for j := i + 1; j < len(ins); j++ {
			if ins[j].at > ins[i].at {
				ins[i], ins[j] = ins[j], ins[i]
			}
		}
	}
	b := append([]byte(nil), src...)
	for _, in := range ins {
		b = append(b[:in.at], append([]byte(in.text), b[in.at:]...)...)
	}
	out, err = format.Source(b)
	if err != nil {
		return nil, by
	}
	return out, ""
}

func readOr(p string) []byte { b, _ := os.ReadFile(p); return b }

// versions are the library's module versions in go.mod: the library's,
// and the laravel module's before v0.22.0 folded it in.
type versions struct{ lib, laravel string }

func requiredVersions(root string) versions {
	b, _ := os.ReadFile(filepath.Join(root, "go.mod"))
	var v versions
	for _, l := range strings.Split(string(b), "\n") {
		f := strings.Fields(strings.TrimPrefix(strings.TrimSpace(l), "require "))
		if len(f) < 2 {
			continue
		}
		switch f[0] {
		case modPath:
			v.lib = f[1]
		case modPath + "/laravel":
			v.laravel = f[1]
		}
	}
	return v
}

// ownVersion is this live command's version, as go install or go run
// pkg@version built it; "" for a build from a checkout.
func ownVersion() string {
	// A build from a checkout is (devel), or a +dirty pseudo-version:
	// nothing go get can fetch.
	if bi, ok := debug.ReadBuildInfo(); ok && bi.Main.Path == modPath && bi.Main.Version != "(devel)" && !strings.Contains(bi.Main.Version, "+") {
		return bi.Main.Version
	}
	return ""
}

// cliVersion is the version of the live command on PATH, read from the
// binary's build information (go version -m), so any version of it
// answers; "" when there is none.
var cliVersion = func() string {
	p, err := exec.LookPath("live")
	if err != nil {
		return ""
	}
	out, err := exec.Command("go", "version", "-m", p).Output()
	if err != nil {
		return ""
	}
	return binaryVersion(string(out))
}

// binaryVersion is the library's version in go version -m's output.
func binaryVersion(out string) string {
	for _, l := range strings.Split(out, "\n") {
		f := strings.Fields(l)
		if len(f) >= 3 && (f[0] == "mod" || f[0] == "path") && f[1] == modPath {
			if f[0] == "mod" {
				return f[2]
			}
		}
	}
	return ""
}
