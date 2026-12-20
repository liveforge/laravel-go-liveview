package live

import (
	"fmt"
	"html/template"
	"reflect"
	"sort"
	"strings"
	"sync"
)

// helperSet is a package's helpers: its exported functions, constants and
// variables, by name, a constant of an enum type also as Type.Name.
type helperSet map[string]reflect.Value

var helperRegistry = struct {
	sync.Mutex
	byPkg map[string]helperSet
}{byPkg: map[string]helperSet{}}

// Helpers makes a Go package's exported functions, constants and variables
// available to the templates that import them:
//
//	<script setup>
//	  import { Commas, Tone } from "@/handlers/shared"
//	  import format from "@/handlers/format"
//	</script>
//	{{ Commas(Total) }} {{ format.Date(Created) }} <Badge :tone="Tone.Success" />
//
// live register writes the call into the package's zz_live_register.go.
// A value that isn't a function is read through one taking no arguments,
// so a variable is read as it is when the template runs. A function
// returns one value, or a value and an error.
func Helpers(pkg string, m map[string]any) struct{} {
	set := helperSet{}
	for name, v := range m {
		fv := reflect.ValueOf(v)
		if fv.Kind() != reflect.Func {
			fv = reflect.ValueOf(func() any { return v })
		} else if err := checkHelper(fv.Type()); err != nil {
			panic(fmt.Sprintf("live: Helpers(%q): %s: %v", pkg, name, err))
		}
		set[name] = fv
	}
	helperRegistry.Lock()
	defer helperRegistry.Unlock()
	if prev := helperRegistry.byPkg[pkg]; prev != nil {
		for k, v := range set {
			prev[k] = v
		}
		return struct{}{}
	}
	helperRegistry.byPkg[pkg] = set
	return struct{}{}
}

func checkHelper(t reflect.Type) error {
	errT := reflect.TypeFor[error]()
	switch {
	case t.NumOut() == 1:
	case t.NumOut() == 2 && t.Out(1) == errT:
	default:
		return fmt.Errorf("a template calls a function returning one value, or a value and an error")
	}
	return nil
}

// helperPackage is the helpers of the Go package pkg, or of the app's
// folder rel (handlers/shared), found by its import path's end.
func helperPackage(pkg, rel string) (string, helperSet) {
	helperRegistry.Lock()
	defer helperRegistry.Unlock()
	if s, ok := helperRegistry.byPkg[pkg]; ok && pkg != "" {
		return pkg, s
	}
	if rel == "" {
		return "", nil
	}
	found := ""
	for p := range helperRegistry.byPkg {
		if p == rel || strings.HasSuffix(p, "/"+rel) {
			if found != "" && len(p) >= len(found) {
				continue
			}
			found = p
		}
	}
	if found == "" {
		return "", nil
	}
	return found, helperRegistry.byPkg[found]
}

// helperFunc is the template function a package's helper is: a name no
// template writes itself.
func helperFunc(pkg, name string) string {
	var b strings.Builder
	b.WriteString("lvh_")
	for _, r := range pkg + "__" + strings.ReplaceAll(name, ".", "__") {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '_' {
			b.WriteRune(r)
		} else {
			b.WriteByte('_')
		}
	}
	return b.String()
}

// helperFuncs are every registered helper, as template functions.
func helperFuncs() template.FuncMap {
	helperRegistry.Lock()
	defer helperRegistry.Unlock()
	out := template.FuncMap{}
	for pkg, set := range helperRegistry.byPkg {
		for name, fv := range set {
			out[helperFunc(pkg, name)] = fv.Interface()
		}
	}
	return out
}

// names are a helper set's names, sorted, leaving out Type.Name forms.
func (s helperSet) names() []string {
	seen := map[string]bool{}
	var out []string
	for n := range s {
		n, _, _ = strings.Cut(n, ".")
		if !seen[n] {
			seen[n] = true
			out = append(out, n)
		}
	}
	sort.Strings(out)
	return out
}

// has says the set has name, as a helper or as an enum type (Tone, for
// Tone.Success).
func (s helperSet) has(name string) bool {
	if _, ok := s[name]; ok {
		return true
	}
	for n := range s {
		if strings.HasPrefix(n, name+".") {
			return true
		}
	}
	return false
}

// importedHelper is a helper a template imported: the name it writes
// (Commas, format.Date, Tone.Success) and its template function.
type importedHelper struct {
	fn    string
	typ   reflect.Type
	value bool // a constant or variable, read without a call
}

// addHelpers adds pkg's helper name (or, with name "", every helper under
// the namespace ns) to the template's.
func (cs *componentScript) addHelpers(pkg string, set helperSet, name, local, spec string, ln int) {
	if cs.helpers == nil {
		cs.helpers = map[string]importedHelper{}
	}
	if name != "" {
		cs.helperNames = append(cs.helperNames, importedSpace{name: local, spec: spec, line: ln})
	}
	for n, fv := range set {
		var key string
		switch {
		case name == "":
			key = local + "." + n
		case n == name:
			key = local
		case strings.HasPrefix(n, name+"."):
			key = local + n[len(name):]
		default:
			continue
		}
		cs.helpers[key] = importedHelper{fn: helperFunc(pkg, n), typ: fv.Type(), value: isValueHelper(fv)}
	}
}

// isValueHelper says the helper is a constant or variable: Helpers wrapped
// it in a func() any.
func isValueHelper(fv reflect.Value) bool {
	t := fv.Type()
	return t.NumIn() == 0 && t.NumOut() == 1 && t.Out(0) == reflect.TypeFor[any]()
}

func (cs *componentScript) importedHelpers() map[string]importedHelper {
	if cs == nil {
		return nil
	}
	return cs.helpers
}

// pageHelpers keeps only a page's imported helpers: its scripts are the
// page's to load, not a component's.
func pageHelpers(cs *componentScript) *componentScript {
	if cs == nil || len(cs.helpers) == 0 && cs.pageCode == "" {
		return nil
	}
	// A page's browser code goes with it too (pagescripts.go).
	return &componentScript{helpers: cs.helpers, file: cs.file, setupLine: cs.setupLine, pageCode: cs.pageCode}
}
