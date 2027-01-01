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
	"reflect"
	"slices"
	"sort"
	"strconv"
	"strings"
)

// typeInfo is a struct type of the module and its methods, for the
// handlers a template's events name.
type typeInfo struct {
	Name      string
	File      string
	Line, Col int
	Methods   map[string]*methodInfo
	Template  string // what its Template() method returns, if a literal
	Fields    map[string]*fieldInfo
	Embeds    []string // embedded types, as written
	// EmbedKeys are the embedded types as typesIndex keys them: a type of
	// the module's own packages qualified with its import path.
	EmbedKeys  []string
	TypeParams []string // a generic type's parameters: T of Page[T any]
}

type fieldInfo struct {
	Name, Type string
	// Key is Type with the module's own types qualified by their import
	// path (crud.Table is app/handlers/crud.Table), for following a chain
	// into another package; a type parameter stays bare.
	Key       string
	Tag       string // its json tag, as written: "points,omitempty"
	Client    bool   // tagged live:"client", for the browser to write
	File      string
	Line, Col int
	Doc       string
}

type methodInfo struct {
	Name      string
	File      string
	Line, Col int
	Doc       string
	Params    []string // after the context or the request
	Signature string
	Handler   bool // can answer an event: returns nothing, an error or a *web.Response
	HasCtx    bool // takes a context.Context first, or a handler's *web.Request
	HasReq    bool // a handler that takes a *web.Request first
	Deferred  bool // takes only a context.Context or a *web.Request, returns a value and an error: read as a field
}

// reserved methods are lifecycle hooks, not events.
var reserved = map[string]bool{"Mount": true, "Update": true, "Init": true, "Template": true, "Title": true, "Connected": true, "HandleParams": true, "Recover": true}

// typesIndex reads the module's struct types and their methods, each by
// its name (Table) and by its import path (app/handlers/crud.Table), so a
// chain can follow a field into another package of the module.
func typesIndex(root string) map[string]*typeInfo {
	out := map[string]*typeInfo{}
	get := func(key, name string) *typeInfo {
		t := out[key]
		if t == nil {
			t = &typeInfo{Name: name, Methods: map[string]*methodInfo{}, Fields: map[string]*fieldInfo{}}
			out[key] = t
		}
		return t
	}
	module := modulePath(root)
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
		f, err := parser.ParseFile(fset, p, nil, parser.ParseComments|parser.SkipObjectResolution)
		if f == nil {
			return nil
		}
		ctxAlias, webAlias := "", ""
		imports := map[string]string{}
		for _, im := range f.Imports {
			v, _ := strconv.Unquote(im.Path.Value)
			alias := path.Base(v)
			if im.Name != nil {
				alias = im.Name.Name
			}
			imports[alias] = v
			if v == "context" {
				ctxAlias = alias
			}
			if v == "go.laravel.com/web" {
				webAlias = alias
			}
		}
		pkg := packagePath(module, root, filepath.Dir(p))
		for _, decl := range f.Decls {
			switch d := decl.(type) {
			case *ast.GenDecl:
				if d.Tok != token.TYPE {
					continue
				}
				for _, spec := range d.Specs {
					ts := spec.(*ast.TypeSpec)
					st, ok := ts.Type.(*ast.StructType)
					if !ok {
						continue
					}
					var params []string
					if ts.TypeParams != nil {
						for _, fl := range ts.TypeParams.List {
							for _, n := range fl.Names {
								params = append(params, n.Name)
							}
						}
					}
					q := qualifier{pkg: pkg, imports: imports, params: params}
					t := get(ts.Name.Name, ts.Name.Name)
					qt := get(pkg+"."+ts.Name.Name, ts.Name.Name)
					qt.TypeParams = params
					pos := fset.Position(ts.Name.Pos())
					t.File, t.Line, t.Col = p, pos.Line, pos.Column
					qt.File, qt.Line, qt.Col = p, pos.Line, pos.Column
					for _, fl := range st.Fields.List {
						typ := types.ExprString(fl.Type)
						if strings.HasPrefix(typ, "live.Watch[") || typ == "live.Pure" {
							continue // nothing a template reads
						}
						if len(fl.Names) == 0 {
							t.Embeds = append(t.Embeds, typ)
							qt.Embeds = append(qt.Embeds, typ)
							key := q.key(fl.Type)
							t.EmbedKeys = append(t.EmbedKeys, key)
							qt.EmbedKeys = append(qt.EmbedKeys, key)
							continue
						}
						doc := strings.TrimSpace(fl.Doc.Text())
						if doc == "" {
							doc = strings.TrimSpace(fl.Comment.Text())
						}
						tag, client := "", false
						if fl.Tag != nil {
							if v, err := strconv.Unquote(fl.Tag.Value); err == nil {
								tag, _ = reflect.StructTag(v).Lookup("json")
								client = strings.Contains(reflect.StructTag(v).Get("live"), "client")
							}
						}
						for _, n := range fl.Names {
							if !n.IsExported() {
								continue
							}
							fp := fset.Position(n.Pos())
							fi := &fieldInfo{Name: n.Name, Type: typ, Key: q.key(fl.Type), Tag: tag, Client: client, File: p, Line: fp.Line, Col: fp.Column, Doc: doc}
							t.Fields[n.Name] = fi
							qt.Fields[n.Name] = fi
						}
					}
				}
			case *ast.FuncDecl:
				if d.Recv == nil || len(d.Recv.List) != 1 || !d.Name.IsExported() {
					continue
				}
				recv := d.Recv.List[0].Type
				if st, ok := recv.(*ast.StarExpr); ok {
					recv = st.X
				}
				switch g := recv.(type) { // Page[T]'s methods are Page's
				case *ast.IndexExpr:
					recv = g.X
				case *ast.IndexListExpr:
					recv = g.X
				}
				id, ok := recv.(*ast.Ident)
				if !ok {
					continue
				}
				t := get(id.Name, id.Name)
				qt := get(pkg+"."+id.Name, id.Name)
				pos := fset.Position(d.Name.Pos())
				m := &methodInfo{Name: d.Name.Name, File: p, Line: pos.Line, Col: pos.Column, Doc: strings.TrimSpace(d.Doc.Text())}
				var params []string
				for _, fl := range d.Type.Params.List {
					n := len(fl.Names)
					if n == 0 {
						n = 1
					}
					for i := 0; i < n; i++ {
						s := types.ExprString(fl.Type)
						if i < len(fl.Names) {
							s = fl.Names[i].Name + " " + s
						}
						params = append(params, s)
					}
				}
				results := ""
				if d.Type.Results != nil {
					var rs []string
					for _, r := range d.Type.Results.List {
						rs = append(rs, types.ExprString(r.Type))
					}
					results = strings.Join(rs, ", ")
				}
				m.Signature = "func (" + types.ExprString(d.Recv.List[0].Type) + ") " + d.Name.Name + "(" + strings.Join(params, ", ") + ")"
				if results != "" {
					m.Signature += " " + results
				}
				first := ""
				if len(d.Type.Params.List) > 0 {
					first = types.ExprString(d.Type.Params.List[0].Type)
				}
				m.HasCtx = ctxAlias != "" && first == ctxAlias+".Context"
				answers := results == "" || results == "error" || webAlias != "" && results == "*"+webAlias+".Response"
				m.HasReq = webAlias != "" && first == "*"+webAlias+".Request" && answers
				m.HasCtx = m.HasCtx || m.HasReq
				m.Handler = answers && !strings.Contains(strings.Join(params, ","), "...")
				m.Params = params
				m.Deferred = (m.HasCtx || webAlias != "" && first == "*"+webAlias+".Request") && len(params) == 1 && d.Type.Results != nil && len(d.Type.Results.List) == 2 && strings.HasSuffix(results, ", error")
				if m.HasCtx || m.Deferred {
					m.Params = params[1:]
				}
				t.Methods[m.Name] = m
				qt.Methods[m.Name] = m
				if m.Name == "Template" {
					t.Template = returnedLiteral(d)
					qt.Template = t.Template
				}
			}
		}
		return nil
	})
	for k, t := range out {
		if t.File == "" {
			delete(out, k) // methods on a non-struct type
		}
	}
	return out
}

// packagePath is the import path of the module's package in dir.
func packagePath(module, root, dir string) string {
	rel, err := filepath.Rel(root, dir)
	if err != nil || rel == "." {
		return module
	}
	return module + "/" + filepath.ToSlash(rel)
}

// qualifier writes a type expression of one file as typesIndex keys
// types: the package's own names and the imported ones qualified by
// import path, built-in names and type parameters as they are.
type qualifier struct {
	pkg     string
	imports map[string]string
	params  []string
}

func (q qualifier) key(e ast.Expr) string {
	switch e := e.(type) {
	case *ast.Ident:
		if slices.Contains(q.params, e.Name) || types.Universe.Lookup(e.Name) != nil {
			return e.Name
		}
		return q.pkg + "." + e.Name
	case *ast.SelectorExpr:
		if x, ok := e.X.(*ast.Ident); ok {
			if p, ok := q.imports[x.Name]; ok {
				return p + "." + e.Sel.Name
			}
		}
	case *ast.StarExpr:
		return "*" + q.key(e.X)
	case *ast.ArrayType:
		if e.Len == nil {
			return "[]" + q.key(e.Elt)
		}
		return "[" + types.ExprString(e.Len) + "]" + q.key(e.Elt)
	case *ast.MapType:
		return "map[" + q.key(e.Key) + "]" + q.key(e.Value)
	case *ast.IndexExpr:
		return q.key(e.X) + "[" + q.key(e.Index) + "]"
	case *ast.IndexListExpr:
		var args []string
		for _, a := range e.Indices {
			args = append(args, q.key(a))
		}
		return q.key(e.X) + "[" + strings.Join(args, ", ") + "]"
	}
	return types.ExprString(e)
}

// returnedLiteral is the string a one-line `return "name"` method returns.
func returnedLiteral(d *ast.FuncDecl) string {
	if d.Body == nil || len(d.Body.List) != 1 {
		return ""
	}
	r, ok := d.Body.List[0].(*ast.ReturnStmt)
	if !ok || len(r.Results) != 1 {
		return ""
	}
	if bl, ok := r.Results[0].(*ast.BasicLit); ok && bl.Kind == token.STRING {
		s, _ := strconv.Unquote(bl.Value)
		return s
	}
	return ""
}

// first is the argument passed for the caller, by name and type.
func (m *methodInfo) first() (string, string) {
	if m.HasReq {
		return "r", "*web.Request"
	}
	return "ctx", "context.Context"
}

// owner is the struct whose methods a template's events call: the
// component the template is named after (data.html is Data), else the
// page that renders it (its Template() name, else its lower-cased name).
func owner(file string, comps map[string]*compInfo, ts map[string]*typeInfo) *typeInfo {
	base := strings.TrimSuffix(filepath.Base(file), ".html")
	if c := comps[strings.ReplaceAll(base, "_", "-")]; c != nil {
		if t := ts[c.Name]; t != nil {
			t = beside(t, file, ts)
			if c.Document {
				return documentOwner(t)
			}
			return t
		}
	}
	names := make([]string, 0, len(ts))
	for n := range ts {
		if !strings.Contains(n, ".") { // by name; beside picks the package's own
			names = append(names, n)
		}
	}
	sort.Strings(names)
	for _, n := range names {
		if ts[n].Template == base {
			return beside(ts[n], file, ts)
		}
	}
	for _, n := range names {
		if strings.ToLower(n) == base {
			return beside(ts[n], file, ts)
		}
	}
	return nil
}

// beside is the type named as t that is declared next to the template
// file, rather than t, which holds every type of that name in the module.
func beside(t *typeInfo, file string, ts map[string]*typeInfo) *typeInfo {
	dir := filepath.Dir(file)
	for k, q := range ts {
		if q.Name == t.Name && strings.Contains(k, ".") && filepath.Dir(q.File) == dir {
			return q
		}
	}
	return t
}

// handlers are the methods an event can name, sorted; with all, also
// the exported methods that are not handlers yet.
func (t *typeInfo) handlers(all ...bool) []*methodInfo {
	var out []*methodInfo
	for _, m := range t.Methods {
		if (m.Handler || len(all) > 0 && all[0]) && !reserved[m.Name] {
			out = append(out, m)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}
