package devtool

import (
	"regexp"
	"strings"

	"github.com/liveforge/laravel-go-liveview/internal/pagescript"
)

// A page's browser script (#147): its refs and computed values are
// variables in the template's expressions, its functions the handlers of
// lowercase @events.

// scriptDecl is a page script's declaration, at its offset in the file.
type scriptDecl struct {
	pagescript.Decl
	at int
}

// pageScriptDecls are the declarations of text's <script setup>, nil when
// it has none (or they don't parse).
func pageScriptDecls(text string) []scriptDecl {
	from, to, ok := setupRange(text)
	if !ok {
		return nil
	}
	sc, err := pagescript.Parse(text[from:to])
	if err != nil {
		return nil
	}
	out := make([]scriptDecl, len(sc.Decls))
	for i, d := range sc.Decls {
		out[i] = scriptDecl{d, from + d.At}
	}
	return out
}

// scriptVars are the script's values as the template's variables, at
// their declarations.
func scriptVars(text string) map[string]*varInfo {
	var vars map[string]*varInfo
	for _, d := range pageScriptDecls(text) {
		if d.Kind == pagescript.Func {
			continue
		}
		vars = withVar(vars, d.Name, &varInfo{"", d.at})
	}
	return vars
}

// scriptFunc is the script's function named name, if any.
func scriptFunc(decls []scriptDecl, name string) *scriptDecl {
	for i := range decls {
		if decls[i].Kind == pagescript.Func && decls[i].Name == name {
			return &decls[i]
		}
	}
	return nil
}

var scriptAssignRe = regexp.MustCompile(`^\s*([A-Za-z_$][\w$]*)\s*(\+\+|--|\+=|-=|\*=|/=|=[^=])`)

// inlineRefHandler reports whether an @event's value sets a ref of the
// script (open = !open, count++): the browser's.
func inlineRefHandler(decls []scriptDecl, v string) bool {
	m := scriptAssignRe.FindStringSubmatch(v)
	if m == nil {
		return false
	}
	for _, d := range decls {
		if d.Name == m[1] && d.Kind == pagescript.Ref {
			return true
		}
	}
	return false
}

func scriptFuncNames(decls []scriptDecl) []string {
	var out []string
	for _, d := range decls {
		if d.Kind == pagescript.Func {
			out = append(out, d.Name)
		}
	}
	return out
}

func lowerName(s string) bool { return s != "" && strings.ToLower(s[:1]) == s[:1] && s[0] != '_' }
