package live

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"

	"github.com/liveforge/laravel-go-liveview/internal/pagescript"
)

// Page scripts: client first, the server when needed (#147). A page's
// <script setup> may declare browser state and functions, as Vue's:
//
//	<script setup>
//	  const open = ref(false)
//	  const title = computed(() => editing.value ? "Edit level" : "Add level")
//	  function add() { open.value = true }
//	  async function save(form) { if (!(await Save(form))) open.value = false }
//	</script>
//
//	<Button @click="add">Add</Button>
//	<p :if="open">{{ title }}</p>
//
// Lowercase names are the browser's, Go's exported names the server's.
// The functions run in the browser, any JavaScript; calling a Go method
// (Save) is a live event. What the server draws reads the refs too: each
// is mirrored on the server, kept current by the browser ($refs), so a
// redraw never sets one back. A binding the browser can work out itself
// (text, an attribute, :class, :if, v-model) changes at once, with no
// round trip; one it can't (a component's prop, a :for) follows the
// mirror.

// refsEvent is the event a page script sends with the refs it changed.
const refsEvent = "$refs"

// refField is the prefix of a State prop's field when a ref was passed to
// it: set(prop, v) writes the ref.
const refField = "$ref:"

// pageScript is a page's script, read, and what its template asks of the
// browser.
type pageScript struct {
	file, tag string // the page's template file, and its module's tag (page:name)
	code      string
	line      int // the code's first line in the file
	sc        *pagescript.Script
	initial   map[string]any // each ref's initial value
	// bindings and handlers are the JavaScript of the template's browser
	// bindings and inline handlers, by index.
	bindings, handlers []string
	fields             []string // the page's Go fields the code reads
	calls              []string // the page's Go methods the code calls
}

// pageScripts are the parsed sets' page scripts, by page name, for the
// checks Page makes once the page's type is known.
var pageScripts sync.Map // *template.Template -> map[string]*pageScript

func newPageScript(file, name, code string, line int) (*pageScript, error) {
	sc, err := pagescript.Parse(code)
	if err != nil {
		return nil, fmt.Errorf("%s:%d: <script setup>: %v", file, line, err)
	}
	ps := &pageScript{file: file, tag: "page:" + name, code: code, line: line, sc: sc, initial: map[string]any{}}
	for _, d := range sc.Decls {
		at := line + d.Line - 1
		switch d.Kind {
		case pagescript.Ref:
			v, err := jsLiteral(d.Expr)
			if err != nil {
				return nil, fmt.Errorf("%s:%d: const %s = ref(%s): the server draws the first paint with its value, so it starts as a literal (false, 0, \"\", null, [], {…}): %v", file, at, d.Name, d.Expr, err)
			}
			ps.initial[d.Name] = v
		}
		if d.Name[0] >= 'A' && d.Name[0] <= 'Z' {
			return nil, fmt.Errorf("%s:%d: %s: a page script's names are lowercase (the browser's); an exported name is Go's", file, at, d.Name)
		}
	}
	seen := map[string]bool{}
	for _, u := range sc.Uses {
		if seen[u.Name] {
			continue
		}
		seen[u.Name] = true
		if u.Call {
			ps.calls = append(ps.calls, u.Name)
		} else {
			ps.fields = append(ps.fields, u.Name)
		}
	}
	sort.Strings(ps.calls)
	sort.Strings(ps.fields)
	return ps, nil
}

func (ps *pageScript) kind(name string) pagescript.Kind {
	if d := ps.sc.Decl(name); d != nil {
		return d.Kind
	}
	return ""
}

// isValue reports whether name is a ref or computed: a value the
// template reads.
func (ps *pageScript) isValue(name string) bool {
	k := ps.kind(name)
	return k == pagescript.Ref || k == pagescript.Computed
}

// The template.

// refToken is a script value's name in Go syntax, before it becomes the
// read of the mirror (lvRef).
const refToken = "__lvref_"

var refTokenRe = regexp.MustCompile(`\b` + refToken + `([A-Za-z_$][\w$]*)`)

// serverExpr is a template expression with the script's values in it
// made reads of the mirror; a computed is its expression, so the server
// draws it too.
func (ps *pageScript) serverExpr(expr string, depth int) (string, error) {
	if depth > 16 {
		return "", fmt.Errorf("computed values read each other in a loop")
	}
	var b strings.Builder
	last := 0
	for _, r := range pagescript.ExprIdents(expr) {
		name := expr[r[0]:r[1]]
		switch ps.kind(name) {
		case pagescript.Ref:
			b.WriteString(expr[last:r[0]])
			b.WriteString(refToken + name)
			last = r[1]
		case pagescript.Computed:
			d := ps.sc.Decl(name)
			if d.Expr == "" {
				return "", fmt.Errorf("computed %s has a block body, which the server can't draw: write computed(() => expression)", name)
			}
			inner, err := jsToGo(d.Expr, ps)
			if err != nil {
				return "", fmt.Errorf("computed %s: %v", name, err)
			}
			inner = ternaryCalls(inner)
			inner, err = ps.serverExpr(inner, depth+1)
			if err != nil {
				return "", err
			}
			b.WriteString(expr[last:r[0]])
			b.WriteString("(" + inner + ")")
			last = r[1]
		}
	}
	b.WriteString(expr[last:])
	return b.String(), nil
}

// readsValue reports whether expr reads a script value.
func (ps *pageScript) readsValue(expr string) bool {
	for _, n := range pagescript.Idents(expr) {
		if ps.isValue(n) {
			return true
		}
	}
	return false
}

var goOnlyRe = regexp.MustCompile(`:=|\|`)

// clientExpr is expr as JavaScript the browser runs to work out a
// binding, or "" when the browser can't: it reads something besides the
// script's values (a Go name, a function, a loop's variable).
func (ps *pageScript) clientExpr(expr string) string {
	if goOnlyRe.MatchString(expr) {
		return ""
	}
	var names []string
	used := map[string]bool{}
	for _, r := range pagescript.ExprIdents(expr) {
		name := expr[r[0]:r[1]]
		k := r[1]
		for k < len(expr) && expr[k] == ' ' {
			k++
		}
		switch {
		case name == "true" || name == "false" || name == "null" || name == "nil":
		case ps.isValue(name) && !(k < len(expr) && expr[k] == '('):
			if !used[name] {
				used[name] = true
				names = append(names, name)
			}
		default:
			return ""
		}
	}
	if len(names) == 0 {
		return ""
	}
	js := goToJS(expr)
	decl := make([]string, len(names))
	for i, n := range names {
		decl[i] = n + " = lv.u(s." + n + ")"
	}
	return "(s, lv) => { const " + strings.Join(decl, ", ") + "; return (" + js + "); }"
}

// binding adds a browser binding's JavaScript and is its index.
func (ps *pageScript) binding(js string) int {
	ps.bindings = append(ps.bindings, js)
	return len(ps.bindings) - 1
}

// goToJS is a template expression as JavaScript: Go's == is ===.
func goToJS(expr string) string {
	var b strings.Builder
	for i := 0; i < len(expr); i++ {
		c := expr[i]
		switch {
		case c == '"' || c == '\'' || c == '`':
			j := i + 1
			for j < len(expr) && expr[j] != c {
				if expr[j] == '\\' {
					j++
				}
				j++
			}
			if j >= len(expr) {
				j = len(expr) - 1
			}
			b.WriteString(expr[i : j+1])
			i = j
		case (c == '=' || c == '!') && i+1 < len(expr) && expr[i+1] == '=' && !(i+2 < len(expr) && expr[i+2] == '='):
			b.WriteString(string(c) + "==")
			i++
		case strings.HasPrefix(expr[i:], "nil") && (i == 0 || !isIdentChar(expr[i-1])) && (i+3 >= len(expr) || !isIdentChar(expr[i+3])):
			b.WriteString("null")
			i += 2
		default:
			b.WriteByte(c)
		}
	}
	return b.String()
}

func isIdentChar(c byte) bool {
	return c == '_' || c == '$' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9'
}

var jsUnsupported = regexp.MustCompile(`\?\.|\?\?|=>|\bfunction\b|\bnew\b|` + "`")

// jsToGo is a computed's JavaScript expression as Go syntax, for the
// first paint: x.value is x, === is ==, 'a' is "a".
func jsToGo(js string, ps *pageScript) (string, error) {
	if m := jsUnsupported.FindString(js); m != "" {
		return "", fmt.Errorf("%q isn't in the expressions the server draws; work it out in a function and set a ref", m)
	}
	var b strings.Builder
	for i := 0; i < len(js); i++ {
		c := js[i]
		switch {
		case c == '\'':
			j := i + 1
			var s strings.Builder
			for j < len(js) && js[j] != '\'' {
				if js[j] == '\\' && j+1 < len(js) {
					j++
				}
				s.WriteByte(js[j])
				j++
			}
			b.WriteString(strconv.Quote(s.String()))
			i = j
		case c == '"':
			j := i + 1
			for j < len(js) && js[j] != '"' {
				if js[j] == '\\' {
					j++
				}
				j++
			}
			b.WriteString(js[i : j+1])
			i = j
		case (c == '=' || c == '!') && strings.HasPrefix(js[i+1:], "=="):
			b.WriteString(string(c) + "=")
			i += 2
		case c == 'n' && strings.HasPrefix(js[i:], "null") && (i == 0 || !isIdentChar(js[i-1])) && (i+4 >= len(js) || !isIdentChar(js[i+4])):
			b.WriteString("nil")
			i += 3
		default:
			b.WriteByte(c)
		}
	}
	out := b.String()
	// x.value: the template reads refs bare.
	for _, n := range ps.sc.Names() {
		out = regexp.MustCompile(`\b`+regexp.QuoteMeta(n)+`\.value\b`).ReplaceAllString(out, n)
	}
	return out, nil
}

// handlerJS is an inline handler (@click="open = true", "count++") as
// the browser's function, or "" when it isn't one: a call, a Go name.
func (ps *pageScript) handlerJS(stmt string) (string, bool, error) {
	stmt = strings.TrimSpace(stmt)
	m := assignRe.FindStringSubmatch(stmt)
	if m == nil {
		return "", false, nil
	}
	target := m[1]
	if ps.kind(target) != pagescript.Ref {
		if ps.kind(target) == pagescript.Computed {
			return "", true, fmt.Errorf("%s is a computed value; set the refs it reads", target)
		}
		return "", false, nil
	}
	rhs := strings.TrimSpace(m[3])
	js := "s." + target + ".value " + m[2]
	if rhs != "" {
		for _, n := range pagescript.Idents(rhs) {
			if !ps.isValue(n) && n != "true" && n != "false" && n != "null" && n != "nil" && n != "$event" {
				return "", true, fmt.Errorf("%q reads %s, which the browser doesn't have; write a function in the script, or call a Go method", stmt, n)
			}
		}
		var b strings.Builder
		last := 0
		for _, r := range pagescript.ExprIdents(rhs) {
			n := rhs[r[0]:r[1]]
			if ps.isValue(n) {
				b.WriteString(rhs[last:r[0]] + "lv.u(s." + n + ")")
				last = r[1]
			}
		}
		b.WriteString(rhs[last:])
		js += " " + goToJS(b.String())
	}
	ps.handlers = append(ps.handlers, "(s, $event, lv) => { "+js+"; }")
	return handlerToken + strconv.Itoa(len(ps.handlers)-1), true, nil
}

var assignRe = regexp.MustCompile(`^([A-Za-z_$][\w$]*)\s*(\+\+|--|\+=|-=|\*=|/=|=)\s*(.*)$`)

// handlerToken names an inline handler, by index, until eventAttrs makes
// it the browser's.
const handlerToken = "__lvh_"

// rewrite readies the page's template for the script, before its Go
// syntax: the browser's bindings marked, the values read made reads of
// the mirror.
func (ps *pageScript) rewrite(src string) (string, error) {
	var out strings.Builder
	// A browser :if chain carries to the next sibling: the tag after the
	// element's end, past spaces and comments.
	var chain *ifChainState
	chainAt := -1
	for i := 0; i < len(src); {
		switch {
		case strings.HasPrefix(src[i:], "<!--"):
			k := strings.Index(src[i:], "-->")
			if k < 0 {
				out.WriteString(src[i:])
				return out.String(), nil
			}
			out.WriteString(src[i : i+k+3])
			i += k + 3
		case strings.HasPrefix(src[i:], "{{"):
			k := actionClose(src[i:])
			if k < 0 {
				out.WriteString(src[i:])
				return out.String(), nil
			}
			s, err := ps.textAction(src[i : i+k+2])
			if err != nil {
				return "", fmt.Errorf("%s:%d: %v", ps.file, line(src, i), err)
			}
			out.WriteString(s)
			i += k + 2
		case src[i] == '<' && i+1 < len(src) && isLetter(src[i+1]):
			t, err := readTag(src, i)
			if err != nil {
				out.WriteByte(src[i])
				i++
				continue
			}
			lower := strings.ToLower(t.name)
			if lower == "script" || lower == "style" || lower == "textarea" {
				end := strings.Index(strings.ToLower(src[t.end:]), "</"+lower)
				if end < 0 {
					end = len(src) - t.end
				}
				out.WriteString(src[i : t.end+end])
				i = t.end + end
				continue
			}
			var prev *ifChainState
			if chain != nil && chainAt >= 0 && chainAt <= i && blankHTML(src[chainAt:i]) == "" {
				prev = chain
			}
			s, next, err := ps.rewriteTag(src, i, t, prev)
			if err != nil {
				return "", fmt.Errorf("%s:%d: <%s>: %v", ps.file, line(src, i), t.name, err)
			}
			if next != nil {
				chain, chainAt = next, t.end
				if !t.selfClosing && !voidElements[lower] {
					if _, after, err := findClose(src, t.end, t.name); err == nil {
						chainAt = after
					}
				}
			} else if prev != nil {
				chain, chainAt = nil, -1 // the chain's :else, or its end
			}
			out.WriteString(s)
			i = t.end
		default:
			out.WriteByte(src[i])
			i++
		}
	}
	return out.String(), nil
}

// textAction is a {{…}} in the text: one that reads script values only
// is a browser binding, wrapped in <lv-t>; another reads the mirror.
func (ps *pageScript) textAction(a string) (string, error) {
	inner := strings.TrimSpace(strings.Trim(strings.TrimSpace(a[2:len(a)-2]), "-"))
	if !ps.readsValue(inner) {
		return a, nil
	}
	word, _, _ := strings.Cut(inner, " ")
	expr, err := ps.serverExpr(a[2:len(a)-2], 0)
	if err != nil {
		return "", err
	}
	switch word {
	case "if", "else", "for", "range", "with", "end", "define", "template", "block":
		return "{{" + expr + "}}", nil
	}
	if js := ps.clientExpr(inner); js != "" {
		return `<lv-t n="` + strconv.Itoa(ps.binding(js)) + `">{{` + expr + `}}</lv-t>`, nil
	}
	return "{{" + expr + "}}", nil
}

// ifChainState is a browser :if chain: the conditions so far, as
// JavaScript and as Go syntax.
type ifChainState struct {
	js, goExpr []string
}

func (c *ifChainState) shown(js, goExpr string) (string, string) {
	var j, g []string
	for i := range c.js {
		j = append(j, "!("+c.js[i]+")")
		g = append(g, "!("+c.goExpr[i]+")")
	}
	if js != "" {
		j = append(j, "("+js+")")
		g = append(g, "("+goExpr+")")
	}
	return strings.Join(j, " && "), strings.Join(g, " && ")
}

// rewriteTag rewrites a start tag's attributes for the script.
func (ps *pageScript) rewriteTag(src string, i int, t *tagToken, chain *ifChainState) (string, *ifChainState, error) {
	component := isComponentTag(t.name)
	var b strings.Builder
	last := i
	var extra []string
	var next *ifChainState
	put := func(a tagAttr, text string) {
		b.WriteString(src[last:a.at])
		b.WriteString(text)
		last = a.to
	}
	classObj := false // a :class object: it writes the static class too
	for _, a := range t.attrs {
		if a.name == ":class" && strings.HasPrefix(strings.TrimSpace(a.value), "{") && !component {
			classObj = true
		}
	}
	for _, a := range t.attrs {
		switch {
		case a.name == "class" && classObj:
			// Drop it with the space before it.
			at := a.at
			for at > last && isSpace(src[at-1]) {
				at--
			}
			b.WriteString(src[last:at])
			last = a.to
		case a.name == ":if" || a.name == ":else-if" || a.name == ":else":
			cond := strings.TrimSpace(a.value)
			if a.name != ":if" && chain == nil {
				if ps.readsValue(cond) {
					return "", nil, fmt.Errorf("%s reads a script value: put it on a tag right after one with a browser :if", a.name)
				}
				continue
			}
			if a.name == ":if" && (!ps.readsValue(cond) || component || strings.EqualFold(t.name, "template")) {
				if ps.readsValue(cond) {
					// A component or <template> follows the mirror.
					expr, err := ps.serverExpr(cond, 0)
					if err != nil {
						return "", nil, err
					}
					put(a, a.name+"="+quoteAttr(expr))
				}
				continue
			}
			c := chain
			if a.name == ":if" {
				c = &ifChainState{}
			}
			js, goExpr := "", ""
			if a.name != ":else" {
				if js = ps.clientExpr(cond); js == "" {
					return "", nil, fmt.Errorf("%s=%q: a branch of a browser :if reads only script values", a.name, cond)
				}
				var err error
				if goExpr, err = ps.serverExpr(cond, 0); err != nil {
					return "", nil, err
				}
				js = "lv.call(" + js + ")"
			}
			showJS, showGo := c.shown(js, goExpr)
			if a.name != ":else" {
				c.js = append(c.js, js)
				c.goExpr = append(c.goExpr, goExpr)
				next = c
			}
			n := ps.binding("(s, lv) => " + showJS)
			put(a, `data-lv-show="`+strconv.Itoa(n)+`" {{ if !(`+showGo+`) }}hidden{{ end }}`)
		case a.name == "v-bind" && component:
			if ps.readsValue(a.value) {
				// The component's props follow the mirror.
				expr, err := ps.serverExpr(strings.TrimSpace(a.value), 0)
				if err != nil {
					return "", nil, err
				}
				put(a, "v-bind="+quoteAttr(expr))
			}
		case a.name == "v-model":
			name := strings.TrimSpace(a.value)
			if ps.kind(name) != pagescript.Ref {
				return "", nil, fmt.Errorf("v-model=%q: name a ref of the script", a.value)
			}
			typ := ""
			for _, x := range t.attrs {
				if x.name == "type" {
					typ = strings.ToLower(x.value)
				}
			}
			text := `data-lv-model="` + name + `"`
			switch {
			case typ == "checkbox":
				text += ` {{ if ` + refToken + name + ` }}checked{{ end }}`
			case strings.EqualFold(t.name, "select"):
			default:
				text += ` value="{{ ` + refToken + name + ` }}"`
			}
			put(a, text)
		case isEventAttr(a.name):
			v := strings.TrimSpace(a.value)
			if tok, ok, err := ps.handlerJS(v); err != nil {
				return "", nil, fmt.Errorf("%s: %v", a.name, err)
			} else if ok {
				put(a, a.name+"="+quoteAttr(tok))
				continue
			}
			if ps.readsValue(v) {
				expr, err := ps.serverExpr(v, 0)
				if err != nil {
					return "", nil, err
				}
				put(a, a.name+"="+quoteAttr(expr))
			}
		case strings.HasPrefix(a.name, ":") && a.name != ":for" && a.name != ":key":
			v := strings.TrimSpace(a.value)
			attr := strings.TrimPrefix(a.name, ":")
			if strings.HasPrefix(strings.ToLower(attr), "on") && ps.readsValue(v) && !component {
				return "", nil, fmt.Errorf("%s: an event handler attribute isn't bound to a value; write @%s=\"…\"", a.name, strings.TrimPrefix(strings.ToLower(attr), "on"))
			}
			if attr == "class" && strings.HasPrefix(v, "{") && !component {
				text, err := ps.classObject(v, t)
				if err != nil {
					return "", nil, err
				}
				put(a, text)
				continue
			}
			if !ps.readsValue(v) {
				continue
			}
			expr, err := ps.serverExpr(v, 0)
			if err != nil {
				return "", nil, err
			}
			put(a, a.name+"="+quoteAttr(expr))
			if !component {
				if js := ps.clientExpr(v); js != "" {
					extra = append(extra, attr+":"+strconv.Itoa(ps.binding(js)))
				}
			}
		case a.name == ":for":
			if ps.readsValue(a.value) {
				expr, err := ps.serverExpr(a.value, 0)
				if err != nil {
					return "", nil, err
				}
				put(a, a.name+"="+quoteAttr(expr))
			}
		case strings.Contains(a.value, "{{") && ps.readsValue(a.value):
			v, err := ps.rewriteActions(a.value)
			if err != nil {
				return "", nil, err
			}
			put(a, a.name+"="+quoteAttr(v))
		}
	}
	if len(extra) > 0 {
		// Before the tag's end: > or />.
		end := t.end - 1
		if t.selfClosing {
			end--
		}
		for end > last && isSpace(src[end-1]) {
			end--
		}
		b.WriteString(src[last:end])
		b.WriteString(` data-lv-b="` + strings.Join(extra, " ") + `"`)
		last = end
	}
	b.WriteString(src[last:t.end])
	return b.String(), next, nil
}

// rewriteActions makes the script values an attribute's {{…}} read
// reads of the mirror.
func (ps *pageScript) rewriteActions(v string) (string, error) {
	var b strings.Builder
	for i := 0; i < len(v); {
		k := strings.Index(v[i:], "{{")
		if k < 0 {
			b.WriteString(v[i:])
			break
		}
		b.WriteString(v[i : i+k])
		e := actionClose(v[i+k:])
		if e < 0 {
			b.WriteString(v[i+k:])
			break
		}
		expr, err := ps.serverExpr(v[i+k+2:i+k+e], 0)
		if err != nil {
			return "", err
		}
		b.WriteString("{{" + expr + "}}")
		i += k + e + 2
	}
	return b.String(), nil
}

// classObject is :class="{ active: open, 'is-busy': busy }": the classes
// the server draws first, and the browser's binding of each.
func (ps *pageScript) classObject(v string, t *tagToken) (string, error) {
	body := strings.TrimSpace(v)
	body = strings.TrimSpace(body[1 : len(body)-1])
	var keys, goParts, jsParts []string
	for _, part := range splitTop(body, ',') {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		k, e, ok := strings.Cut(part, ":")
		if !ok {
			return "", fmt.Errorf(":class=%q: write { class: condition, … }", v)
		}
		k = strings.Trim(strings.TrimSpace(k), `'"`)
		e = strings.TrimSpace(e)
		keys = append(keys, k)
		goExpr, err := ps.serverExpr(e, 0)
		if err != nil {
			return "", err
		}
		goParts = append(goParts, `{{ if `+goExpr+` }} `+k+`{{ end }}`)
		js := ps.clientExpr(e)
		if js == "" {
			if ps.readsValue(e) {
				return "", fmt.Errorf(":class: %s reads only script values, or only the server's", k)
			}
			continue
		}
		jsParts = append(jsParts, strconv.Quote(k)+": lv.call("+js+")")
	}
	static := ""
	for _, x := range t.attrs {
		if x.name == "class" {
			static = x.value
		}
	}
	text := `class="` + strings.ReplaceAll(static, `"`, "&quot;") + strings.Join(goParts, "") + `"`
	if len(jsParts) > 0 {
		n := ps.binding("(s, lv) => ({ " + strings.Join(jsParts, ", ") + " })")
		text += ` data-lv-b="class*:` + strconv.Itoa(n) + `"`
	}
	return text, nil
}

func quoteAttr(v string) string {
	if strings.Contains(v, `"`) && !strings.Contains(v, "'") {
		return "'" + v + "'"
	}
	return `"` + strings.ReplaceAll(v, `"`, "&quot;") + `"`
}

func isComponentTag(name string) bool {
	return name != "" && (name[0] >= 'A' && name[0] <= 'Z' || strings.HasPrefix(name, "x-") || strings.Contains(name, ".") || strings.HasPrefix(name, "slot:") || strings.HasPrefix(name, "island:"))
}

// postTranslate makes the script values' names reads of the mirror, once
// Go syntax has run.
func (ps *pageScript) postTranslate(src string) string {
	return refTokenRe.ReplaceAllString(src, "(lvRef $ `$1`)")
}

// marker is the page's first element: where the browser finds its
// module, the refs' values the server holds and the Go fields its code
// reads.
func (ps *pageScript) marker() string {
	m := `<template data-lv-page="` + ps.tag + `" data-lv-refs="{{lvRefs $ ` + "`" + ps.tag + "`" + `}}"`
	if len(ps.fields) > 0 {
		m += ` data-lv-fields="{{lvFields $`
		for _, f := range ps.fields {
			m += " `" + f + "`"
		}
		m += `}}"`
	}
	return m + `></template>`
}

// module is the page script as the browser's ES module.
func (ps *pageScript) module(imports, code string) string {
	var b strings.Builder
	b.WriteString("// " + ps.file + "\n")
	b.WriteString(imports)
	b.WriteString("export default (lv) => {\n")
	b.WriteString("  const { ref, shallowRef, computed, watch, watchEffect, onMount, nextTick } = lv;\n")
	for _, f := range ps.fields {
		fmt.Fprintf(&b, "  let %s = lv.field(%q);\n", f, f)
	}
	if len(ps.fields) > 0 {
		b.WriteString("  lv.fields(() => {")
		for _, f := range ps.fields {
			fmt.Fprintf(&b, " %s = lv.field(%q);", f, f)
		}
		b.WriteString(" });\n")
	}
	for _, c := range ps.calls {
		fmt.Fprintf(&b, "  const %s = (...args) => lv.go(%q, args);\n", c, c)
	}
	b.WriteString(code)
	b.WriteString("\n  return { ")
	b.WriteString(strings.Join(ps.sc.Names(), ", "))
	b.WriteString(" };\n};\n")
	b.WriteString("export const bindings = [\n")
	for _, s := range ps.bindings {
		b.WriteString("  " + s + ",\n")
	}
	b.WriteString("];\nexport const handlers = [\n")
	for _, s := range ps.handlers {
		b.WriteString("  " + s + ",\n")
	}
	b.WriteString("];\n")
	b.WriteString("export const refs = " + jsJSON(ps.sc.Names()) + ";\n")
	return b.String()
}

func jsJSON(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

// check checks the script against its page's type, once Page names it:
// the Go names its code reaches exist, and none of its names is one of
// the page's (Go wins: move it to the struct, or rename it).
func (ps *pageScript) check(pt reflect.Type) error {
	st := pt
	for st.Kind() == reflect.Pointer {
		st = st.Elem()
	}
	for _, d := range ps.sc.Decls {
		if d.Kind == pagescript.Func {
			continue // save() calling Go's Save: the case tells them apart
		}
		goName := strings.ToUpper(d.Name[:1]) + d.Name[1:]
		if sf, ok := st.FieldByName(goName); ok && sf.IsExported() {
			return fmt.Errorf("live: %s:%d: %s: %s.%s holds it in Go now; drop the %s from the script and write %s in the template", ps.file, ps.line+d.Line-1, d.Name, st.Name(), goName, d.Kind, goName)
		}
	}
	for _, f := range ps.fields {
		sf, ok := st.FieldByName(f)
		if !ok || !sf.IsExported() {
			if _, ok := pt.MethodByName(f); ok {
				continue
			}
			return fmt.Errorf("live: %s: the script reads %s, which %s has no field %s for", ps.file, f, st.Name(), f)
		}
		if injectedField(sf) {
			return fmt.Errorf("live: %s: the script cannot read injected field %s.%s", ps.file, st.Name(), f)
		}
		// Its value goes to the browser: never a field kept from it.
		if lt, _, _ := strings.Cut(sf.Tag.Get("live"), ","); lt == "-" {
			return fmt.Errorf("live: %s: the script reads %s.%s, which is live:\"-\" (kept from the browser)", ps.file, st.Name(), f)
		}
		if jt, _, _ := strings.Cut(sf.Tag.Get("json"), ","); jt == "-" {
			return fmt.Errorf("live: %s: the script reads %s.%s, which is json:\"-\" (kept from the browser)", ps.file, st.Name(), f)
		}
	}
	for _, c := range ps.calls {
		if _, ok := pt.MethodByName(c); !ok {
			return fmt.Errorf("live: %s: the script calls %s, which %s has no method %s for", ps.file, c, st.Name(), c)
		}
	}
	return nil
}

// checkPageScript checks the page script of name in t against pt.
func checkPageScript(t any, name string, pt reflect.Type) error {
	m, _ := pageScripts.Load(t)
	scripts, _ := m.(map[string]*pageScript)
	if ps := scripts[name]; ps != nil {
		return ps.check(pt)
	}
	return nil
}

// jsLiteral is a ref's initial value: a JavaScript literal, as JSON
// decodes it.
func jsLiteral(s string) (any, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil, nil // ref(): undefined
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c == '\'':
			j := i + 1
			var str strings.Builder
			for j < len(s) && s[j] != '\'' {
				if s[j] == '\\' && j+1 < len(s) {
					j++
				}
				str.WriteByte(s[j])
				j++
			}
			b.WriteString(strconv.Quote(str.String()))
			i = j
		case c == '"':
			j := i + 1
			for j < len(s) && s[j] != '"' {
				if s[j] == '\\' {
					j++
				}
				j++
			}
			b.WriteString(s[i : j+1])
			i = j
		case isIdentChar(c) && (c < '0' || c > '9'):
			j := i
			for j < len(s) && isIdentChar(s[j]) {
				j++
			}
			w := s[i:j]
			k := j
			for k < len(s) && s[k] == ' ' {
				k++
			}
			switch {
			case w == "true" || w == "false" || w == "null":
				b.WriteString(w)
			case w == "undefined":
				b.WriteString("null")
			case k < len(s) && s[k] == ':':
				b.WriteString(strconv.Quote(w)) // a key
			default:
				return nil, fmt.Errorf("%s isn't a literal", w)
			}
			i = j - 1
		default:
			b.WriteByte(c)
		}
	}
	text := regexp.MustCompile(`,\s*([}\]])`).ReplaceAllString(b.String(), "$1") // trailing commas
	var v any
	if err := json.Unmarshal([]byte(text), &v); err != nil {
		return nil, err
	}
	return refValue(v), nil
}

// refValue is a ref's value as the template compares it: a whole
// number is an int (the template's 1), others as JSON decodes them.
func refValue(v any) any {
	switch x := v.(type) {
	case float64:
		if x == float64(int(x)) && x >= -1<<53 && x <= 1<<53 {
			return int(x)
		}
	case []any:
		for i := range x {
			x[i] = refValue(x[i])
		}
	case map[string]any:
		for k := range x {
			x[k] = refValue(x[k])
		}
	}
	return v
}

// The mirror.

// refProp is a ref passed to a component's prop: its value, and its name,
// for a State prop whose set(prop, v) writes the ref.
type refProp struct {
	name string
	v    any
}

func (r refProp) stateValue() any { return r.v }

// lvRef reads a ref of the page's script from the session's mirror.
func lvRef(root any, name string) (any, error) {
	f, err := frameOf(root)
	if err == nil && f.r.ahead != nil {
		return f.r.ahead.initialRef(name), nil
	}
	if err != nil || f.r.s == nil {
		return nil, err
	}
	return f.r.s.refValue(name), nil
}

// lvRefs is the mirror's refs as JSON, for the page marker, which loads
// them first from the script's initial values.
func lvRefs(root any, tag string) (string, error) {
	f, err := frameOf(root)
	if err != nil || f.r.s == nil {
		return "{}", err
	}
	s := f.r.s
	s.refsMu.Lock()
	defer s.refsMu.Unlock()
	s.refsTag = tag
	if s.refsPage != s.page || s.refs == nil {
		s.refs, s.refsPage = map[string]any{}, s.page
		if init, ok := pageInits.Load(tag); ok {
			for k, v := range init.(map[string]any) {
				s.refs[k] = v
			}
		}
	}
	b, err := json.Marshal(s.refs)
	return string(b), err
}

// pageInits are the page scripts' initial values, by module tag.
var pageInits sync.Map // string -> map[string]any

// lvFields is the JSON of the page's fields its script reads.
func lvFields(root any, names ...string) (string, error) {
	f, err := frameOf(root)
	if err != nil || f.r.s == nil {
		return "{}", err
	}
	v := reflect.ValueOf(f.r.s.page)
	out := map[string]any{}
	for _, n := range names {
		if m := v.MethodByName(n); m.IsValid() && m.Type().NumIn() == 0 && m.Type().NumOut() >= 1 {
			out[n] = unState(m.Call(nil)[0].Interface())
			continue
		}
		if fv := reflect.Indirect(v).FieldByName(n); fv.IsValid() && fv.CanInterface() {
			out[n] = unState(fv.Interface())
		}
	}
	b, err := json.Marshal(out)
	return string(b), err
}

// initialRef is the value a ref of the page's script starts with.
func (s *Session) initialRef(name string) any {
	s.refsMu.Lock()
	defer s.refsMu.Unlock()
	if init, ok := pageInits.Load(s.refsTag); ok {
		return init.(map[string]any)[name]
	}
	return nil
}

func (s *Session) refValue(name string) any {
	s.refsMu.Lock()
	defer s.refsMu.Unlock()
	if s.refsPage != s.page {
		return nil
	}
	return s.refs[name]
}

// setRefs writes refs the browser sent: they are the browser's, so the
// reply needn't say them again.
func (s *Session) setRefs(args map[string]any) {
	s.refsMu.Lock()
	defer s.refsMu.Unlock()
	if s.refsPage != s.page || s.refs == nil {
		s.refs, s.refsPage = map[string]any{}, s.page
	}
	for k, v := range args {
		s.refs[k] = v
	}
}

// setRefServer writes a ref from the server (Go code, a component's
// set), which the reply sends the browser.
func (s *Session) setRefServer(name string, v any) {
	s.refsMu.Lock()
	defer s.refsMu.Unlock()
	if s.refsPage != s.page || s.refs == nil {
		s.refs, s.refsPage = map[string]any{}, s.page
	}
	s.refs[name] = v
	if s.refsOut == nil {
		s.refsOut = map[string]any{}
	}
	s.refsOut[name] = v
}

// refStates writes into the page's refs each State given a ref
// (<Dialog :open="open">) whose value Go changed during an event: the
// component's own Open.Set(false) closes it in the page, and the
// browser's ref follows; s.mu is held.
func (s *Session) refStates(before map[any]uint64) {
	for c, ref := range s.states {
		name, ok := strings.CutPrefix(ref.ownedBy().field, refField)
		if !ok || ref.version() == before[c] {
			continue
		}
		if v, ok := ref.(stateValuer); ok {
			s.setRefServer(name, v.stateValue())
		}
	}
}

// takeRefsOut is the refs the server set since the last reply.
func (s *Session) takeRefsOut() map[string]any {
	s.refsMu.Lock()
	defer s.refsMu.Unlock()
	out := s.refsOut
	s.refsOut = nil
	return out
}

// Ref is a ref of the page's script as Go reads it: the browser's last
// value, converted to T (the zero T when there is none).
//
//	func (p *Levels) Save(ctx context.Context) error {
//		if live.Ref[bool](ctx, "open") { … }
//	}
func Ref[T any](ctx context.Context, name string) T {
	var zero T
	s, _ := ctx.Value(sessionKey{}).(*Session)
	if s == nil {
		return zero
	}
	v := s.refValue(name)
	if t, ok := v.(T); ok {
		return t
	}
	if v == nil {
		return zero
	}
	cv, err := convert(reflect.TypeFor[T](), v)
	if err != nil {
		return zero
	}
	return cv.Interface().(T)
}

// SetRef sets a ref of the page's script from Go: the page draws again
// with it, and the browser's ref takes it with the reply.
//
//	func (p *Levels) Saved(ctx context.Context) error {
//		live.SetRef(ctx, "open", false)
//		return nil
//	}
func SetRef(ctx context.Context, name string, v any) {
	if s, _ := ctx.Value(sessionKey{}).(*Session); s != nil {
		s.setRefServer(name, v)
	}
}

// hasPageScript says a template's <script setup> is a page's browser
// script: it declares a ref or computed, or a function a lowercase
// @event of the template calls. A setup of imports, or of a component's
// code (el, props), is not.
func hasPageScript(src string) bool {
	m := reSetupTag.FindStringIndex(src)
	if m == nil {
		return false
	}
	end := strings.Index(strings.ToLower(src[m[1]:]), "</script")
	if end < 0 {
		return false
	}
	code := reImportLine.ReplaceAllString(src[m[1]:m[1]+end], "")
	sc, err := pagescript.Parse(code)
	if err != nil {
		return false
	}
	rest := src[:m[0]] + src[m[1]+end:]
	for _, d := range sc.Decls {
		switch d.Kind {
		case pagescript.Ref, pagescript.Computed:
			return true
		case pagescript.Func:
			if regexp.MustCompile(`@[\w.:-]+\s*=\s*["']\s*` + regexp.QuoteMeta(d.Name) + `\b`).MatchString(rest) {
				return true
			}
		}
	}
	return false
}

var (
	reSetupTag = regexp.MustCompile(`(?i)<script\b[^>]*\bsetup\b[^>]*>`)
	// reImportLine is an import statement, over several lines too:
	// import {\n Button,\n Card\n} from "…".
	reImportLine = regexp.MustCompile(`(?m)^[ \t]*import\b[^;"']*?["'][^"']*["'][ \t]*;?`)
)

// pageScriptOf reads a page's browser script; src is its template.
func (cs *componentScript) pageScriptOf(file, src string) (*pageScript, error) {
	if isDocument(src) || hasDefine(src) {
		return nil, fmt.Errorf("%s:%d: a layout's <script setup>, or a page's that defines templates, holds only imports; the browser script is a page's", file, cs.setupLine)
	}
	return newPageScript(file, pageName(file), cs.pageCode, cs.setupLine)
}

// uses are the Go methods the script calls, checked as handlers.
func (ps *pageScript) uses() []handlerUse {
	var out []handlerUse
	for _, c := range ps.calls {
		out = append(out, handlerUse{name: c, nargs: -1, file: ps.file, line: ps.line})
	}
	return out
}

// lvRefProp is a ref passed to a component's prop: its value, which a
// State prop takes with the ref's name (set writes the ref).
func lvRefProp(root any, name string) (any, error) {
	v, err := lvRef(root, name)
	if err != nil {
		return nil, err
	}
	return refProp{name: name, v: v}, nil
}

// refReadRe is a template expression that is one ref's read, as
// postTranslate writes it.
var refReadRe = regexp.MustCompile("^\\(?\\(lvRef \\$ `([A-Za-z_$][\\w$]*)`\\)\\)?$")

// scriptHandler is an event's handler as the browser runs it: "$s:name"
// for a script function, "$h:n" for an inline handler; "" for Go's.
func (c *compiler) scriptHandler(name string) string {
	if c.script == nil {
		return ""
	}
	if n, ok := strings.CutPrefix(name, handlerToken); ok {
		return "$h:" + n
	}
	if c.script.kind(name) == pagescript.Func {
		return "$s:" + name
	}
	return ""
}

func (ps *pageScript) funcNames() []string {
	var out []string
	for _, d := range ps.sc.Decls {
		if d.Kind == pagescript.Func {
			out = append(out, d.Name)
		}
	}
	return out
}

// refNames are the refs the page's script declares, the only names the
// browser may write. They are the template's as it is now: in
// development it may have been broken, or without the ref, at startup.
func (e *Engine) refNames(page any) (map[string]bool, error) {
	t, err := e.templates()
	if err != nil {
		return nil, err
	}
	name := e.templateOf(t, page)
	e.brokenMu.Lock()
	err = e.broken[name]
	e.brokenMu.Unlock()
	if err != nil {
		return nil, err
	}
	m, _ := pageScripts.Load(t)
	scripts, _ := m.(map[string]*pageScript)
	refs := map[string]bool{}
	if ps := scripts[name]; ps != nil {
		for _, d := range ps.sc.Decls {
			if d.Kind == pagescript.Ref {
				refs[d.Name] = true
			}
		}
	}
	return refs, nil
}

// Limits on what the browser writes to the mirror: the refs are UI
// state, not a store.
const (
	maxRefBytes = 64 << 10 // one ref's value, as JSON
	maxRefsSent = 64       // refs in one $refs
)

// browserRefs writes refs the browser sent, after checking each is one
// the page's script declares and isn't too big. echo sends them back
// with the reply (a component's set, which the page's refs follow).
func (s *Session) browserRefs(args map[string]any, echo bool) error {
	names, err := s.e.refNames(s.page)
	if err != nil {
		return err
	}
	if len(args) > maxRefsSent {
		return &PublicError{Msg: "live: too many refs in one message"}
	}
	clean := make(map[string]any, len(args))
	for k, v := range args {
		if !names[k] {
			return &PublicError{Msg: fmt.Sprintf("live: the page's script has no ref %q", k)}
		}
		b, err := json.Marshal(v)
		if err != nil || len(b) > maxRefBytes {
			return &PublicError{Msg: fmt.Sprintf("live: ref %q is too big", k)}
		}
		clean[k] = refValue(v)
	}
	if echo {
		for k, v := range clean {
			s.setRefServer(k, v)
		}
		return nil
	}
	s.setRefs(clean)
	return nil
}

// ternaryCalls writes c ? x : y as lvIf(c, x, y), which Go syntax reads
// inside any expression (a ternary only at the top).
func ternaryCalls(s string) string {
	c, x, y, ok := splitTernary(strings.TrimSpace(s))
	if !ok {
		return s
	}
	return "lvIf(" + ternaryCalls(c) + ", " + ternaryCalls(x) + ", " + ternaryCalls(y) + ")"
}
