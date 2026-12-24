package devtool

import (
	"fmt"
	"go/ast"
	"go/format"
	"go/parser"
	"go/token"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

// From v0.22.0 the library is one module: the Laravel adapter and
// liveotel are packages of it, no longer modules of their own, and
// liveui's components are its ui package. oneModule is that version.
const oneModule = "v0.22.0"

// The library's numbers started again at v0.1.1 after v0.30.2, which
// retracts those before. lastOld is the last of them; the new ones are
// v0.1.1 and up, below v0.2.0, until v1.0.0.
const lastOld = "v0.30.2"

func renumbered(v string) bool { return !semverLess(v, "v0.1.1-0") && semverLess(v, "v0.2.0-0") }

// libLess orders the library's versions by when they came: a renumbered
// one comes after the old ones, whatever its number.
func libLess(a, b string) bool {
	old := func(v string) bool { return !renumbered(v) && !semverLess(lastOld, v) }
	switch {
	case renumbered(a) && old(b):
		return false
	case old(a) && renumbered(b):
		return true
	}
	return semverLess(a, b)
}

// oldKitModule is liveui's module, folded into the library as ui.
const oldKitModule = "github.com/liveforge/liveui"

// foldedModules are the modules the library folded in: go.mod drops them,
// since a package found in two modules is an ambiguous import.
var foldedModules = []string{modPath + "/laravel", modPath + "/liveotel", oldKitModule}

// foldsInto reports whether moving to version brings the app onto the one
// module: latest, or v0.22.0 and later.
func foldsInto(version string) bool {
	return version == "latest" || !libLess(version, oneModule)
}

// needsFold reports whether the app still uses a module the library
// folded in: go.mod requires one, or the app imports liveui.
func needsFold(root string) bool {
	for _, m := range foldedModules {
		if required(root, m) != "" {
			return true
		}
	}
	return false
}

// foldModules moves the app onto the one module: go.mod drops the folded
// modules, Go imports of liveui's components become the ui package (an
// alias such as lu or lui goes, its uses becoming ui.X), templates import
// from "live/ui", stylesheets import laravel-go-liveview/ui/css and
// package.json loses liveui. go get then fetches the library alone.
func foldModules(root string, w io.Writer) error {
	fmt.Fprintln(w, "live: the library is one module from "+oneModule+": the laravel adapter, liveotel and liveui's components (now its ui package) are in it")
	n := 0
	err := filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			if name := d.Name(); p != root && (strings.HasPrefix(name, ".") || name == "node_modules" || name == "vendor" || name == "storage" || filepath.Dir(p) == filepath.Join(root, "public")) {
				return filepath.SkipDir
			}
			return nil
		}
		var out []byte
		var changed bool
		b, err := os.ReadFile(p)
		if err != nil {
			return nil
		}
		switch filepath.Ext(p) {
		case ".go":
			out, changed = foldGo(b)
		case ".html":
			out, changed = foldTemplate(b)
		case ".css", ".scss":
			out, changed = foldCSS(b)
		case ".md":
			s := strings.ReplaceAll(string(b), movedKit, uiPath)
			out, changed = []byte(s), s != string(b)
		default:
			return nil
		}
		if changed {
			n++
			return os.WriteFile(p, out, d.Type().Perm()|0o644)
		}
		return nil
	})
	if err != nil {
		return err
	}
	args := []string{"mod", "edit"}
	var dropped []string
	for _, m := range foldedModules {
		if required(root, m) != "" {
			args = append(args, "-droprequire="+m, "-dropreplace="+m)
			dropped = append(dropped, m)
		}
	}
	if len(dropped) > 0 {
		if _, err := quiet(root, nil, "go", args...); err != nil {
			return err
		}
	}
	if pkg, _ := os.ReadFile(filepath.Join(root, "package.json")); hasNPMDep(pkg, "liveui") {
		if err := step(root, nil, "npm", "uninstall", "liveui"); err != nil {
			return err
		}
	}
	fmt.Fprintf(w, "  ✓ %d file(s) rewritten", n)
	if len(dropped) > 0 {
		fmt.Fprintf(w, "; go.mod no longer requires %s", strings.Join(dropped, ", "))
	}
	fmt.Fprintln(w)
	return nil
}

// hasNPMDep reports whether package.json lists name as a dependency.
func hasNPMDep(pkg []byte, name string) bool {
	return regexp.MustCompile(`"` + regexp.QuoteMeta(name) + `"\s*:`).Match(pkg)
}

// foldGo moves a Go file's imports of liveui's components to ui. A blank
// one goes: livelaravel imports the kit. An import named otherwise (lu,
// lui) is renamed ui along with its uses, unless the file already has a
// ui of its own; then it keeps its name.
func foldGo(src []byte) ([]byte, bool) {
	s := string(src)
	if !strings.Contains(s, movedKit) && !strings.Contains(s, oldKitModule+"/") {
		return src, false
	}
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "", src, parser.ParseComments)
	if err != nil {
		return []byte(strings.ReplaceAll(s, `"`+movedKit+`"`, `"`+uiPath+`"`)), true
	}
	var edits []srcEdit
	for _, im := range f.Imports {
		if im.Path.Value != `"`+movedKit+`"` {
			continue
		}
		from, to := fset.Position(im.Pos()).Offset, fset.Position(im.End()).Offset
		alias := ""
		if im.Name != nil {
			alias = im.Name.Name
		}
		switch {
		case alias == "_":
			// livelaravel, in the app's Packages, brings the kit: the
			// blank import goes.
			edits = append(edits, dropImport(fset, f, src, im))
		case alias == "_" || alias == "." || alias == "ui":
			edits = append(edits, srcEdit{from, to, alias + ` "` + uiPath + `"`})
		case alias == "" || alias == "components":
			// Its uses are components.X.
			if declares(f, "ui") {
				edits = append(edits, srcEdit{from, to, `components "` + uiPath + `"`})
				break
			}
			edits = append(edits, srcEdit{from, to, `"` + uiPath + `"`})
			edits = append(edits, uses(fset, f, "components", "ui")...)
		default:
			if declares(f, "ui") {
				edits = append(edits, srcEdit{from, to, alias + ` "` + uiPath + `"`})
				break
			}
			edits = append(edits, srcEdit{from, to, `"` + uiPath + `"`})
			edits = append(edits, uses(fset, f, alias, "ui")...)
		}
	}
	if len(edits) == 0 {
		return src, false
	}
	sort.Slice(edits, func(i, j int) bool { return edits[i].at > edits[j].at })
	out := s
	for _, e := range edits {
		out = out[:e.at] + e.text + out[e.to:]
	}
	if b, err := format.Source([]byte(out)); err == nil {
		out = string(b)
	}
	return []byte(out), out != s
}

// dropImport is the edit taking im out of f: its line in an import block,
// or the whole import declaration when im is its only spec.
func dropImport(fset *token.FileSet, f *ast.File, src []byte, im *ast.ImportSpec) srcEdit {
	for _, d := range f.Decls {
		gd, ok := d.(*ast.GenDecl)
		if !ok || gd.Tok != token.IMPORT {
			continue
		}
		for _, sp := range gd.Specs {
			if sp != im {
				continue
			}
			from, to := fset.Position(im.Pos()).Offset, fset.Position(im.End()).Offset
			if !gd.Lparen.IsValid() || len(gd.Specs) == 1 {
				from, to = fset.Position(gd.Pos()).Offset, fset.Position(gd.End()).Offset
			}
			for from > 0 && (src[from-1] == ' ' || src[from-1] == '\t') {
				from--
			}
			if to < len(src) && src[to] == '\n' {
				to++
			}
			return srcEdit{from, to, ""}
		}
	}
	from, to := fset.Position(im.Pos()).Offset, fset.Position(im.End()).Offset
	return srcEdit{from, to, ""}
}

// srcEdit replaces a file's bytes [at, to) with text.
type srcEdit struct {
	at, to int
	text   string
}

// uses are the edits renaming the package name from to to in f: each
// from.X whose from is the import, not a local of that name.
func uses(fset *token.FileSet, f *ast.File, from, to string) []srcEdit {
	var out []srcEdit
	ast.Inspect(f, func(n ast.Node) bool {
		sel, ok := n.(*ast.SelectorExpr)
		if !ok {
			return true
		}
		if id, ok := sel.X.(*ast.Ident); ok && id.Name == from && id.Obj == nil {
			at := fset.Position(id.Pos()).Offset
			out = append(out, srcEdit{at, at + len(from), to})
		}
		return true
	})
	return out
}

// declares reports whether f has something named name of its own: an
// import, or a top-level or local declaration, which ui would clash with.
func declares(f *ast.File, name string) bool {
	for _, im := range f.Imports {
		if im.Name != nil && im.Name.Name == name || im.Name == nil && strings.HasSuffix(strings.Trim(im.Path.Value, `"`), "/"+name) && im.Path.Value != `"`+movedKit+`"` {
			return true
		}
	}
	found := false
	ast.Inspect(f, func(n ast.Node) bool {
		if id, ok := n.(*ast.Ident); ok && id.Name == name && id.Obj != nil {
			found = true
		}
		return !found
	})
	return found
}

var reLiveuiName = regexp.MustCompile(`\bLiveui([A-Z][\w$]*)`)

// foldTemplate moves a template's imports of liveui's components to
// "live/ui". A component imported with the kit's name before it
// (LiveuiDialog) is now LiveDialog, as the engine names it.
func foldTemplate(src []byte) ([]byte, bool) {
	s := string(src)
	if !strings.Contains(s, movedKit) {
		return src, false
	}
	out := strings.ReplaceAll(s, `"`+movedKit+`"`, `"live/ui"`)
	out = strings.ReplaceAll(out, `'`+movedKit+`'`, `'live/ui'`)
	out = reLiveuiName.ReplaceAllString(out, "Live$1")
	return []byte(out), out != s
}

var reCSSKit = regexp.MustCompile(`(["'])liveui/css(/theme\.css)?(["'])`)

// foldCSS moves a stylesheet's liveui imports to the library's npm
// package: liveui/css is laravel-go-liveview/ui/css.
func foldCSS(src []byte) ([]byte, bool) {
	out := reCSSKit.ReplaceAllString(string(src), "${1}laravel-go-liveview/ui/css${2}${3}")
	return []byte(out), out != string(src)
}
