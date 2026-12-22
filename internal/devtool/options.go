package devtool

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
)

// optionInfo is one value of a prop's option set: a type with a method
// Values() []T, as liveview checks it.
type optionInfo struct {
	Value string // as a template writes it
	Name  string // the constant, "" for a literal in Values
	Doc   string
}

// optionsIn reads the option sets of the Go package in dir: each type T
// with a method Values() []T returning a list, its values in order, with
// each constant's comment.
func optionsIn(dir string) map[string][]optionInfo {
	fset := token.NewFileSet()
	entries, _ := os.ReadDir(dir)
	type konst struct{ typ, value, doc string }
	consts := map[string]konst{}
	var lists []*ast.FuncDecl
	for _, e := range entries {
		n := e.Name()
		if e.IsDir() || !strings.HasSuffix(n, ".go") || strings.HasSuffix(n, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(fset, filepath.Join(dir, n), nil, parser.ParseComments|parser.SkipObjectResolution)
		if err != nil {
			continue
		}
		for _, d := range f.Decls {
			switch d := d.(type) {
			case *ast.GenDecl:
				if d.Tok != token.CONST {
					continue
				}
				typ, last := "", []ast.Expr(nil)
				for i, spec := range d.Specs {
					vs := spec.(*ast.ValueSpec)
					if vs.Type != nil {
						typ = ""
						if id, ok := vs.Type.(*ast.Ident); ok {
							typ = id.Name
						}
					} else if len(vs.Values) > 0 {
						typ = "" // a new untyped constant
					}
					if len(vs.Values) > 0 {
						last = vs.Values
					}
					doc := strings.TrimSpace(vs.Doc.Text())
					if doc == "" {
						doc = strings.TrimSpace(vs.Comment.Text())
					}
					for j, name := range vs.Names {
						if typ == "" || j >= len(last) {
							continue
						}
						if v, ok := constValue(last[j], i); ok {
							consts[name.Name] = konst{typ, v, doc}
						}
					}
				}
			case *ast.FuncDecl:
				if d.Name.Name == "Values" && d.Recv != nil && len(d.Recv.List) == 1 && d.Body != nil {
					lists = append(lists, d)
				}
			}
		}
	}
	out := map[string][]optionInfo{}
	for _, fn := range lists {
		recv, ok := fn.Recv.List[0].Type.(*ast.Ident)
		if !ok || len(fn.Body.List) != 1 {
			continue
		}
		ret, ok := fn.Body.List[0].(*ast.ReturnStmt)
		if !ok || len(ret.Results) != 1 {
			continue
		}
		lit, ok := ret.Results[0].(*ast.CompositeLit)
		if !ok {
			continue
		}
		if at, ok := lit.Type.(*ast.ArrayType); !ok || identName(at.Elt) != recv.Name {
			continue
		}
		var opts []optionInfo
		for _, el := range lit.Elts {
			switch el := el.(type) {
			case *ast.Ident:
				if k, ok := consts[el.Name]; ok && k.typ == recv.Name {
					opts = append(opts, optionInfo{Value: k.value, Name: el.Name, Doc: k.doc})
				}
			case *ast.BasicLit:
				if v, ok := constValue(el, 0); ok {
					opts = append(opts, optionInfo{Value: v})
				}
			}
		}
		if len(opts) > 0 {
			out[recv.Name] = opts
		}
	}
	return out
}

func identName(e ast.Expr) string {
	if id, ok := e.(*ast.Ident); ok {
		return id.Name
	}
	return ""
}

// constValue is a constant's value as text: a literal, or an integer
// made from iota (iota, iota + n, n + iota, iota - n).
func constValue(e ast.Expr, iota int) (string, bool) {
	switch e := e.(type) {
	case *ast.BasicLit:
		if e.Kind == token.STRING {
			s, err := strconv.Unquote(e.Value)
			return s, err == nil
		}
		if e.Kind == token.INT {
			return e.Value, true
		}
	case *ast.Ident:
		if e.Name == "iota" {
			return strconv.Itoa(iota), true
		}
	case *ast.ParenExpr:
		return constValue(e.X, iota)
	case *ast.BinaryExpr:
		x, ok1 := constValue(e.X, iota)
		y, ok2 := constValue(e.Y, iota)
		a, err1 := strconv.Atoi(x)
		b, err2 := strconv.Atoi(y)
		if !ok1 || !ok2 || err1 != nil || err2 != nil {
			return "", false
		}
		switch e.Op {
		case token.ADD:
			return strconv.Itoa(a + b), true
		case token.SUB:
			return strconv.Itoa(a - b), true
		case token.MUL:
			return strconv.Itoa(a * b), true
		}
	}
	return "", false
}

// withOptions sets each prop's options from its type's option set, read
// from the component's package: a type of its own package, or one it
// imports from the app's module or a kit.
func withOptions(comps map[string]*compInfo, pkgDir func(path string) string) {
	sets := map[string]map[string][]optionInfo{} // dir -> sets
	in := func(dir string) map[string][]optionInfo {
		if s, ok := sets[dir]; ok {
			return s
		}
		sets[dir] = optionsIn(dir)
		return sets[dir]
	}
	for _, c := range comps {
		for i, p := range c.Props {
			dir, typ := filepath.Dir(c.File), p.Type
			if pkg, name, ok := strings.Cut(p.Type, "."); ok {
				path := c.imports[pkg]
				if path == "" || pkgDir == nil {
					continue
				}
				if dir = pkgDir(path); dir == "" {
					continue
				}
				typ = name
			}
			c.Props[i].Options = in(dir)[typ]
		}
	}
}

// pkgDir is where the package path's files are, by go list, cached.
func (s *lsp) pkgDir(path string) string {
	if d, ok := s.dirs[path]; ok {
		return d
	}
	if s.dirs == nil {
		s.dirs = map[string]string{}
	}
	cmd := exec.Command("go", "list", "-find", "-f", "{{.Dir}}", path)
	cmd.Dir = s.root
	out, err := cmd.Output()
	d := ""
	if err == nil {
		d = strings.TrimSpace(string(out))
	}
	s.dirs[path] = d
	return d
}

// kitComponents are the components a template imports from Go packages
// (a kit, such as liveui), by the tag the import names them.
func (s *lsp) kitComponents(text string) map[string]*compInfo {
	out := map[string]*compInfo{}
	for _, im := range importsOf(text) {
		if !goPackage(im.spec) {
			continue
		}
		dir := s.pkgDir(im.spec)
		if dir == "" {
			continue
		}
		key := dir + "\x00" + im.name
		if c, ok := s.kits[key]; ok {
			if c != nil {
				out[kebab(im.name)] = c
			}
			continue
		}
		if s.kits == nil {
			s.kits = map[string]*compInfo{}
		}
		var found *compInfo
		entries, _ := os.ReadDir(dir)
		for _, e := range entries {
			n := e.Name()
			if !strings.HasSuffix(n, ".go") || strings.HasSuffix(n, "_test.go") {
				continue
			}
			for _, c := range fileComponents(filepath.Join(dir, n)) {
				if c.Name == im.name || strings.HasSuffix(im.name, c.Name) && strings.EqualFold(strings.TrimSuffix(im.name, c.Name), kitAlias(im.spec)) {
					found = c
				}
			}
		}
		if found != nil {
			cp := *found
			cp.Name, cp.Tag = im.name, kebab(im.name)
			cp.Props = append([]propInfo(nil), found.Props...)
			one := map[string]*compInfo{cp.Tag: &cp}
			withOptions(one, s.pkgDir)
			rowSlots(s.root, one) // its repeated slots and what it emits, as the app's own get in index
			componentEvents(one)
			found = &cp
		}
		s.kits[key] = found
		if found != nil {
			out[found.Tag] = found
		}
	}
	return out
}

// kitAlias is the short name a kit's components may be prefixed with in
// an import (KitDialog): the module's last element, live for liveview's.
func kitAlias(spec string) string {
	if spec == modPath || strings.HasPrefix(spec, modPath+"/") {
		return "live"
	}
	parts := strings.Split(spec, "/")
	if len(parts) >= 3 {
		return parts[2]
	}
	return parts[len(parts)-1]
}

// componentsFor are the components text can use (importedComponents), each
// with the props the component at its template's root takes too.
func (s *lsp) componentsFor(text string) map[string]*compInfo {
	return s.withPassed(s.importedComponents(text), text)
}

// importedComponents are the app's components and those text imports from
// kits. A tag the template imports from a kit is the kit's, as the
// compiler takes it, even when the app has a component of that name.
func (s *lsp) importedComponents(text string) map[string]*compInfo {
	comps := s.components()
	kits := s.kitComponents(text)
	// A name imported from a Go package is that package's, read or not:
	// never the app's component of the same name (#143).
	var fromKits []string
	for _, im := range importsOf(text) {
		if goPackage(im.spec) && kits[kebab(im.name)] == nil && comps[kebab(im.name)] != nil {
			fromKits = append(fromKits, kebab(im.name))
		}
	}
	if len(kits) == 0 && len(fromKits) == 0 {
		return comps
	}
	out := make(map[string]*compInfo, len(comps)+len(kits))
	for k, v := range comps {
		out[k] = v
	}
	for _, k := range fromKits {
		delete(out, k)
	}
	for k, v := range kits {
		out[k] = v
	}
	return out
}

// optionsDetail lists option values for a hover or message.
func optionValues(opts []optionInfo) []string {
	out := make([]string, len(opts))
	for i, o := range opts {
		out[i] = o.Value
	}
	return out
}

// orList joins names as "a, b or c".
func orList(names []string) string {
	switch len(names) {
	case 0:
		return "nothing"
	case 1:
		return names[0]
	}
	return strings.Join(names[:len(names)-1], ", ") + " or " + names[len(names)-1]
}

// article puts "a" or "an" before a type's name.
func article(name string) string {
	if name != "" && strings.ContainsRune("AEIOUaeiou", rune(name[0])) {
		return "an " + name
	}
	return "a " + name
}
