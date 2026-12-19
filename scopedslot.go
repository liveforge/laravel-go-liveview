package live

import (
	"fmt"
	"html/template"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"sync"
	"text/template/parse"
)

// Scoped slots, as Vue's: a slot that takes a value names what it
// passes (slotProp), and the caller's slot tag takes them with v-slot:
//
//	<slot:column label="Name" v-slot="{ row }">{{ row.Name }}</slot:column>
//	<slot:column label="#" v-slot="{ index }">{{ index + 1 }}</slot:column>
//	<slot:column label="Level" v-slot="{ row: level }">{{ level.Level }}</slot:column>
//	<slot:column label="Name" v-slot="cell">{{ cell.Row.Name }}</slot:column>
//
// The names are variables in the tag's content, not in its attributes.

// vslotBinding is one name a v-slot takes: the slot's prop, and the
// variable the content reads it as (without $).
type vslotBinding struct{ prop, name string }

var (
	vslotName = regexp.MustCompile(`^\$?([A-Za-z_]\w*)$`)
	vslotProp = regexp.MustCompile(`^[A-Za-z_][\w-]*$`)
)

// parseVSlot reads a v-slot value: { a, b: c } names props, and x takes
// the value whole (whole is then x, without $).
func parseVSlot(v string) (whole string, binds []vslotBinding, err error) {
	v = strings.TrimSpace(v)
	if m := vslotName.FindStringSubmatch(v); m != nil {
		return m[1], nil, nil
	}
	inner, ok := strings.CutPrefix(v, "{")
	if inner, ok = strings.CutSuffix(inner, "}"); !ok {
		return "", nil, fmt.Errorf(`write v-slot="{ row }" to take the slot's props by name, or v-slot="cell" to take them whole`)
	}
	seen := map[string]bool{}
	for part := range strings.SplitSeq(inner, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		prop, name, renamed := strings.Cut(part, ":")
		prop, name = strings.TrimSpace(prop), strings.TrimSpace(name)
		if !renamed {
			name = prop
		}
		m := vslotName.FindStringSubmatch(name)
		if !vslotProp.MatchString(prop) || m == nil {
			return "", nil, fmt.Errorf("v-slot: %q isn't a prop's name, or prop: name", part)
		}
		if seen[m[1]] {
			return "", nil, fmt.Errorf("v-slot: %s is named twice", m[1])
		}
		seen[m[1]] = true
		binds = append(binds, vslotBinding{prop: prop, name: m[1]})
	}
	if len(binds) == 0 {
		return "", nil, fmt.Errorf(`v-slot="{ }" names no props; name one, as v-slot="{ row }"`)
	}
	return "", binds, nil
}

// vslotVars are the variables a v-slot value declares, without $.
func vslotVars(v string) []string {
	whole, binds, err := parseVSlot(v)
	if err != nil {
		return nil
	}
	if whole != "" {
		return []string{whole}
	}
	out := make([]string, len(binds))
	for i, b := range binds {
		out[i] = b.name
	}
	return out
}

// templateVSlot is a v-slot value with its variables written as the
// template language's ($level), as the compiler reads it.
func templateVSlot(v string) string {
	whole, binds, err := parseVSlot(v)
	if err != nil {
		return v // the compiler reports it
	}
	if whole != "" {
		return "$" + whole
	}
	parts := make([]string, len(binds))
	for i, b := range binds {
		parts[i] = b.prop + ": $" + b.name
	}
	return "{ " + strings.Join(parts, ", ") + " }"
}

// slotCheck is a typed slot prop's reads in a slot tag's content: v
// (with path, for a value taken whole: $cell.Row) is an element of
// expr, the caller's :rows. Its type is known once the template's owner
// is (a page when Page names it, a component when templates load), and
// checkSlotTypes checks what the content reads of it.
type slotCheck struct {
	v    string   // the variable, with $
	path []string // into it, to the prop
	expr string   // the caller's expression, as the template reads it
	prop string
	tmpl string // the content's template
	file string
	line int
	tag  string
}

// slotChecks are a parsed set's typed slot reads, by the file key the
// handlers use (a page's base name, a component's path).
var slotChecks sync.Map // *template.Template -> map[string][]slotCheck

// checkSlotTypes checks the typed slot reads of the file key in t
// against owner, the type of the template's $.
func checkSlotTypes(t *template.Template, key string, owner reflect.Type) error {
	m, _ := slotChecks.Load(t)
	checks, _ := m.(map[string][]slotCheck)
	for _, sc := range checks[key] {
		elem := exprElem(owner, sc.expr)
		tt := t.Lookup(sc.tmpl)
		if elem == nil || tt == nil || tt.Tree == nil {
			continue
		}
		var err error
		walk(tt.Tree.Root, true, func(n parse.Node, _ bool) {
			vn, ok := n.(*parse.VariableNode)
			if err != nil || !ok || vn.Ident[0] != sc.v || len(vn.Ident) <= len(sc.path) || !slices.Equal(vn.Ident[1:1+len(sc.path)], sc.path) {
				return
			}
			rest := vn.Ident[1+len(sc.path):]
			if msg := missingField(elem, rest); msg != "" {
				read := strings.Join(append([]string{strings.TrimPrefix(sc.v, "$")}, vn.Ident[1:]...), ".")
				err = fmt.Errorf("live: %s:%d: <%s>: %s: %s is a %s, an element of %s: %s", sc.file, sc.line, sc.tag, read, sc.prop, typeLabel(elem), strings.TrimPrefix(sc.expr, "$."), msg)
			}
		})
		if err != nil {
			return err
		}
	}
	return nil
}

// exprElem is the element type of expr, a field path from $ ($.Rows,
// $.Report.Rows) of owner that is a slice or array; nil when it isn't
// one, or isn't known before it renders.
func exprElem(owner reflect.Type, expr string) reflect.Type {
	expr = strings.TrimSpace(strings.Trim(strings.TrimSpace(expr), "()"))
	rest, ok := strings.CutPrefix(expr, "$.")
	if !ok || !vslotPath.MatchString(rest) {
		return nil
	}
	t := owner
	for _, name := range strings.Split(rest, ".") {
		for t.Kind() == reflect.Pointer {
			t = t.Elem()
		}
		if t.Kind() != reflect.Struct {
			return nil
		}
		if m, ok := reflect.PointerTo(t).MethodByName(name); ok {
			if m.Type.NumIn() != 1 || m.Type.NumOut() == 0 {
				return nil
			}
			t = m.Type.Out(0)
			continue
		}
		f, ok := t.FieldByName(name)
		if !ok || !f.IsExported() {
			return nil // the field check reports it
		}
		t = f.Type
	}
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	if t.Kind() != reflect.Slice && t.Kind() != reflect.Array {
		return nil
	}
	return t.Elem()
}

var vslotPath = regexp.MustCompile(`^[A-Za-z_]\w*(\.[A-Za-z_]\w*)*$`)
