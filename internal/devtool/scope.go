package devtool

import (
	"regexp"
	"strings"
)

// varInfo is a template variable in scope: row of
// {{ for _, row := range Rows }}, $row of {{range $i, $row := .Rows}},
// x of {{ x := Total }}. Go syntax's row is the template's $row, so
// either spelling finds it.
type varInfo struct {
	key string // its type as a type key; "" when it can't tell
	at  int    // where its name is written
}

// binding is what a {{range}}, {{for}}, {{with}} or := declares.
type binding struct {
	word       string // range, with, or "" for :=
	key, value string // the variables, without $; "" or _ for none
	keyAt      int
	valueAt    int
	expr       string
	index      bool // Go's for i := range x: the one variable is the index
	stream     bool
}

var (
	rangeRe = regexp.MustCompile(`^range\s+(?:(\$\w*)\s*(?:,\s*(\$\w*)\s*)?:=\s*)?(.*)$`)
	forRe   = regexp.MustCompile(`^for\s+(?:(\w+)\s*(?:,\s*(\w+)\s*)?:=\s*)?range\s+(.*)$`)
	withRe  = regexp.MustCompile(`^with\s+(?:(\$?\w+)\s*:=\s*)?(.*)$`)
	setRe   = regexp.MustCompile(`^(\$?[A-Za-z_]\w*)\s*:=\s*(.+)$`)
)

// bindingOf reads an action's body, at offset at of the text.
func bindingOf(body string, at int) (binding, bool) {
	lead := len(body) - len(strings.TrimLeft(body, " \t\n-"))
	trimmed := strings.TrimSpace(strings.Trim(strings.TrimSpace(body), "-"))
	at += lead
	sub := func(m []int, i int) (string, int) {
		if m[2*i] < 0 {
			return "", -1
		}
		return strings.TrimPrefix(trimmed[m[2*i]:m[2*i+1]], "$"), at + m[2*i] + strings.Count(trimmed[m[2*i]:m[2*i]+1], "$")
	}
	if m := rangeRe.FindStringSubmatchIndex(trimmed); m != nil {
		b := binding{word: "range", expr: strings.TrimSpace(trimmed[m[6]:m[7]])}
		first, firstAt := sub(m, 1)
		second, secondAt := sub(m, 2)
		if second != "" || m[4] >= 0 {
			b.key, b.keyAt, b.value, b.valueAt = first, firstAt, second, secondAt
		} else {
			b.value, b.valueAt = first, firstAt
		}
		if after, ok := strings.CutPrefix(b.expr, "stream "); ok {
			b.expr, b.stream = strings.TrimSpace(after), true
		}
		return b, true
	}
	if m := forRe.FindStringSubmatchIndex(trimmed); m != nil {
		b := binding{word: "range", expr: strings.TrimSpace(trimmed[m[6]:m[7]])}
		first, firstAt := sub(m, 1)
		second, secondAt := sub(m, 2)
		if m[4] >= 0 {
			b.key, b.keyAt, b.value, b.valueAt = first, firstAt, second, secondAt
		} else {
			b.key, b.keyAt, b.index = first, firstAt, true
		}
		return b, true
	}
	if m := withRe.FindStringSubmatchIndex(trimmed); m != nil {
		v, vAt := sub(m, 1)
		return binding{word: "with", value: v, valueAt: vAt, expr: strings.TrimSpace(trimmed[m[4]:m[5]])}, true
	}
	if m := setRe.FindStringSubmatchIndex(trimmed); m != nil {
		v, vAt := sub(m, 1)
		return binding{value: v, valueAt: vAt, expr: strings.TrimSpace(trimmed[m[4]:m[5]])}, true
	}
	return binding{}, false
}

// withVar is vars and name, leaving vars as it was.
func withVar(vars map[string]*varInfo, name string, v *varInfo) map[string]*varInfo {
	if name == "" || name == "_" {
		return vars
	}
	out := make(map[string]*varInfo, len(vars)+1)
	for k, x := range vars {
		out[k] = x
	}
	out[name] = v
	return out
}

// typeOf is the type an expression names, as a type key, with the
// module struct it is: a chain from the dot (.A.B), the root ($.A, or
// Go syntax's bare A), or a variable ($v.A, v.A). key is "" for the dot
// or the root themselves, whose struct is t.
func (d dotCtx) typeOf(expr string, root *typeInfo, inDef bool, ts map[string]*typeInfo) (key string, t *typeInfo) {
	expr = strings.TrimSpace(expr)
	rest := expr
	switch {
	case expr == "":
		return "", nil
	case expr[0] == '.':
		if !d.known {
			return "", nil
		}
		t = d.dot
	case expr[0] == '$':
		j := 1
		for j < len(expr) && isIdentByte(expr[j]) {
			j++
		}
		if name := expr[1:j]; name == "" {
			if inDef {
				return "", nil
			}
			t = root
		} else if v := d.vars[name]; v != nil {
			key = v.key
		} else {
			return "", nil
		}
		rest = expr[j:]
	case isIdentStart(expr[0]):
		j := 0
		for j < len(expr) && isIdentByte(expr[j]) {
			j++
		}
		name := expr[:j]
		if v := d.vars[name]; v != nil {
			key, rest = v.key, expr[j:]
		} else if isUpper(name[0]) && !inDef {
			t, rest = root, "."+expr
		} else {
			return "", nil
		}
	default:
		return "", nil
	}
	if rest == "." && t != nil {
		return "", t
	}
	if rest != "" {
		if rest[0] != '.' {
			return "", nil
		}
		for _, seg := range strings.Split(rest[1:], ".") {
			if t == nil {
				if t = named(key, ts); t == nil {
					return "", nil
				}
			}
			f, _, _ := member(t, seg, ts)
			if f == nil {
				return "", nil
			}
			key, t = f.typeKey(), nil
		}
	}
	if t == nil && key != "" {
		t = named(key, ts)
	}
	return key, t
}

// elemKeys are the key and element types of ranging over typ: a slice,
// an array, a map, a live.Stream or an int.
func elemKeys(typ string, stream bool) (key, elem string, ok bool) {
	typ = strings.TrimPrefix(strings.TrimSpace(typ), "*")
	if el, ok := streamElem(typ); ok {
		return "int", el, true
	}
	if stream {
		return "", "", false
	}
	switch {
	case strings.HasPrefix(typ, "[]"):
		return "int", typ[2:], true
	case strings.HasPrefix(typ, "["):
		if k := strings.IndexByte(typ, ']'); k > 0 {
			return "int", typ[k+1:], true
		}
	case strings.HasPrefix(typ, "map["):
		depth := 0
		for i := 3; i < len(typ); i++ {
			switch typ[i] {
			case '[':
				depth++
			case ']':
				if depth--; depth == 0 {
					return typ[4:i], typ[i+1:], true
				}
			}
		}
	case typ == "int" || typ == "int64" || typ == "int32" || typ == "uint":
		return typ, typ, true
	}
	return "", "", false
}

// enter is the scope inside a {{range}}/{{for}}/{{with}}: its dot, and
// the variables it declares.
func (d dotCtx) enter(b binding, root *typeInfo, inDef bool, ts map[string]*typeInfo) dotCtx {
	key, t := d.typeOf(b.expr, root, inDef, ts)
	in := dotCtx{vars: d.vars}
	if b.word == "with" {
		in.dot, in.known = t, t != nil
		in.vars = withVar(in.vars, b.value, &varInfo{key, b.valueAt})
		return in
	}
	if key == "" {
		in.vars = withVar(in.vars, b.key, &varInfo{"", b.keyAt})
		in.vars = withVar(in.vars, b.value, &varInfo{"", b.valueAt})
		return in
	}
	k, el, ok := elemKeys(key, b.stream)
	if !ok {
		k, el = "", ""
	}
	if et := named(el, ts); et != nil {
		in.dot, in.known = et, true
	}
	in.vars = withVar(in.vars, b.key, &varInfo{k, b.keyAt})
	if !b.index {
		in.vars = withVar(in.vars, b.value, &varInfo{el, b.valueAt})
	}
	return in
}

func isIdentStart(c byte) bool {
	return c == '_' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
}

func isUpper(c byte) bool { return c >= 'A' && c <= 'Z' }

var pkgPathRe = regexp.MustCompile(`[\w.\-]+/`)

// shortType writes a type key as Go would: app/handlers/crud.Row as
// crud.Row.
func shortType(key string) string {
	return pkgPathRe.ReplaceAllString(key, "")
}
