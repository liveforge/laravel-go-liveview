package devtool

import (
	"go/ast"
	"go/parser"
	"go/printer"
	"go/token"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
)

// helperUse is a Go package whose helpers a folder's templates import,
// registered in that folder's package: the import there links the
// helper package into the binary, and needs nothing written into it.
type helperUse struct {
	path  string            // its import path
	names map[string]string // the name templates read (Commas, Tone.Success) → the Go name (ToneSuccess)
}

var (
	setupBlock   = regexp.MustCompile(`(?s)<script\s+setup[^>]*>(.*?)</script>`)
	bracesImport = regexp.MustCompile(`(?m)(?:^|;)[ \t]*import\s*\{([^}]*)\}\s*from\s*["']([^"']+)["']`)
	wholeImport  = regexp.MustCompile(`(?m)(?:^|;)[ \t]*import\s+([a-z_][\w$]*)\s+from\s*["']([^"']+)["']`)
)

// helperUses reads dir's templates for imports of Go helpers.
func helperUses(root, modPath, dir, pkgPath string) []helperUse {
	files, _ := filepath.Glob(filepath.Join(dir, "*.html"))
	byPath := map[string]*helperUse{}
	add := func(spec, file string, names []string) {
		path, pdir := helperTarget(root, modPath, file, spec)
		if path == "" {
			return
		}
		exported := packageHelpers(pdir)
		if len(exported) == 0 {
			return
		}
		u := byPath[path]
		if u == nil {
			u = &helperUse{path: path, names: map[string]string{}}
			byPath[path] = u
		}
		for name, goName := range exported {
			if names == nil || wanted(names, name) {
				u.names[name] = goName
			}
		}
	}
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			continue
		}
		for _, m := range setupBlock.FindAllStringSubmatch(string(b), -1) {
			for _, im := range bracesImport.FindAllStringSubmatch(m[1], -1) {
				var names []string
				for _, n := range strings.Split(im[1], ",") {
					if n = strings.TrimSpace(n); n != "" {
						names = append(names, n)
					}
				}
				add(im[2], f, names)
			}
			for _, im := range wholeImport.FindAllStringSubmatch(m[1], -1) {
				add(im[2], f, nil)
			}
		}
	}
	var out []helperUse
	for _, u := range byPath {
		if len(u.names) > 0 {
			out = append(out, *u)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].path < out[j].path })
	return out
}

// wanted says name (Commas, Tone.Success) is one of names, or under one.
func wanted(names []string, name string) bool {
	for _, n := range names {
		if n == name || strings.HasPrefix(name, n+".") {
			return true
		}
	}
	return false
}

// helperTarget is the Go package spec names from the template at file:
// its import path and folder, or "" when it names none.
func helperTarget(root, modPath, file, spec string) (string, string) {
	spec = goSpec(spec)
	var dir string
	switch {
	case strings.HasPrefix(spec, "@/"):
		dir = atTarget(root, file, spec[2:])
	case strings.HasPrefix(spec, "./"), strings.HasPrefix(spec, "../"):
		dir = filepath.Join(filepath.Dir(file), filepath.FromSlash(spec))
	case strings.Count(spec, "/") >= 2 && !strings.HasPrefix(spec, "/"):
		return spec, goPackageDir(root, spec)
	default:
		return "", ""
	}
	rel, err := filepath.Rel(root, dir)
	if err != nil || strings.HasPrefix(rel, "..") || !isDir(dir) {
		return "", ""
	}
	if rel == "." {
		return modPath, dir
	}
	return modPath + "/" + filepath.ToSlash(rel), dir
}

var goDirs sync.Map // import path → its folder, "" when go list can't find it

func goPackageDir(root, path string) string {
	if d, ok := goDirs.Load(path); ok {
		return d.(string)
	}
	cmd := exec.Command("go", "list", "-find", "-f", "{{.Dir}}", path)
	cmd.Dir = root
	out, err := cmd.Output()
	dir := ""
	if err == nil {
		dir = strings.TrimSpace(string(out))
	}
	goDirs.Store(path, dir)
	return dir
}

// helperInfo is one of a package's helpers, for the editor.
type helperInfo struct {
	goName string // ToneSuccess for Tone.Success
	sig    string // func(n int) string, or the constant's or variable's type
	doc    string
	file   string
	line   int // 0-based
	value  bool
}

// packageHelpers are a package's helpers, by the name a template reads →
// the Go name.
func packageHelpers(dir string) map[string]string {
	out := map[string]string{}
	for n, h := range packageHelperInfo(dir) {
		out[n] = h.goName
	}
	return out
}

// packageHelperInfo are a package's helpers: its exported functions a
// template can call (not generic, returning a value or a value and an
// error), constants and variables, by the name a template reads. A
// constant of a type whose name starts it (ToneSuccess Tone) is also
// Tone.Success.
func packageHelperInfo(dir string) map[string]helperInfo {
	if dir == "" {
		return nil
	}
	fset := token.NewFileSet()
	files, _ := filepath.Glob(filepath.Join(dir, "*.go"))
	out := map[string]helperInfo{}
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") || strings.HasPrefix(filepath.Base(f), "zz_live_register") {
			continue
		}
		file, err := parser.ParseFile(fset, f, nil, parser.SkipObjectResolution|parser.ParseComments)
		if err != nil || !buildable(file) {
			continue
		}
		at := func(n ast.Node) int { return fset.Position(n.Pos()).Line - 1 }
		for _, d := range file.Decls {
			switch d := d.(type) {
			case *ast.FuncDecl:
				if d.Recv != nil || !d.Name.IsExported() || d.Type.TypeParams != nil || !oneResult(d.Type.Results) {
					continue
				}
				sig := "func" + strings.TrimPrefix(nodeString(fset, d.Type), "func")
				out[d.Name.Name] = helperInfo{goName: d.Name.Name, sig: sig, doc: d.Doc.Text(), file: f, line: at(d.Name)}
			case *ast.GenDecl:
				if d.Tok != token.CONST && d.Tok != token.VAR {
					continue
				}
				var typ string // an iota block's type carries down
				for _, sp := range d.Specs {
					vs := sp.(*ast.ValueSpec)
					if id, ok := vs.Type.(*ast.Ident); ok {
						typ = id.Name
					} else if vs.Type != nil || len(vs.Values) > 0 && d.Tok == token.CONST {
						typ = ""
					}
					doc := vs.Doc.Text()
					if doc == "" {
						doc = vs.Comment.Text()
					}
					if doc == "" && len(d.Specs) == 1 {
						doc = d.Doc.Text()
					}
					for _, n := range vs.Names {
						if !n.IsExported() {
							continue
						}
						if d.Tok == token.CONST && vs.Type == nil && len(vs.Values) > 0 && untypedNumber(vs.Values) {
							continue // an untyped number may not fit an int: give it a type to import it
						}
						sig := typ
						if vs.Type != nil {
							sig = nodeString(fset, vs.Type)
						}
						h := helperInfo{goName: n.Name, sig: strings.TrimSpace(d.Tok.String() + " " + n.Name + " " + sig), doc: doc, file: f, line: at(n), value: true}
						out[n.Name] = h
						if d.Tok == token.CONST && typ != "" && len(n.Name) > len(typ) && strings.HasPrefix(n.Name, typ) && ast.IsExported(n.Name[len(typ):]) {
							out[typ+"."+n.Name[len(typ):]] = h
						}
					}
				}
			}
		}
	}
	return out
}

func nodeString(fset *token.FileSet, n ast.Node) string {
	var b strings.Builder
	printer.Fprint(&b, fset, n)
	return b.String()
}

func oneResult(r *ast.FieldList) bool {
	if r == nil {
		return false
	}
	n := 0
	for _, f := range r.List {
		n += max(1, len(f.Names))
	}
	if n == 1 {
		return true
	}
	last := r.List[len(r.List)-1].Type
	id, ok := last.(*ast.Ident)
	return n == 2 && ok && id.Name == "error"
}

func untypedNumber(vals []ast.Expr) bool {
	for _, v := range vals {
		if lit, ok := v.(*ast.BasicLit); ok && (lit.Kind == token.INT || lit.Kind == token.FLOAT) {
			continue
		}
		return false
	}
	return true
}

// buildable leaves out a file with a build constraint, which may not
// build here.
func buildable(f *ast.File) bool {
	for _, c := range f.Comments {
		if c.Pos() > f.Package {
			break
		}
		for _, l := range c.List {
			if strings.HasPrefix(l.Text, "//go:build") {
				return false
			}
		}
	}
	return true
}
