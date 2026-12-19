package live

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"text/template"
	"text/template/parse"
	"unicode"
)

// Go syntax in templates: an action, a :prop value or an event's
// arguments may be written as a Go expression, with the template's data
// in scope by bare name, as a Vue template's are:
//
//	{{ if Dialog.Mode == "add" }}Add{{ else }}Edit {{ Table.Noun }}{{ end }}
//	{{ for _, row := range Table.Rows }}<td>{{ row.Name }}</td>{{ end }}
//	<LiveForm :open="DialogOpen" :form="Dialog.Form">
//
// translateGo rewrites them into the template language before the
// component compiler runs, so html/template, change tracking and the
// field checks see what they always have. What starts with . or $, or
// isn't a Go expression ({{icon "x" ""}}, {{eq .A 1}}), is the template
// language and is left as it is, so both can be written in one file.

// goSyntax is translateGo's state: the variables in scope, block by
// block, and the type each block's bare names are fields of.
type goSyntax struct {
	file  string
	src   string
	funcs map[string]bool
	// strict reports names the data's type lacks (Config.Dev); else the
	// field check warns of them, as of the template language's.
	strict bool
	// helpers are the Go helpers the template imports, by the name it
	// writes: Commas, format.Date, Tone.Success.
	helpers map[string]importedHelper
	// scopes are the open blocks: their variables (with their types,
	// nil when unknown) and the type of $ in them (nil when unknown).
	scopes []goScope
	// slots are the open <slot:…> tags: true for one whose as= opened a
	// scope, closed by its </slot:…>.
	slots []bool
	out   strings.Builder
}

type goScope struct {
	vars map[string]reflect.Type
	root reflect.Type
}

// templateBuiltins are text/template's own functions.
var templateBuiltins = []string{"and", "or", "not", "len", "index", "slice", "print", "printf", "println",
	"html", "js", "urlquery", "call", "eq", "ne", "lt", "le", "gt", "ge"}

// translateGo rewrites src's Go syntax into the template language. root
// is the type of the template's data (a component's struct), or nil when
// it isn't known (a page's); funcs are the template functions.
func translateGo(file, src string, root reflect.Type, funcs map[string]bool, strict bool) (string, error) {
	return translateGoWith(file, src, root, funcs, nil, strict)
}

// translateGoWith is translateGo for a template that imports Go helpers:
// helpers are those, by the name the template writes.
func translateGoWith(file, src string, root reflect.Type, funcs map[string]bool, helpers map[string]importedHelper, strict bool) (string, error) {
	if !strings.Contains(src, "{{") && !strings.ContainsAny(src, ":@") && !strings.Contains(src, "v-bind") {
		return src, nil
	}
	g := &goSyntax{file: file, src: src, funcs: funcs, helpers: helpers, strict: strict, scopes: []goScope{{vars: map[string]reflect.Type{}, root: root}}}
	if err := g.run(); err != nil {
		return "", err
	}
	return g.out.String(), nil
}

func (g *goSyntax) errorf(at int, format string, args ...any) error {
	return fmt.Errorf("%s:%d: %s", g.file, 1+strings.Count(g.src[:at], "\n"), fmt.Sprintf(format, args...))
}

func (g *goSyntax) run() error {
	src := g.src
	raw := "" // the element whose text isn't markup: script or style
	for i := 0; i < len(src); {
		switch {
		case strings.HasPrefix(src[i:], "{{"):
			end := actionEnd(src, i)
			if end < 0 {
				g.out.WriteString(src[i:])
				return nil
			}
			s, err := g.action(i, src[i:end])
			if err != nil {
				return err
			}
			g.out.WriteString(s)
			i = end
		case raw != "":
			if strings.HasPrefix(strings.ToLower(src[i:]), "</"+raw) {
				raw = ""
			}
			g.out.WriteByte(src[i])
			i++
		case strings.HasPrefix(src[i:], "<!--"):
			end := strings.Index(src[i:], "-->")
			if end < 0 {
				end = len(src) - i - 3
			}
			g.out.WriteString(src[i : i+end+3])
			i += end + 3
		case strings.HasPrefix(src[i:], "</slot:") || strings.HasPrefix(src[i:], "</x-slot:"):
			if n := len(g.slots); n > 0 {
				if g.slots[n-1] {
					g.pop()
				}
				g.slots = g.slots[:n-1]
			}
			g.out.WriteString("</")
			i += 2
		case src[i] == '<' && i+1 < len(src) && isTagStart(src[i+1]):
			end, name, err := g.tag(i)
			if err != nil {
				return err
			}
			if n := strings.ToLower(name); n == "script" || n == "style" {
				raw = n
			}
			i = end
		default:
			g.out.WriteByte(src[i])
			i++
		}
	}
	return nil
}

func isTagStart(b byte) bool { return b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z' }

// actionEnd is the index just past the action that starts at i, or -1.
func actionEnd(src string, i int) int {
	j := i + 2
	if rest := strings.TrimLeft(strings.TrimPrefix(src[j:], "-"), " \t\r\n"); strings.HasPrefix(rest, "/*") {
		end := strings.Index(src[j:], "*/")
		if end < 0 {
			return -1
		}
		k := strings.Index(src[j+end:], "}}")
		if k < 0 {
			return -1
		}
		return j + end + k + 2
	}
	var quote byte
	for ; j < len(src); j++ {
		c := src[j]
		switch {
		case quote != 0:
			if c == '\\' && quote != '`' {
				j++
			} else if c == quote {
				quote = 0
			}
		case c == '"' || c == '`' || c == '\'':
			quote = c
		case strings.HasPrefix(src[j:], "}}"):
			return j + 2
		}
	}
	return -1
}

// tag copies the start tag at i, translating its :prop values and event
// arguments, and the actions in it. It returns where the tag ends and its
// name.
func (g *goSyntax) tag(i int) (int, string, error) {
	src := g.src
	j := i + 1
	for j < len(src) && (isTagStart(src[j]) || src[j] >= '0' && src[j] <= '9' || src[j] == '-' || src[j] == ':' || src[j] == '.' || src[j] == '_') {
		j++
	}
	name := src[i+1 : j]
	g.out.WriteString(src[i:j])
	slot := strings.HasPrefix(name, "slot:") || strings.HasPrefix(name, "x-slot:") // <slot:x> is <x-slot:x> by now
	// scoped is what its as= or v-slot= names.
	var scoped []string
	selfClosing := false
	defer func() {
		// A slot's as= or v-slot= names its values for the content:
		// variables there, as a for's are in its body.
		if !slot || selfClosing {
			return
		}
		g.slots = append(g.slots, len(scoped) > 0)
		if len(scoped) > 0 {
			g.push(g.root())
			for _, v := range scoped {
				g.declare(v, nil)
			}
		}
	}()
	for j < len(src) {
		switch c := src[j]; {
		case strings.HasPrefix(src[j:], "{{"):
			end := actionEnd(src, j)
			if end < 0 {
				g.out.WriteString(src[j:])
				return len(src), name, nil
			}
			s, err := g.action(j, src[j:end])
			if err != nil {
				return 0, "", err
			}
			g.out.WriteString(s)
			j = end
		case c == '>':
			g.out.WriteByte(c)
			selfClosing = j > 0 && src[j-1] == '/'
			return j + 1, name, nil
		case c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '/':
			g.out.WriteByte(c)
			j++
		default:
			// An attribute: its name, then = and a value, maybe.
			k := j
			for k < len(src) && !strings.ContainsRune(" \t\r\n=>/", rune(src[k])) && !strings.HasPrefix(src[k:], "{{") {
				k++
			}
			attr := src[j:k]
			g.out.WriteString(attr)
			j = k
			if j >= len(src) || src[j] != '=' {
				continue
			}
			g.out.WriteByte('=')
			j++
			if j >= len(src) || src[j] != '"' && src[j] != '\'' {
				continue // unquoted: copied as text
			}
			q := src[j]
			end := quotedEnd(src[j+1:], q)
			if end < 0 {
				g.out.WriteString(src[j:])
				return len(src), name, nil
			}
			val := src[j+1 : j+1+end]
			if slot && attr == "as" && isGoName(strings.TrimPrefix(val, "$")) {
				scoped = []string{strings.TrimPrefix(val, "$")}
				g.out.WriteByte(q)
				g.out.WriteString("$" + scoped[0])
				g.out.WriteByte(q)
				j += end + 2
				continue
			}
			if slot && attr == "v-slot" {
				scoped = vslotVars(val)
				g.out.WriteByte(q)
				g.out.WriteString(templateVSlot(val))
				g.out.WriteByte(q)
				j += end + 2
				continue
			}
			out, err := g.attr(j+1, attr, val)
			if err != nil {
				return 0, "", err
			}
			if (strings.HasPrefix(attr, ":") || attr == "v-bind") && strings.IndexByte(out, q) >= 0 && !strings.Contains(out, "{{") {
				out = rawStrings(out)
			}
			g.out.WriteByte(q)
			g.out.WriteString(out)
			g.out.WriteByte(q)
			j += end + 2
		}
	}
	return j, name, nil
}

// quotedEnd is the index of the quote q that ends an attribute's value,
// past any actions in it ({{ x ? "a" : "b" }}), or -1.
func quotedEnd(s string, q byte) int {
	for i := 0; i < len(s); i++ {
		if strings.HasPrefix(s[i:], "{{") {
			end := actionEnd(s, i)
			if end < 0 {
				return -1
			}
			i = end - 1
			continue
		}
		if s[i] == q {
			return i
		}
	}
	return -1
}

// attr translates a :prop's value or an event's arguments; another
// attribute's value has only its actions translated.
func (g *goSyntax) attr(at int, name, val string) (string, error) {
	if strings.Contains(val, "{{") {
		sub := &goSyntax{file: g.file, src: g.src, funcs: g.funcs, helpers: g.helpers, strict: g.strict, scopes: g.scopes}
		// Actions in a value: translated in place, as in text.
		var b strings.Builder
		for i := 0; i < len(val); {
			if strings.HasPrefix(val[i:], "{{") {
				end := actionEnd(val, i)
				if end < 0 {
					b.WriteString(val[i:])
					break
				}
				s, err := sub.action(at+i, val[i:end])
				if err != nil {
					return "", err
				}
				b.WriteString(s)
				i = end
				continue
			}
			b.WriteByte(val[i])
			i++
		}
		g.scopes = sub.scopes
		return b.String(), nil
	}
	switch {
	case strings.HasPrefix(name, ":") && !strings.HasPrefix(name, "::") || name == "v-bind":
		// In a "…" value, 'text' is a string, as in a Vue template.
		if goVal := singleQuoted(val); goVal != val && g.isGo(goVal) {
			val = goVal
		}
		if !g.isGo(val) {
			return val, nil
		}
		s, err := g.exprString(at, val, false)
		if err != nil {
			return "", err
		}
		return s, nil
	case strings.HasPrefix(name, "@") || strings.HasPrefix(name, "lv:"):
		return g.eventArgs(at, val)
	}
	return val, nil
}

// eventArgs translates the Go arguments of a handler call such as
// Act(row.URL, 1); the template language's (.URL, $x, 'js') stay.
func (g *goSyntax) eventArgs(at int, val string) (string, error) {
	open := strings.IndexByte(val, '(')
	if open < 0 || !strings.HasSuffix(strings.TrimSpace(val), ")") {
		return val, nil
	}
	inner := strings.TrimSpace(val)
	inner = inner[open+1 : len(inner)-1]
	if strings.TrimSpace(inner) == "" {
		return val, nil
	}
	args := splitTop(inner, ',')
	changed := false
	for i, a := range args {
		a = strings.TrimSpace(a)
		if !g.isGo(a) {
			continue
		}
		s, err := g.exprString(at, a, true)
		if err != nil {
			return "", err
		}
		if s != a {
			args[i], changed = s, true
		}
	}
	if !changed {
		return val, nil
	}
	for i := range args {
		args[i] = strings.TrimSpace(args[i])
	}
	return val[:open+1] + strings.Join(args, ", ") + ")", nil
}

var (
	goFor    = regexp.MustCompile(`^for\s+(?:([A-Za-z_]\w*)\s*(?:,\s*([A-Za-z_]\w*)\s*)?:=\s*)?range\s+(.+)$`)
	goAssign = regexp.MustCompile(`^([A-Za-z_]\w*)\s*(:=|=)\s*(.+)$`)
	goWith   = regexp.MustCompile(`^([A-Za-z_]\w*)\s*:=\s*(.+)$`)
	tmplVars = regexp.MustCompile(`^\$(\w*)\s*(?:,\s*\$(\w*)\s*)?:?=`)
)

// action translates one {{…}}.
func (g *goSyntax) action(at int, a string) (string, error) {
	body := a[2 : len(a)-2]
	left, right := "", ""
	if strings.HasPrefix(body, "- ") || strings.HasPrefix(body, "-\t") || strings.HasPrefix(body, "-\n") {
		left, body = "- ", body[2:]
	}
	if strings.HasSuffix(body, " -") || strings.HasSuffix(body, "\t-") || strings.HasSuffix(body, "\n-") {
		right, body = " -", body[:len(body)-2]
	}
	t := strings.TrimSpace(body)
	wrap := func(s string) string { return "{{" + left + s + right + "}}" }
	if t == "" || strings.HasPrefix(t, "/*") {
		return a, nil
	}
	word, rest := t, ""
	if k := strings.IndexAny(t, " \t\r\n("); k >= 0 {
		word, rest = t[:k], strings.TrimSpace(t[k:])
	}
	switch word {
	case "end":
		g.pop()
		return a, nil
	case "break", "continue", "template":
		return a, nil
	case "define", "block":
		g.push(nil)
		return a, nil
	case "else":
		w, r := rest, ""
		if k := strings.IndexAny(rest, " \t\r\n"); k >= 0 {
			w, r = rest[:k], strings.TrimSpace(rest[k:])
		}
		switch w {
		case "if":
			c, err := g.cond(at, r)
			if err != nil {
				return "", err
			}
			return wrap("else if " + c), nil
		case "with":
			c, err := g.with(at, r)
			if err != nil {
				return "", err
			}
			return wrap("else with " + c), nil
		}
		return a, nil
	case "if":
		g.push(g.root())
		c, err := g.cond(at, rest)
		if err != nil {
			return "", err
		}
		return wrap("if " + c), nil
	case "with":
		g.push(g.root())
		c, err := g.with(at, rest)
		if err != nil {
			return "", err
		}
		return wrap("with " + c), nil
	case "range":
		g.push(g.root())
		if m := tmplVars.FindStringSubmatch(rest); m != nil {
			for _, v := range m[1:] {
				if v != "" {
					g.declare(v, nil)
				}
			}
		}
		return a, nil
	case "for":
		g.push(g.root())
		s, err := g.forRange(at, t)
		if err != nil {
			return "", err
		}
		return wrap(s), nil
	}
	if strings.HasPrefix(t, "$") {
		if m := tmplVars.FindStringSubmatch(t); m != nil && strings.Contains(t, ":=") {
			g.declare(m[1], nil)
		}
		return a, nil
	}
	if m := goAssign.FindStringSubmatch(t); m != nil && !strings.HasPrefix(m[3], "=") && g.isGo(m[3]) {
		if m[2] == "=" && !g.inScope(m[1]) {
			return "", g.errorf(at, "{{%s}}: %s isn't a variable declared with :=", t, m[1])
		}
		s, err := g.exprString(at, m[3], false)
		if err != nil {
			return "", err
		}
		if m[2] == ":=" {
			g.declare(m[1], g.typeOfString(m[3]))
		}
		return wrap("$" + m[1] + " " + m[2] + " " + s), nil
	}
	if !g.isGo(t) {
		if err := g.neither(at, t); err != nil {
			return "", err
		}
		return a, nil
	}
	// An output a ? b : c draws one side only, so the other may be nil.
	if c, x, y, ok := splitTernary(t); ok {
		cs, err := g.exprString(at, c, false)
		if err != nil {
			return "", err
		}
		xs, err := g.action(at, "{{"+x+"}}")
		if err != nil {
			return "", err
		}
		ys, err := g.action(at, "{{"+y+"}}")
		if err != nil {
			return "", err
		}
		return "{{" + left + "if " + cs + "}}" + xs + "{{else}}" + ys + "{{end" + right + "}}", nil
	}
	s, err := g.exprString(at, t, false)
	if err != nil {
		return "", err
	}
	return wrap(s), nil
}

// cond is an if's condition.
func (g *goSyntax) cond(at int, c string) (string, error) {
	if !g.isGo(c) {
		return c, nil
	}
	return g.exprString(at, c, false)
}

// with is a with's pipeline, which may declare a variable (v := x).
func (g *goSyntax) with(at int, w string) (string, error) {
	if m := goWith.FindStringSubmatch(w); m != nil && g.isGo(m[2]) {
		s, err := g.exprString(at, m[2], false)
		if err != nil {
			return "", err
		}
		g.declare(m[1], g.typeOfString(m[2]))
		return "$" + m[1] + " := " + s, nil
	}
	if strings.HasPrefix(w, "$") {
		if m := tmplVars.FindStringSubmatch(w); m != nil {
			g.declare(m[1], nil)
		}
	}
	return g.cond(at, w)
}

// forRange translates a Go range loop. As in Go, one variable is the
// index (or key) of a slice, array, string or map, and the value of an
// int, a func or a channel; it is the index when the type isn't known.
func (g *goSyntax) forRange(at int, t string) (string, error) {
	m := goFor.FindStringSubmatch(t)
	if m == nil {
		return "", g.errorf(at, "{{%s}}: a template loop is for k, v := range x (or for v := range x, for range x)", t)
	}
	k, v, x := m[1], m[2], strings.TrimSpace(m[3])
	xs, err := g.exprString(at, x, false)
	if err != nil {
		return "", err
	}
	typ := g.typeOfString(x)
	key, elem := rangeTypes(typ)
	switch {
	case k == "" && v == "":
		return "range " + xs, nil
	case v == "":
		if byValue(typ, x) {
			g.declare(k, elem)
			return "range $" + k + " := " + xs, nil
		}
		g.declare(k, key)
		return "range $" + k + ", $_ := " + xs, nil
	case k == "_" && v == "_":
		return "range " + xs, nil
	case k == "_":
		g.declare(v, elem)
		return "range $" + v + " := " + xs, nil
	case v == "_":
		g.declare(k, key)
		return "range $" + k + ", $_ := " + xs, nil
	}
	g.declare(k, key)
	g.declare(v, elem)
	return "range $" + k + ", $" + v + " := " + xs, nil
}

// byValue says a one-variable range over x gives values, not indexes.
func byValue(t reflect.Type, x string) bool {
	if t == nil {
		_, err := strconv.Atoi(x)
		return err == nil
	}
	switch t.Kind() {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Func, reflect.Chan:
		return true
	}
	return false
}

func rangeTypes(t reflect.Type) (key, elem reflect.Type) {
	if t == nil {
		return nil, nil
	}
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	switch t.Kind() {
	case reflect.Slice, reflect.Array:
		return reflect.TypeOf(0), t.Elem()
	case reflect.Map:
		return t.Key(), t.Elem()
	case reflect.Chan:
		return nil, t.Elem()
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return nil, t
	case reflect.Func:
		if t.NumIn() == 1 && t.In(0).Kind() == reflect.Func {
			y := t.In(0)
			switch y.NumIn() {
			case 1:
				return nil, y.In(0)
			case 2:
				return y.In(0), y.In(1)
			}
		}
	}
	return nil, nil
}

func (g *goSyntax) push(root reflect.Type) {
	g.scopes = append(g.scopes, goScope{vars: map[string]reflect.Type{}, root: root})
}

func (g *goSyntax) pop() {
	if len(g.scopes) > 1 {
		g.scopes = g.scopes[:len(g.scopes)-1]
	}
}

func (g *goSyntax) root() reflect.Type { return g.scopes[len(g.scopes)-1].root }

func (g *goSyntax) declare(name string, t reflect.Type) {
	if name != "" && name != "_" {
		g.scopes[len(g.scopes)-1].vars[name] = t
	}
}

func (g *goSyntax) lookup(name string) (reflect.Type, bool) {
	for i := len(g.scopes) - 1; i >= 0; i-- {
		if t, ok := g.scopes[i].vars[name]; ok {
			return t, true
		}
	}
	return nil, false
}

func (g *goSyntax) inScope(name string) bool { _, ok := g.lookup(name); return ok }

// neither reports an action that is no Go expression and doesn't parse
// in the template language either, with Go's reason, when it reads as
// Go (a bare name first): {{ X ? "a" : "<newline>b" }} would otherwise
// fail later as function "X" not defined.
func (g *goSyntax) neither(at int, t string) error {
	trimmed := strings.TrimSpace(t)
	if trimmed == "" || trimmed[0] < 'A' || trimmed[0] > 'Z' {
		return nil
	}
	tr := parse.New("check")
	tr.Mode = parse.SkipFuncCheck
	if _, err := tr.Parse("{{"+t+"}}", "{{", "}}", map[string]*parse.Tree{}); err == nil {
		return nil
	}
	_, err := parser.ParseExpr(trimmed)
	if c, x, y, ok := splitTernary(trimmed); ok {
		for _, part := range []string{c, x, y} {
			if _, e := parser.ParseExpr(strings.TrimSpace(part)); e != nil {
				err = e
				break
			}
		}
	}
	if err == nil {
		return nil
	}
	msg := err.Error()
	if i := strings.Index(msg, ": "); i >= 0 && strings.HasPrefix(msg, "1:") {
		msg = msg[i+2:]
	}
	if strings.Contains(trimmed, "\n") && strings.Contains(msg, "string") {
		msg += " (a string can't span lines: did a formatter wrap it?)"
	}
	short := trimmed
	if len(short) > 40 {
		short = short[:40] + "…"
	}
	return g.errorf(at, "{{ %s }}: %s", strings.ReplaceAll(short, "\n", " "), msg)
}

// isGo says s is Go syntax rather than the template language's.
func (g *goSyntax) isGo(s string) bool {
	s = strings.TrimSpace(s)
	if s == "" || s[0] == '.' || s[0] == '$' {
		return false
	}
	if c, x, y, ok := splitTernary(s); ok {
		return g.isGo(c) && (g.isGo(x) || isLiteral(x)) && (g.isGo(y) || isLiteral(y))
	}
	if spacedSelector(s) {
		return false
	}
	_, err := parser.ParseExpr(mapLiteral(s))
	return err == nil
}

// mapLiteral reads a bare {k: v, …} as Go's map[string]any{…}: a
// template's map literal, as :class takes.
func mapLiteral(s string) string {
	if t := strings.TrimSpace(s); strings.HasPrefix(t, "{") && strings.HasSuffix(t, "}") {
		return "map[string]any" + t
	}
	return s
}

// spacedSelector says s has a .Name after a space, outside quotes: the
// template language's argument (tick .V), which Go would read as tick.V.
func spacedSelector(s string) bool {
	var quote byte
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case quote != 0:
			if c == '\\' && quote != '`' {
				i++
			} else if c == quote {
				quote = 0
			}
		case c == '"' || c == '\'' || c == '`':
			quote = c
		case c == '.' && i > 0 && (s[i-1] == ' ' || s[i-1] == '\t' || s[i-1] == '\n' || s[i-1] == '('):
			return true
		}
	}
	return false
}

func isLiteral(s string) bool {
	e, err := parser.ParseExpr(strings.TrimSpace(s))
	_, ok := e.(*ast.BasicLit)
	return err == nil && ok
}

// splitTernary splits c ? x : y at its top level.
func splitTernary(s string) (c, x, y string, ok bool) {
	depth, q, colon, nest := 0, -1, -1, 0
	var quote byte
	for i := 0; i < len(s); i++ {
		ch := s[i]
		switch {
		case quote != 0:
			if ch == '\\' && quote != '`' {
				i++
			} else if ch == quote {
				quote = 0
			}
		case ch == '"' || ch == '\'' || ch == '`':
			quote = ch
		case ch == '(' || ch == '[' || ch == '{':
			depth++
		case ch == ')' || ch == ']' || ch == '}':
			depth--
		case depth == 0 && ch == '?':
			if q < 0 {
				q = i
			} else {
				nest++
			}
		case depth == 0 && ch == ':' && q >= 0 && (i+1 >= len(s) || s[i+1] != '='):
			if nest > 0 {
				nest--
			} else if colon < 0 {
				colon = i
			}
		}
	}
	if q < 0 || colon < 0 {
		return "", "", "", false
	}
	return strings.TrimSpace(s[:q]), strings.TrimSpace(s[q+1 : colon]), strings.TrimSpace(s[colon+1:]), true
}

// exprString translates a Go expression; arg asks for it as an argument
// (an operand: parenthesized unless it is one already).
func (g *goSyntax) exprString(at int, s string, arg bool) (string, error) {
	s = strings.TrimSpace(s)
	if c, x, y, ok := splitTernary(s); ok {
		parts := make([]string, 3)
		for i, p := range []string{c, x, y} {
			t, err := g.exprString(at, p, true)
			if err != nil {
				return "", err
			}
			parts[i] = t
		}
		out := "lvIf " + strings.Join(parts, " ")
		if arg {
			out = "(" + out + ")"
		}
		return out, nil
	}
	if !g.isGo(s) {
		if arg && strings.ContainsAny(s, " \t") && !strings.HasPrefix(s, "(") {
			return "(" + s + ")", nil
		}
		return s, nil
	}
	e, err := parser.ParseExpr(mapLiteral(s))
	if err != nil {
		return "", g.errorf(at, "%s: %v", s, err)
	}
	out, atom, err := g.expr(e)
	if err != nil {
		return "", g.errorf(at, "{{%s}}: %v", s, err)
	}
	if arg && !atom {
		out = "(" + out + ")"
	}
	return out, nil
}

// expr translates e. atom says the result is an operand as it is.
func (g *goSyntax) expr(e ast.Expr) (string, bool, error) {
	switch e := e.(type) {
	case *ast.Ident:
		switch e.Name {
		case "true", "false", "nil":
			return e.Name, true, nil
		case "_":
			return "", false, fmt.Errorf("_ can't be read")
		}
		if _, ok := g.lookup(e.Name); ok {
			return "$" + e.Name, true, nil
		}
		if h, ok := g.helper(e.Name); ok {
			return g.helperValue(e.Name, h)
		}
		if !exportedName(e.Name) {
			return e.Name, false, nil
		}
		if err := g.member(g.root(), e.Name); err != nil {
			return "", false, err
		}
		return "$." + e.Name, true, nil
	case *ast.BasicLit:
		if e.Kind == token.IMAG {
			return "", false, fmt.Errorf("complex numbers aren't supported")
		}
		return e.Value, true, nil
	case *ast.ParenExpr:
		s, atom, err := g.expr(e.X)
		if err != nil || atom {
			return s, atom, err
		}
		return "(" + s + ")", true, nil
	case *ast.StarExpr:
		return g.expr(e.X) // templates follow pointers themselves
	case *ast.SelectorExpr:
		if name, h, ok := g.qualified(e); ok {
			return g.helperValue(name, h)
		}
		x, atom, err := g.expr(e.X)
		if err != nil {
			return "", false, err
		}
		if err := g.member(g.typeOf(e.X), e.Sel.Name); err != nil {
			return "", false, err
		}
		if !atom || !isChain(x) {
			x = "(" + x + ")"
		}
		return x + "." + e.Sel.Name, true, nil
	case *ast.CallExpr:
		return g.call(e)
	case *ast.IndexExpr:
		x, err := g.operand(e.X)
		if err != nil {
			return "", false, err
		}
		k, err := g.operand(e.Index)
		if err != nil {
			return "", false, err
		}
		return "index " + x + " " + k, false, nil
	case *ast.SliceExpr:
		x, err := g.operand(e.X)
		if err != nil {
			return "", false, err
		}
		parts := []string{"slice", x}
		lo := "0"
		if e.Low != nil {
			if lo, err = g.operand(e.Low); err != nil {
				return "", false, err
			}
		}
		if e.High != nil || e.Max != nil {
			parts = append(parts, lo)
			if e.High == nil {
				return "", false, fmt.Errorf("a 3-index slice needs its middle index")
			}
			h, err := g.operand(e.High)
			if err != nil {
				return "", false, err
			}
			parts = append(parts, h)
			if e.Max != nil {
				m, err := g.operand(e.Max)
				if err != nil {
					return "", false, err
				}
				parts = append(parts, m)
			}
		} else if e.Low != nil {
			parts = append(parts, lo)
		}
		return strings.Join(parts, " "), false, nil
	case *ast.UnaryExpr:
		x, err := g.operand(e.X)
		if err != nil {
			return "", false, err
		}
		switch e.Op {
		case token.NOT:
			return "not " + x, false, nil
		case token.SUB:
			return "lvNeg " + x, false, nil
		case token.ADD:
			return x, true, nil
		}
		return "", false, fmt.Errorf("the %s operator isn't supported in a template", e.Op)
	case *ast.BinaryExpr:
		return g.binary(e)
	case *ast.CompositeLit:
		if m, ok := e.Type.(*ast.MapType); ok && types.ExprString(m) == "map[string]any" {
			return g.mapLit(e)
		}
	}
	return "", false, fmt.Errorf("%s isn't supported in a template; compute it in Go, in a method", nodeKind(e))
}

// mapLit translates {k: v, …} into dict k v ….
func (g *goSyntax) mapLit(e *ast.CompositeLit) (string, bool, error) {
	parts := []string{"dict"}
	for _, el := range e.Elts {
		kv, ok := el.(*ast.KeyValueExpr)
		if !ok {
			return "", false, fmt.Errorf("a map literal holds key: value pairs")
		}
		k, err := g.operand(kv.Key)
		if err != nil {
			return "", false, err
		}
		v, err := g.operand(kv.Value)
		if err != nil {
			return "", false, err
		}
		parts = append(parts, k, v)
	}
	return strings.Join(parts, " "), false, nil
}

func nodeKind(e ast.Expr) string {
	switch e.(type) {
	case *ast.FuncLit:
		return "a function literal"
	case *ast.CompositeLit:
		return "a composite literal"
	case *ast.TypeAssertExpr:
		return "a type assertion"
	case *ast.KeyValueExpr:
		return "a key: value pair"
	}
	return fmt.Sprintf("%T", e)
}

// isChain says x is a field chain ($.A.B, $v.C) that a selector extends.
func isChain(x string) bool { return strings.HasPrefix(x, "$") && !strings.ContainsAny(x, " ()") }

func (g *goSyntax) operand(e ast.Expr) (string, error) {
	s, atom, err := g.expr(e)
	if err != nil {
		return "", err
	}
	if !atom {
		s = "(" + s + ")"
	}
	return s, nil
}

func (g *goSyntax) args(list []ast.Expr) (string, error) {
	var b strings.Builder
	for _, a := range list {
		s, err := g.operand(a)
		if err != nil {
			return "", err
		}
		b.WriteString(" " + s)
	}
	return b.String(), nil
}

func (g *goSyntax) call(e *ast.CallExpr) (string, bool, error) {
	if e.Ellipsis.IsValid() {
		return "", false, fmt.Errorf("... isn't supported in a template")
	}
	args, err := g.args(e.Args)
	if err != nil {
		return "", false, err
	}
	if name, h, ok := g.calledHelper(e.Fun); ok {
		if h.value {
			return "", false, fmt.Errorf("%s is a value, not a function: write %s", name, name)
		}
		if err := helperArgs(name, h, len(e.Args)); err != nil {
			return "", false, err
		}
		if args == "" {
			return h.fn, true, nil
		}
		return h.fn + args, false, nil
	}
	switch f := e.Fun.(type) {
	case *ast.Ident:
		if _, ok := g.lookup(f.Name); ok {
			return "call $" + f.Name + args, false, nil
		}
		if !exportedName(f.Name) {
			return f.Name + args, false, nil
		}
		if err := g.member(g.root(), f.Name); err != nil {
			return "", false, err
		}
		if args == "" {
			return "$." + f.Name, true, nil
		}
		return "$." + f.Name + args, false, nil
	case *ast.SelectorExpr:
		x, atom, err := g.expr(f.X)
		if err != nil {
			return "", false, err
		}
		if err := g.member(g.typeOf(f.X), f.Sel.Name); err != nil {
			return "", false, err
		}
		if !atom || !isChain(x) {
			x = "(" + x + ")"
		}
		if args == "" {
			return x + "." + f.Sel.Name, true, nil
		}
		return x + "." + f.Sel.Name + args, false, nil
	}
	return "", false, fmt.Errorf("only a function, a method or a func variable can be called in a template")
}

func (g *goSyntax) binary(e *ast.BinaryExpr) (string, bool, error) {
	op := map[token.Token]string{
		token.EQL: "eq", token.NEQ: "ne", token.LSS: "lt", token.LEQ: "le", token.GTR: "gt", token.GEQ: "ge",
		token.ADD: "lvAdd", token.SUB: "lvSub", token.MUL: "lvMul", token.QUO: "lvDiv", token.REM: "lvMod",
	}
	switch e.Op {
	case token.LAND, token.LOR:
		// a && b && c is one and, which stops at the first false.
		var parts []string
		var flat func(x ast.Expr) error
		flat = func(x ast.Expr) error {
			if b, ok := x.(*ast.BinaryExpr); ok && b.Op == e.Op {
				if err := flat(b.X); err != nil {
					return err
				}
				return flat(b.Y)
			}
			s, err := g.operand(x)
			parts = append(parts, s)
			return err
		}
		if err := flat(e); err != nil {
			return "", false, err
		}
		name := "and"
		if e.Op == token.LOR {
			name = "or"
		}
		return name + " " + strings.Join(parts, " "), false, nil
	case token.OR:
		// x | f y is the template language's pipe.
		x, _, err := g.expr(e.X)
		if err != nil {
			return "", false, err
		}
		var cmd string
		switch f := e.Y.(type) {
		case *ast.Ident:
			if !g.funcs[f.Name] {
				return "", false, fmt.Errorf("%s isn't a template function, so it can't take a pipe", f.Name)
			}
			cmd = f.Name
		case *ast.CallExpr:
			id, ok := f.Fun.(*ast.Ident)
			if !ok || !g.funcs[id.Name] {
				return "", false, fmt.Errorf("a pipe goes into a template function, as x | printf(\"%%q\")")
			}
			args, err := g.args(f.Args)
			if err != nil {
				return "", false, err
			}
			cmd = id.Name + args
		default:
			return "", false, fmt.Errorf("a pipe goes into a template function")
		}
		return x + " | " + cmd, false, nil
	}
	name, ok := op[e.Op]
	if !ok {
		return "", false, fmt.Errorf("the %s operator isn't supported in a template", e.Op)
	}
	x, err := g.operand(e.X)
	if err != nil {
		return "", false, err
	}
	y, err := g.operand(e.Y)
	if err != nil {
		return "", false, err
	}
	return name + " " + x + " " + y, false, nil
}

// member checks that t, when it is known, has the field or method name.
func (g *goSyntax) member(t reflect.Type, name string) error {
	if !g.strict || t == nil || memberType(t, name) != nil {
		return nil
	}
	base := t
	for base.Kind() == reflect.Pointer {
		base = base.Elem()
	}
	if base.Kind() == reflect.Interface || base.Kind() == reflect.Map {
		return nil // known only when it runs
	}
	var names []string
	seen := map[string]bool{}
	for _, typ := range []reflect.Type{base, reflect.PointerTo(base)} {
		for i := 0; i < typ.NumMethod(); i++ {
			if n := typ.Method(i).Name; !seen[n] {
				seen[n] = true
				names = append(names, n)
			}
		}
	}
	if base.Kind() == reflect.Struct {
		for _, f := range reflect.VisibleFields(base) {
			if f.IsExported() && !seen[f.Name] {
				seen[f.Name] = true
				names = append(names, f.Name)
			}
		}
	}
	return fmt.Errorf("%s has no field or method %s%s", base.Name(), name, didYouMean(name, names))
}

// exportedName says a bare name is the data's: an exported field or
// method. Another is a variable, or a template function: templates
// can't read unexported fields.
func exportedName(n string) bool { return n != "" && n[0] >= 'A' && n[0] <= 'Z' }

// rootHas says the data's type has the field or method name.
func (g *goSyntax) rootHas(name string) bool {
	return memberType(g.root(), name) != nil
}

// memberType is the type of t's field or method name (a method's
// first result), or nil.
func memberType(t reflect.Type, name string) reflect.Type {
	if t == nil {
		return nil
	}
	for _, typ := range []reflect.Type{t, reflect.PointerTo(t)} {
		if m, ok := typ.MethodByName(name); ok {
			if m.Type.NumOut() > 0 {
				return m.Type.Out(0)
			}
			return reflect.TypeOf(struct{}{})
		}
	}
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	if t.Kind() == reflect.Struct {
		if f, ok := t.FieldByName(name); ok {
			return stateValueType(f.Type)
		}
	}
	return nil
}

// stateValueType is a State's value type, which templates read it as.
func stateValueType(t reflect.Type) reflect.Type {
	if t.Kind() == reflect.Struct && strings.HasPrefix(t.Name(), "State[") {
		if m, ok := t.MethodByName("Get"); ok && m.Type.NumOut() == 1 {
			return m.Type.Out(0)
		}
	}
	return t
}

// typeOfString is the type of a Go expression, as far as it is known.
func (g *goSyntax) typeOfString(s string) reflect.Type {
	if _, _, _, ok := splitTernary(s); ok {
		return nil
	}
	e, err := parser.ParseExpr(strings.TrimSpace(s))
	if err != nil {
		return nil
	}
	return g.typeOf(e)
}

func (g *goSyntax) typeOf(e ast.Expr) reflect.Type {
	switch e := e.(type) {
	case *ast.Ident:
		if t, ok := g.lookup(e.Name); ok {
			return t
		}
		return memberType(g.root(), e.Name)
	case *ast.ParenExpr:
		return g.typeOf(e.X)
	case *ast.StarExpr:
		return g.typeOf(e.X)
	case *ast.SelectorExpr:
		return memberType(g.typeOf(e.X), e.Sel.Name)
	case *ast.CallExpr:
		switch f := e.Fun.(type) {
		case *ast.Ident:
			if _, ok := g.lookup(f.Name); !ok {
				return memberType(g.root(), f.Name)
			}
		case *ast.SelectorExpr:
			return memberType(g.typeOf(f.X), f.Sel.Name)
		}
	case *ast.IndexExpr:
		_, elem := rangeTypes(g.typeOf(e.X))
		return elem
	case *ast.SliceExpr:
		return g.typeOf(e.X)
	case *ast.BasicLit:
		if e.Kind == token.INT {
			return reflect.TypeOf(0)
		}
	}
	return nil
}

// The arithmetic Go syntax's operators call.

func lvArith(op string) func(a, b any) (any, error) {
	return func(a, b any) (any, error) {
		x, y := reflect.ValueOf(a), reflect.ValueOf(b)
		for x.Kind() == reflect.Pointer && !x.IsNil() {
			x = x.Elem()
		}
		for y.Kind() == reflect.Pointer && !y.IsNil() {
			y = y.Elem()
		}
		kind := func(v reflect.Value) string {
			switch v.Kind() {
			case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
				return "int"
			case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
				return "uint"
			case reflect.Float32, reflect.Float64:
				return "float"
			case reflect.String:
				return "string"
			}
			return ""
		}
		kx, ky := kind(x), kind(y)
		switch {
		case kx == "string" && ky == "string":
			if op != "+" {
				return nil, fmt.Errorf("strings take + only, not %s", op)
			}
			return x.String() + y.String(), nil
		case kx == "" || ky == "" || kx == "string" || ky == "string":
			return nil, fmt.Errorf("can't compute %T %s %T", a, op, b)
		case kx == "float" || ky == "float":
			f := func(v reflect.Value) float64 {
				switch kind(v) {
				case "int":
					return float64(v.Int())
				case "uint":
					return float64(v.Uint())
				}
				return v.Float()
			}
			p, q := f(x), f(y)
			switch op {
			case "+":
				return p + q, nil
			case "-":
				return p - q, nil
			case "*":
				return p * q, nil
			case "/":
				return p / q, nil
			}
			return nil, fmt.Errorf("%% is for integers")
		}
		i := func(v reflect.Value) int64 {
			if kind(v) == "uint" {
				return int64(v.Uint())
			}
			return v.Int()
		}
		p, q := i(x), i(y)
		if (op == "/" || op == "%") && q == 0 {
			return nil, fmt.Errorf("division by zero")
		}
		var r int64
		switch op {
		case "+":
			r = p + q
		case "-":
			r = p - q
		case "*":
			r = p * q
		case "/":
			r = p / q
		case "%":
			r = p % q
		}
		return int(r), nil
	}
}

func lvNeg(a any) (any, error) { return lvArith("-")(0, a) }

// lvIf is a ? b : c where both sides were computed (a prop's value).
func lvIf(c, a, b any) any {
	if t, _ := template.IsTrue(c); t {
		return a
	}
	return b
}

var goSyntaxFuncs = map[string]any{
	"lvAdd": lvArith("+"), "lvSub": lvArith("-"), "lvMul": lvArith("*"), "lvDiv": lvArith("/"), "lvMod": lvArith("%"),
	"lvNeg": lvNeg, "lvIf": lvIf,
}

// singleQuoted turns the 'text' strings of a Go expression into "text":
// a :prop value in double quotes can't hold a double-quoted string.
func singleQuoted(s string) string {
	if !strings.Contains(s, "'") {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch c {
		case '"', '`':
			end := strings.IndexByte(s[i+1:], c)
			if end < 0 {
				return s
			}
			b.WriteString(s[i : i+end+2])
			i += end + 1
		case '\'':
			end := strings.IndexByte(s[i+1:], '\'')
			if end < 0 {
				return s
			}
			b.WriteString(strconv.Quote(s[i+1 : i+1+end]))
			i += end + 1
		default:
			b.WriteByte(c)
		}
	}
	return b.String()
}

// rawStrings writes the "…" strings of a template expression as `…`,
// so it fits in a double-quoted attribute.
func rawStrings(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] != '"' {
			b.WriteByte(s[i])
			continue
		}
		j := i + 1
		for j < len(s) && s[j] != '"' {
			if s[j] == '\\' {
				j++
			}
			j++
		}
		if j >= len(s) {
			b.WriteString(s[i:])
			break
		}
		v, err := strconv.Unquote(s[i : j+1])
		if err != nil || strings.ContainsAny(v, "`\r") {
			b.WriteString(s[i : j+1])
		} else {
			b.WriteString("`" + v + "`")
		}
		i = j
	}
	return b.String()
}

// isGoName reports whether s is a Go identifier.
func isGoName(s string) bool {
	for i, c := range s {
		if c != '_' && !unicode.IsLetter(c) && (i == 0 || !unicode.IsDigit(c)) {
			return false
		}
	}
	return s != ""
}

// helper is the imported helper name, unless a variable hides it.
func (g *goSyntax) helper(name string) (importedHelper, bool) {
	if g.helpers == nil {
		return importedHelper{}, false
	}
	if _, ok := g.lookup(name); ok {
		return importedHelper{}, false
	}
	h, ok := g.helpers[name]
	return h, ok
}

// qualified is a helper read through its namespace or enum type:
// format.Date, Tone.Success.
func (g *goSyntax) qualified(e *ast.SelectorExpr) (string, importedHelper, bool) {
	if g.helpers == nil {
		return "", importedHelper{}, false
	}
	name, first := e.Sel.Name, ast.Expr(e.X)
	for {
		if s, ok := first.(*ast.SelectorExpr); ok {
			name, first = s.Sel.Name+"."+name, s.X
			continue
		}
		break
	}
	id, ok := first.(*ast.Ident)
	if !ok {
		return "", importedHelper{}, false
	}
	if _, ok := g.lookup(id.Name); ok {
		return "", importedHelper{}, false
	}
	name = id.Name + "." + name
	if h, ok := g.helpers[name]; ok {
		return name, h, true
	}
	return "", importedHelper{}, false
}

func (g *goSyntax) calledHelper(fun ast.Expr) (string, importedHelper, bool) {
	switch f := fun.(type) {
	case *ast.Ident:
		h, ok := g.helper(f.Name)
		return f.Name, h, ok
	case *ast.SelectorExpr:
		return g.qualified(f)
	}
	return "", importedHelper{}, false
}

// helperValue is a helper read without a call: a constant or variable.
func (g *goSyntax) helperValue(name string, h importedHelper) (string, bool, error) {
	if !h.value {
		if h.typ.NumIn() == 0 {
			return h.fn, true, nil
		}
		return "", false, fmt.Errorf("%s is a function: call it, %s(…)", name, name)
	}
	return h.fn, true, nil
}

func helperArgs(name string, h importedHelper, n int) error {
	t := h.typ
	want := t.NumIn()
	if t.IsVariadic() {
		if n < want-1 {
			return fmt.Errorf("%s takes at least %d arguments, given %d", name, want-1, n)
		}
		return nil
	}
	if n != want {
		return fmt.Errorf("%s takes %d arguments, given %d", name, want, n)
	}
	return nil
}
