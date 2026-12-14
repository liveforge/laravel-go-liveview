package devtool

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

// sendInfo is what the module sends with live.Send: each type's name and
// where it is first sent. complete is false when a Send's argument has a
// type the scan can't read (an interface value, a call's result), so a
// name missing from the list may still be sent.
type sendInfo struct {
	names    map[string]sendSite
	complete bool
}

type sendSite struct {
	File string
	Line int
}

func (si sendInfo) sorted() []string {
	out := make([]string, 0, len(si.names))
	for n := range si.names {
		out = append(out, n)
	}
	sort.Strings(out)
	return out
}

// sends reads the module's live.Send calls (outside test files).
func sends(root string) sendInfo {
	si := sendInfo{names: map[string]sendSite{}, complete: true}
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
		fileSends(p, &si)
		return nil
	})
	return si
}

func fileSends(path string, si *sendInfo) {
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, path, nil, 0)
	if err != nil {
		return
	}
	alias := ""
	for _, im := range f.Imports {
		if v, _ := strconv.Unquote(im.Path.Value); v == livePath {
			alias = "live"
			if im.Name != nil {
				alias = im.Name.Name
			}
		}
	}
	if alias == "" || alias == "_" {
		return
	}
	if alias == "." {
		si.complete = false // Send unqualified: not read
		return
	}
	ast.Inspect(f, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok || len(call.Args) != 2 {
			return true
		}
		sel, ok := call.Fun.(*ast.SelectorExpr)
		if !ok || sel.Sel.Name != "Send" {
			return true
		}
		if id, ok := sel.X.(*ast.Ident); !ok || id.Name != alias {
			return true
		}
		name := sentType(call.Args[1], 0)
		if name == "" {
			si.complete = false
			return true
		}
		if _, seen := si.names[name]; !seen {
			pos := fset.Position(call.Args[1].Pos())
			si.names[name] = sendSite{path, pos.Line}
		}
		return true
	})
}

// sentType is the name of the type of a Send's argument, when the file
// says it: a composite literal, its address, or a variable or parameter
// declared with one. "" when it can't tell.
func sentType(e ast.Expr, depth int) string {
	if depth > 8 {
		return ""
	}
	switch x := e.(type) {
	case *ast.ParenExpr:
		return sentType(x.X, depth+1)
	case *ast.UnaryExpr:
		if x.Op == token.AND {
			return sentType(x.X, depth+1)
		}
	case *ast.CompositeLit:
		return typeName(x.Type)
	case *ast.Ident:
		if x.Obj == nil || x.Obj.Kind != ast.Var {
			return ""
		}
		switch d := x.Obj.Decl.(type) {
		case *ast.Field:
			return typeName(d.Type)
		case *ast.ValueSpec:
			if d.Type != nil {
				return typeName(d.Type)
			}
			for i, n := range d.Names {
				if n.Name == x.Name && i < len(d.Values) && len(d.Values) == len(d.Names) {
					return sentType(d.Values[i], depth+1)
				}
			}
		case *ast.AssignStmt:
			if len(d.Lhs) != len(d.Rhs) {
				return ""
			}
			for i, l := range d.Lhs {
				if id, ok := l.(*ast.Ident); ok && id.Name == x.Name {
					return sentType(d.Rhs[i], depth+1)
				}
			}
		}
	}
	return ""
}

// typeName is a named type's name, through pointers and package
// qualifiers: *orders.Placed is Placed. "" for unnamed, generic and
// predeclared types.
func typeName(e ast.Expr) string {
	switch x := e.(type) {
	case *ast.StarExpr:
		return typeName(x.X)
	case *ast.SelectorExpr:
		return x.Sel.Name
	case *ast.Ident:
		if predeclared[x.Name] {
			return ""
		}
		return x.Name
	}
	return ""
}

var predeclared = map[string]bool{
	"any": true, "bool": true, "string": true, "int": true, "int8": true, "int16": true, "int32": true, "int64": true,
	"uint": true, "uint8": true, "uint16": true, "uint32": true, "uint64": true, "uintptr": true,
	"float32": true, "float64": true, "complex64": true, "complex128": true, "byte": true, "rune": true, "error": true,
}

// stripComments blanks a script's // and /* */ comments, keeping
// offsets, newlines and string contents.
func stripComments(s string) string {
	b := []byte(s)
	for i := 0; i < len(b); i++ {
		switch {
		case b[i] == '"' || b[i] == '\'' || b[i] == '`':
			q := b[i]
			for i++; i < len(b) && b[i] != q; i++ {
				if b[i] == '\\' {
					i++
				}
			}
		case b[i] == '/' && i+1 < len(b) && b[i+1] == '/':
			for ; i < len(b) && b[i] != '\n'; i++ {
				b[i] = ' '
			}
		case b[i] == '/' && i+1 < len(b) && b[i+1] == '*':
			for ; i < len(b) && !(b[i] == '*' && i+1 < len(b) && b[i+1] == '/'); i++ {
				if b[i] != '\n' {
					b[i] = ' '
				}
			}
			if i+1 < len(b) {
				b[i], b[i+1] = ' ', ' '
				i++
			}
		}
	}
	return string(b)
}

// sendsTypes is .live/types/sends.d.ts: each sent type's JSON as an
// interface, and Sends, which on(name, fn) reads its data's type from.
// When the scan couldn't read every Send, Sends also takes any name.
func sendsTypes(root string, si sendInfo, ts map[string]*typeInfo) string {
	var defs strings.Builder
	done := map[string]bool{}
	var queue []string
	named := func(goType string) string {
		n := goType
		if i := strings.LastIndexByte(n, '.'); i >= 0 {
			n = n[i+1:]
		}
		if ts[n] == nil {
			return ""
		}
		if !done[n] {
			done[n] = true
			queue = append(queue, n)
		}
		return n
	}
	var b strings.Builder
	b.WriteString("// Generated by live types: do not edit.\n\n/** What each live.Send carries, by its Go type's name: on(\"Name\", (data) => …). */\nexport interface Sends {\n")
	for _, n := range si.sorted() {
		site := si.names[n]
		typ := "unknown"
		if t := named(n); t != "" {
			typ = t
		}
		fmt.Fprintf(&b, "  /** Sent at %s:%d */\n  %s: %s;\n", rel(root, site.File), site.Line, tsKey(n), typ)
	}
	if !si.complete {
		b.WriteString("  /** Some live.Send's type couldn't be read, so any name is allowed. */\n  [name: string]: unknown;\n")
	}
	b.WriteString("}\n")
	for len(queue) > 0 {
		n := queue[0]
		queue = queue[1:]
		fmt.Fprintf(&defs, "\n/** %s, as JSON. */\nexport interface %s {\n", n, n)
		for _, f := range jsonFields(ts[n], ts, 0) {
			key, opts, _ := strings.Cut(f.Tag, ",")
			if key == "" {
				key = f.Name
			}
			typ := tsTypeOf(f.Type, named)
			if strings.Contains(","+opts+",", ",string,") {
				typ = "string"
			}
			opt := ""
			if strings.Contains(","+opts+",", ",omitempty,") || strings.Contains(","+opts+",", ",omitzero,") {
				opt = "?"
			}
			if f.Doc != "" {
				fmt.Fprintf(&defs, "  /** %s */\n", strings.ReplaceAll(strings.ReplaceAll(f.Doc, "*/", "* /"), "\n", " "))
			}
			fmt.Fprintf(&defs, "  %s%s: %s;\n", tsKey(key), opt, typ)
		}
		defs.WriteString("}\n")
	}
	return b.String() + defs.String()
}

// jsonFields are the fields encoding/json writes for t, in source order,
// with an untagged embedded struct's fields promoted.
func jsonFields(t *typeInfo, ts map[string]*typeInfo, depth int) []*fieldInfo {
	if t == nil || depth > 4 {
		return nil
	}
	var out []*fieldInfo
	for _, e := range t.Embeds {
		n := strings.TrimPrefix(e, "*")
		if i := strings.LastIndexByte(n, '.'); i >= 0 {
			n = n[i+1:]
		}
		out = append(out, jsonFields(ts[n], ts, depth+1)...)
	}
	var own []*fieldInfo
	for _, f := range t.Fields {
		if f.Tag != "-" {
			own = append(own, f)
		}
	}
	sort.Slice(own, func(i, j int) bool {
		if own[i].Line != own[j].Line {
			return own[i].Line < own[j].Line
		}
		return own[i].Col < own[j].Col
	})
	return append(out, own...)
}
