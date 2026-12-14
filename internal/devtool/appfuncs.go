package devtool

import (
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

// appFunc is a template function the app registers itself, as
// PureFuncs: template.FuncMap{"icon": components.Icon}.
type appFunc struct {
	name      string
	signature string   // as the template calls it: icon(name string, class string) template.HTML
	params    []string // after a context the engine passes
	doc       string
	file      string
	line, col int
}

// funcMapFields are the engine's fields that take template functions.
var funcMapFields = map[string]bool{"Funcs": true, "PureFuncs": true, "ContextFuncs": true}

// appFuncs reads the module's template function registrations and the
// functions they name.
func appFuncs(root string) []appFunc {
	module := modulePath(root)
	type decl struct {
		params    []string
		ctx       bool
		result    string
		doc       string
		file      string
		line, col int
	}
	decls := map[string]decl{}  // import path.Name
	refs := map[string]string{} // template name -> import path.Name
	filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			n := d.Name()
			if p != root && (strings.HasPrefix(n, ".") || strings.HasPrefix(n, "_") || n == "vendor" || n == "testdata" || n == "node_modules") {
				return filepath.SkipDir
			}
			if p != root {
				if _, err := os.Stat(filepath.Join(p, "go.mod")); err == nil {
					return filepath.SkipDir
				}
			}
			return nil
		}
		if !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_test.go") {
			return nil
		}
		fset := token.NewFileSet()
		f, _ := parser.ParseFile(fset, p, nil, parser.ParseComments|parser.SkipObjectResolution)
		if f == nil {
			return nil
		}
		pkg := packagePath(module, root, filepath.Dir(p))
		imports := map[string]string{}
		for _, im := range f.Imports {
			v, _ := strconv.Unquote(im.Path.Value)
			alias := path.Base(v)
			if im.Name != nil {
				alias = im.Name.Name
			}
			imports[alias] = v
		}
		for _, dl := range f.Decls {
			fd, ok := dl.(*ast.FuncDecl)
			if !ok || fd.Recv != nil || !fd.Name.IsExported() && fd.Name.Name == "" {
				continue
			}
			var params []string
			ctx := false
			for i, fl := range fd.Type.Params.List {
				typ := types.ExprString(fl.Type)
				if i == 0 && strings.HasSuffix(typ, "context.Context") {
					ctx = true
					continue
				}
				if len(fl.Names) == 0 {
					params = append(params, typ)
				}
				for _, n := range fl.Names {
					params = append(params, n.Name+" "+typ)
				}
			}
			var results []string
			if fd.Type.Results != nil {
				for _, fl := range fd.Type.Results.List {
					n := len(fl.Names)
					if n == 0 {
						n = 1
					}
					for range n {
						results = append(results, types.ExprString(fl.Type))
					}
				}
			}
			result := strings.Join(results, ", ")
			if len(results) > 1 {
				result = "(" + result + ")"
			}
			pos := fset.Position(fd.Name.Pos())
			decls[pkg+"."+fd.Name.Name] = decl{params, ctx, result, strings.TrimSpace(fd.Doc.Text()), p, pos.Line, pos.Column}
		}
		target := func(e ast.Expr) string {
			switch v := e.(type) {
			case *ast.Ident:
				return pkg + "." + v.Name
			case *ast.SelectorExpr:
				if x, ok := v.X.(*ast.Ident); ok && imports[x.Name] != "" {
					return imports[x.Name] + "." + v.Sel.Name
				}
			}
			return ""
		}
		read := func(cl *ast.CompositeLit) {
			for _, el := range cl.Elts {
				kv, ok := el.(*ast.KeyValueExpr)
				if !ok {
					continue
				}
				k, ok := kv.Key.(*ast.BasicLit)
				if !ok || k.Kind != token.STRING {
					continue
				}
				name, _ := strconv.Unquote(k.Value)
				if t := target(kv.Value); t != "" && name != "" {
					refs[name] = t
				}
			}
		}
		ast.Inspect(f, func(n ast.Node) bool {
			switch v := n.(type) {
			case *ast.CompositeLit:
				if sel, ok := v.Type.(*ast.SelectorExpr); ok && sel.Sel.Name == "FuncMap" {
					read(v)
				}
			case *ast.KeyValueExpr:
				if k, ok := v.Key.(*ast.Ident); ok && funcMapFields[k.Name] {
					if cl, ok := v.Value.(*ast.CompositeLit); ok {
						read(cl)
					}
				}
			}
			return true
		})
		return nil
	})
	var out []appFunc
	for name, ref := range refs {
		d, ok := decls[ref]
		if !ok {
			continue
		}
		sig := name + "(" + strings.Join(d.params, ", ") + ")"
		if d.result != "" {
			sig += " " + d.result
		}
		doc := d.doc
		if d.ctx {
			doc = strings.TrimSpace(doc + "\n\nThe engine passes its context.Context first.")
		}
		out = append(out, appFunc{name, sig, d.params, doc, d.file, d.line, d.col})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].name < out[j].name })
	return out
}

// appFunc is the app's template function called name, if any.
func (s *lsp) appFunc(name string) *appFunc {
	for i := range s.funcs {
		if s.funcs[i].name == name {
			return &s.funcs[i]
		}
	}
	return nil
}

// appFuncAt is the app's function named under the cursor in an action.
func (s *lsp) appFuncAt(text string, off int) (*appFunc, int, int) {
	if _, ok := actionAround(text, off); !ok {
		return nil, 0, 0
	}
	at, to := off, off
	for at > 0 && isIdentByte(text[at-1]) {
		at--
	}
	for to < len(text) && isIdentByte(text[to]) {
		to++
	}
	if at == to || at > 0 && (text[at-1] == '.' || text[at-1] == '$') {
		return nil, 0, 0
	}
	if f := s.appFunc(text[at:to]); f != nil {
		return f, at, to
	}
	return nil, 0, 0
}

// funcSignature is signature help for the app's function f at arg.
func funcSignature(f *appFunc, arg int) any {
	params := []map[string]any{}
	for _, p := range f.params {
		params = append(params, map[string]any{"label": p})
	}
	return map[string]any{
		"signatures":      []map[string]any{{"label": f.signature, "documentation": f.doc, "parameters": params}},
		"activeSignature": 0, "activeParameter": arg,
	}
}
