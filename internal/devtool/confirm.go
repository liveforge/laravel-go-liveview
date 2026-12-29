package devtool

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
)

// confirm on a tag that does something: completion, hover, and live vet's
// look at the Rules whose Unique or Exists would panic as the form is sent.

var confirmDocs = map[string]string{
	"confirm":       "Asks this question before the event runs, or the form is sent: `confirm=\"Delete {{ row.Name }}?\"`. Nothing happens unless the user agrees.",
	"confirm-label": "The text of the button that agrees, such as `Delete`. `OK` without it.",
	"confirm-tone":  "`danger` makes the button that agrees red.",
}

// acts reports whether a tag has an @event, or is a form.
func acts(t xtag) bool {
	if strings.EqualFold(t.name, "form") {
		return true
	}
	for _, a := range t.attrs {
		if isEventAttr(a.name) {
			return true
		}
	}
	return false
}

func confirmItems(t xtag) []map[string]any {
	if !acts(t) {
		return nil
	}
	has := map[string]bool{}
	for _, a := range t.attrs {
		has[a.prop()] = true
	}
	var out []map[string]any
	for _, name := range []string{"confirm", "confirm-label", "confirm-tone"} {
		if has[name] || name != "confirm" && !has["confirm"] {
			continue
		}
		out = append(out, map[string]any{"label": name, "kind": 14, "detail": "directive", "documentation": confirmDocs[name],
			"insertText": name + `="$1"`, "insertTextFormat": 2, "sortText": "3" + name})
	}
	return out
}

// plainConfirmItems completes confirm on a plain element, where an
// attribute is being typed.
func plainConfirmItems(text string, off int) []map[string]any {
	for _, t := range scanAllTags(text) {
		if off <= t.nameTo || off >= t.end || isComponentName(t.name) {
			continue
		}
		for _, a := range t.attrs {
			if a.valAt >= 0 && off >= a.valAt && off <= a.valTo {
				return nil
			}
		}
		return confirmItems(t)
	}
	return nil
}

// confirmAt is what the confirm attribute at off does, "" when none is.
func confirmAt(text string, off int) (doc string, at, to int) {
	for _, t := range scanAllTags(text) {
		for _, a := range t.attrs {
			if off >= a.nameAt && off <= a.nameTo && confirmDocs[a.prop()] != "" && acts(t) {
				return confirmDocs[a.prop()], a.nameAt, a.nameTo
			}
		}
	}
	return "", 0, 0
}

// vetRules reports model.Unique[T]() and model.Exists[T]() with no column
// on a field without a json tag: the framework takes the column from the
// field's name in the form, which is then the Go name, and panics when the
// form is sent.
func vetRules(root, wd string) []finding {
	var out []finding
	_ = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			n := d.Name()
			if path != root && (strings.HasPrefix(n, ".") || n == "vendor" || n == "node_modules" || n == "testdata" || n == "storage" || exists(filepath.Join(path, "go.mod"))) {
				return filepath.SkipDir
			}
			return nil
		}
		if filepath.Ext(path) != ".go" || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		src, err := os.ReadFile(path)
		if err != nil || !strings.Contains(string(src), "model.Unique[") && !strings.Contains(string(src), "model.Exists[") {
			return nil
		}
		fset := token.NewFileSet()
		f, err := parser.ParseFile(fset, path, src, 0)
		if err != nil {
			return nil // go vet says so
		}
		shown := path
		if rel, err := filepath.Rel(wd, path); err == nil && !strings.HasPrefix(rel, "..") {
			shown = rel
		}
		for _, decl := range f.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Name.Name != "Rules" || fn.Recv == nil || len(fn.Recv.List) != 1 || len(fn.Recv.List[0].Names) != 1 {
				continue
			}
			untagged := untaggedFields(f, strings.TrimPrefix(exprString(fn.Recv.List[0].Type), "*"))
			recv := fn.Recv.List[0].Names[0].Name
			ast.Inspect(fn, func(n ast.Node) bool {
				call, ok := n.(*ast.CallExpr)
				if !ok || len(call.Args) < 2 {
					return true
				}
				field := fieldOf(call.Args[0], recv)
				if !untagged[field] {
					return true
				}
				for _, arg := range call.Args[1:] {
					ast.Inspect(arg, func(n ast.Node) bool {
						c, ok := n.(*ast.CallExpr)
						if !ok || len(c.Args) != 0 {
							return true
						}
						ix, ok := c.Fun.(*ast.IndexExpr)
						if !ok {
							return true
						}
						if fun := exprString(ix.X); fun == "model.Unique" || fun == "model.Exists" {
							p := fset.Position(c.Pos())
							col := strings.ReplaceAll(kebab(field), "-", "_")
							out = append(out, finding{shown, p.Line, p.Column, "error", fmt.Sprintf(
								"%[1]s[%[2]s]() takes its column from the field's json name, and %[3]s has none, so it panics when the form is sent: write %[1]s[%[2]s](%[4]q)", fun, exprString(ix.Index), field, col)})
						}
						return true
					})
				}
				return true
			})
		}
		return nil
	})
	return out
}

// fieldOf is F of &recv.F.
func fieldOf(e ast.Expr, recv string) string {
	u, ok := e.(*ast.UnaryExpr)
	if !ok || u.Op != token.AND {
		return ""
	}
	sel, ok := u.X.(*ast.SelectorExpr)
	if !ok || exprString(sel.X) != recv {
		return ""
	}
	return sel.Sel.Name
}

// untaggedFields are the fields of a struct in f with no json name.
func untaggedFields(f *ast.File, name string) map[string]bool {
	out := map[string]bool{}
	ast.Inspect(f, func(n ast.Node) bool {
		t, ok := n.(*ast.TypeSpec)
		if !ok || t.Name.Name != name {
			return true
		}
		st, ok := t.Type.(*ast.StructType)
		if !ok {
			return false
		}
		for _, fd := range st.Fields.List {
			json := ""
			if fd.Tag != nil {
				s, _ := strconv.Unquote(fd.Tag.Value)
				json, _, _ = strings.Cut(reflect.StructTag(s).Get("json"), ",")
			}
			for _, id := range fd.Names {
				out[id.Name] = json == ""
			}
		}
		return false
	})
	return out
}
