package devtool

import (
	"fmt"
	"regexp"
	"sort"
	"strings"
)

// An action is one {{…}} of a template, with the type its dot has
// there: the template's struct, or a {{range}}/{{with}} element of it.
type action struct {
	at, to int // the content, inside the braces
	dot    *typeInfo
	known  bool // dot is a known struct (not a variable or an outside type)
	open   bool // no }} yet: still being typed
	inDef  bool // inside a {{define}}: $ is the call's data, not the struct
}

// actions walks a template's {{…}}, tracking the dot through range,
// with and end.
func actions(text string, root *typeInfo, ts map[string]*typeInfo) []action {
	stack := []dotCtx{{root, root != nil}}
	var out []action
	defines := 0 // open {{define}}s, where $ is the call's data too
	var opens []string
	props := propExprs(text)
	// flush adds the :prop="…" expressions before at, read with the dot
	// that holds there.
	flush := func(at int) {
		top := stack[len(stack)-1]
		for len(props) > 0 && props[0][0] < at {
			out = append(out, action{props[0][0], props[0][1], top.dot, top.known, false, defines > 0})
			props = props[1:]
		}
	}
	for i := 0; i < len(text); {
		k := strings.Index(text[i:], "{{")
		if k < 0 {
			break
		}
		at := i + k + 2
		flush(at)
		end := strings.Index(text[at:], "}}")
		unclosed := end < 0
		if end < 0 {
			// Unclosed while typing: the action ends with its line.
			if end = strings.IndexByte(text[at:], '\n'); end < 0 {
				end = len(text) - at
			}
		}
		to := at + end
		i = to + 2
		top := stack[len(stack)-1]
		out = append(out, action{at, to, top.dot, top.known, unclosed, defines > 0})

		body := strings.TrimSpace(strings.Trim(strings.TrimSpace(text[at:to]), "-"))
		word, rest, _ := strings.Cut(body, " ")
		rest = strings.TrimSpace(rest)
		switch word {
		case "range", "with", "if", "block", "define":
			opens = append(opens, word)
		}
		switch word {
		case "range":
			if _, after, ok := strings.Cut(rest, ":="); ok {
				rest = strings.TrimSpace(after)
			}
			el := top.elem(rest, root, ts)
			stack = append(stack, dotCtx{el, el != nil})
		case "with":
			t := top.typeOfExpr(rest, root, ts)
			stack = append(stack, dotCtx{t, t != nil})
		case "if", "block":
			stack = append(stack, top)
		case "define":
			// A partial's dot is whatever its {{template}} call passes.
			stack = append(stack, dotCtx{nil, false})
			defines++
		case "end":
			if len(stack) > 1 {
				stack = stack[:len(stack)-1]
			}
			if n := len(opens); n > 0 {
				if opens[n-1] == "define" {
					defines--
				}
				opens = opens[:n-1]
			}
		}
	}
	flush(len(text) + 1)
	return out
}

// propExprs are the spans of a tag's :prop="…" expressions (a component's
// props, read as template expressions), outside {{…}}.
func propExprs(text string) [][2]int {
	var out [][2]int
	for _, m := range propRe.FindAllStringSubmatchIndex(text, -1) {
		from, to := m[2], m[3]
		if from < 0 {
			from, to = m[4], m[5]
		}
		if inAction(text, m[0]) {
			continue
		}
		out = append(out, [2]int{from, to})
	}
	return out
}

var propRe = regexp.MustCompile(`\s:[A-Za-z][\w-]*=(?:"([^"]*)"|'([^']*)')`)

// inAction reports whether off is inside a {{…}}.
func inAction(text string, off int) bool {
	open := strings.LastIndex(text[:off], "{{")
	return open >= 0 && strings.LastIndex(text[:off], "}}") < open
}

// dotCtx is what the dot is at a point of a template.
type dotCtx struct {
	dot   *typeInfo
	known bool
}

// typeOfExpr is the struct type a field chain like .Item.Product names.
func (d dotCtx) typeOfExpr(expr string, root *typeInfo, ts map[string]*typeInfo) *typeInfo {
	m := chainRe.FindStringSubmatch(" " + expr)
	if m == nil || strings.TrimSpace(expr) != m[2]+m[3] {
		return nil
	}
	t, ok := d.dot, d.known
	if m[2] == "$" {
		t, ok = root, root != nil
	}
	if !ok {
		return nil
	}
	for _, seg := range strings.Split(strings.TrimPrefix(m[3], "."), ".") {
		f, _, _ := member(t, seg, ts)
		if f == nil {
			return nil
		}
		if t = named(f.typeKey(), ts); t == nil {
			return nil
		}
	}
	return t
}

// elem is the element type of a ranged expression: []Item is Item, and
// stream .Posts of a live.Stream[Post] is Post.
func (d dotCtx) elem(expr string, root *typeInfo, ts map[string]*typeInfo) *typeInfo {
	isStream := false
	if after, ok := strings.CutPrefix(expr, "stream "); ok {
		expr, isStream = strings.TrimSpace(after), true
	}
	m := chainRe.FindStringSubmatch(" " + expr)
	if m == nil || strings.TrimSpace(expr) != m[2]+m[3] {
		return nil
	}
	start, ok := d.dot, d.known
	if m[2] == "$" {
		start, ok = root, root != nil
	}
	if !ok {
		return nil
	}
	segs := strings.Split(strings.TrimPrefix(m[3], "."), ".")
	t := start
	for i, seg := range segs {
		f, _, _ := member(t, seg, ts)
		if f == nil {
			return nil
		}
		if i == len(segs)-1 {
			typ := f.typeKey()
			if _, ok := streamElem(f.Type); ok || isStream {
				if !ok {
					return nil
				}
				k := strings.IndexByte(typ, '[')
				if k < 0 || !strings.HasSuffix(typ, "]") {
					return nil
				}
				return named(typ[k+1:len(typ)-1], ts)
			}
			switch {
			case strings.HasPrefix(typ, "[]"):
				typ = typ[2:]
			case strings.HasPrefix(typ, "map["):
				if k := strings.Index(typ, "]"); k >= 0 {
					typ = typ[k+1:]
				}
			default:
				return nil
			}
			el := named(typ, ts)
			return el
		}
		if t = named(f.typeKey(), ts); t == nil {
			return nil
		}
	}
	return nil
}

var streamType = regexp.MustCompile(`^\*?(?:[A-Za-z_]\w*\.)?Stream\[(.+)\]$`)

// streamElem is T of a live.Stream[T] field type.
func streamElem(typ string) (string, bool) {
	m := streamType.FindStringSubmatch(strings.TrimSpace(typ))
	if m == nil {
		return "", false
	}
	return m[1], true
}

// fieldOf is the field a plain chain (.A.B, $.A) names, if it can tell.
func (d dotCtx) fieldOf(expr string, root *typeInfo, ts map[string]*typeInfo) *fieldInfo {
	m := chainRe.FindStringSubmatch(" " + expr)
	if m == nil || strings.TrimSpace(expr) != m[2]+m[3] {
		return nil
	}
	t, ok := d.dot, d.known
	if m[2] == "$" {
		t, ok = root, root != nil
	}
	segs := strings.Split(strings.TrimPrefix(m[3], "."), ".")
	for i, seg := range segs {
		if !ok || t == nil {
			return nil
		}
		f, _, _ := member(t, seg, ts)
		if f == nil {
			return nil
		}
		if i == len(segs)-1 {
			return f
		}
		t = named(f.typeKey(), ts)
	}
	return nil
}

// diagnoseRanges reports {{range stream .X}} over a field that isn't a
// live.Stream, and {{range .X}} over one that is.
func (s *lsp) diagnoseRanges(uri, text string) []diag {
	root := s.ownerOf(uri)
	if root == nil {
		return nil
	}
	var out []diag
	for _, a := range actions(text, root, s.types) {
		body := text[a.at:a.to]
		trimmed := strings.TrimSpace(strings.Trim(strings.TrimSpace(body), "-"))
		word, rest, _ := strings.Cut(trimmed, " ")
		if word != "range" || a.open {
			continue
		}
		rest = strings.TrimSpace(rest)
		if _, after, ok := strings.Cut(rest, ":="); ok {
			rest = strings.TrimSpace(after)
		}
		isStream := false
		if after, ok := strings.CutPrefix(rest, "stream "); ok {
			rest, isStream = strings.TrimSpace(after), true
		}
		f := dotCtx{a.dot, a.known}.fieldOf(rest, root, s.types)
		if f == nil {
			continue
		}
		at := a.at + strings.Index(body, rest)
		to := at + len(rest)
		_, isStreamField := streamElem(f.Type)
		switch {
		case isStream && !isStreamField:
			out = append(out, diag{at, to, fmt.Sprintf("stream: %s is %s, not a live.Stream; range over it without stream", rest, f.Type)})
		case !isStream && isStreamField:
			out = append(out, diag{at, to, fmt.Sprintf("%s is a %s: range stream %s", rest, f.Type, rest)})
		}
	}
	return out
}

// templateFuncs are the functions every template can call: Go's and the
// engine's.
var templateFuncs = []struct{ name, detail, doc string }{
	{"stream", "stream .Posts", "The items of a live.Stream to render now: {{range stream .Posts}}…{{end}}. The browser keeps the rest."},
	{"json", "json .X", "X as JSON, for a script or an attribute."},
	{"island", "island \"Name\" \"prop\" .Value …", "A client component's mount point. Prefer the <island:name> tag."},
	{"bind", "bind \"Field\" .Field", "A prop an island can write back into a field tagged live:\"client\"."},
	{"event", "event \"Handler\"", "A prop an island calls to send the named event."},
	{"list", "list a b c", "A list of its arguments."},
	{"len", "len x", "The length of a slice, map, string or channel."},
	{"index", "index x 1 2", "x[1][2]."},
	{"slice", "slice x 1 2", "x[1:2]."},
	{"printf", "printf \"%s\" x", "fmt.Sprintf."},
	{"print", "print x y", "fmt.Sprint."},
	{"println", "println x y", "fmt.Sprintln."},
	{"eq", "eq a b", "a == b (or a == any of the rest)."},
	{"ne", "ne a b", "a != b."},
	{"lt", "lt a b", "a < b."},
	{"le", "le a b", "a <= b."},
	{"gt", "gt a b", "a > b."},
	{"ge", "ge a b", "a >= b."},
	{"and", "and a b", "The first empty argument, or the last."},
	{"or", "or a b", "The first non-empty argument, or the last."},
	{"not", "not x", "The boolean negation of x."},
	{"html", "html x", "x escaped for HTML."},
	{"js", "js x", "x escaped for JavaScript."},
	{"urlquery", "urlquery x", "x escaped for a URL query."},
	{"call", "call .Fn a b", "Calls a function value."},
	{"dict", "dict \"Post\" . \"Compact\" true", "A map of names and values, to pass several to a {{template}}."},
	{"dump", "dump .X", "X as Go writes it, in a <pre>; only with Config.Dev (APP_DEBUG)."},
}

// laravelFuncs are the framework's view helpers livelaravel adds.
var laravelFuncs = []struct{ name, detail, doc string }{
	{"route", "route \"orders.show\" \"order\" .ID", "The URL of a named route. A last argument false makes it relative: route \"orders.index\" false is /orders."},
	{"request", "request", "The current request (*web.Request): request.RouteIs \"orders.*\", request.Is \"admin/*\", request.URL.Path."},
	{"shared", "shared \"key\"", "A value middleware shared with the request's views (view.Share(r, \"team\", team))."},
	{"cspNonce", "cspNonce", "The request's Content-Security-Policy nonce, for inline scripts."},
	{"vendorAsset", "vendorAsset \"pkg/file.js\"", "A published vendor asset's URL."},
	{"url", "url \"/about\"", "An absolute URL for a path."},
	{"config", "config", "The app's config: {{config.App.Name}}."},
	{"csrfField", "csrfField", "The hidden _token input for a form."},
	{"csrfToken", "csrfToken", "The CSRF token, for a script's X-CSRF-TOKEN header."},
	{"methodField", "methodField \"PUT\"", "The hidden _method input."},
	{"old", "old \"name\" .Name", "The field's old input after a failed validation, else the fallback."},
	{"error", "error \"name\"", "The field's first validation error."},
	{"errors", "errors", "Every field's validation errors."},
	{"selected", "selected \"rating\" $r .Rating", "Whether an option is chosen, by old input or the current value."},
	{"checked", "checked \"tags\" . .Tags", "Whether a checkbox is checked, by old input or the current value."},
	{"session", "session \"status\"", "A session value, such as a flash message."},
	{"user", "user", "The signed-in user, or nil."},
	{"auth", "auth", "Whether a user is signed in."},
	{"guest", "guest", "Whether no user is signed in."},
	{"can", "can \"orders.update\"  or  can (updatePost .)", "Whether the user may: a permission name (the user's Can(string) bool), or an auth.Ability from a policy."},
	{"cannot", "cannot \"orders.update\"", "Whether the user may not: a permission name, or an auth.Ability."},
	{"feature", "feature \"new_api\"", "A feature flag's value."},
	{"head", "head \"Orders\"", "The page's <title> and meta tags."},
	{"vite", "vite \"resources/js/app.ts\"", "The script and style tags of Vite entries."},
	{"viteAsset", "viteAsset \"resources/images/logo.png\"", "A built asset's URL."},
	{"upper", "upper .Name", "Upper case."},
	{"lower", "lower .Name", "Lower case."},
	{"title", "title .Name", "Title Case."},
	{"date", "date \"Jan 2, 15:04\" .At", "A time in a Go layout."},
	{"forHumans", "forHumans .At", "A relative time: 3 hours ago."},
	{"compactForHumans", "compactForHumans .At", "A short relative time: 3h."},
	{"now", "now", "The current time."},
	{"default", "default \"None\" .Note", "The fallback when the value is empty."},
	{"round", "round 2 .Average", "A number rounded to places."},
	{"join", "join \", \" .Tags", "A list joined with a separator."},
	{"first", "first .Items", "A list's first item."},
	{"last", "last .Items", "A list's last item."},
	{"sort", "sort .Items", "A sorted copy of a list."},
	{"reverse", "reverse .Items", "A reversed copy of a list."},
	{"unique", "unique .Items", "A list without repeats."},
	{"pluck", "pluck \"Email\" .Users", "A field of each item."},
	{"groupBy", "groupBy \"Status\" .Orders", "Items grouped by a field: each group has .Key and .Items."},
	{"batch", "batch 3 .Items", "A list in chunks of a size."},
	{"sum", "sum \"Total\" .Orders", "The sum of numbers, or of a field."},
	{"min", "min .A .B", "The smallest value."},
	{"max", "max .A .B", "The largest value."},
	{"seq", "seq 5", "1 to n."},
	{"merge", "merge .Attrs (dict \"class\" \"btn\")", "Attributes over defaults: class and style append."},
}

var templateKeywords = []string{"range", "if", "else", "with", "end", "define", "template", "block", "break", "continue"}

// funcCompletion completes a name at the start of a pipeline word: the
// keywords, the functions, and after range the fields worth ranging.
func (s *lsp) funcCompletion(text string, a action, off int, partial string) []map[string]any {
	r := rng{offsetPos(text, off-len(partial)), offsetPos(text, off)}
	before := strings.TrimSpace(strings.TrimLeft(text[a.at:off-len(partial)], "-"))
	items := []map[string]any{}
	if before == "range" || strings.HasSuffix(before, ":=") && strings.HasPrefix(before, "range") {
		if a.known && a.dot != nil {
			fs, _ := members(a.dot, s.types)
			for _, f := range fs {
				if _, ok := streamElem(f.Type); ok {
					items = append(items, map[string]any{
						"label": "stream ." + f.Name, "kind": 3, "detail": f.Type, "sortText": "0" + f.Name,
						"documentation": "Renders the items the browser doesn't have yet.",
						"textEdit":      map[string]any{"range": r, "newText": "stream ." + f.Name},
					})
				} else if strings.HasPrefix(f.Type, "[]") || strings.HasPrefix(f.Type, "map[") {
					items = append(items, map[string]any{
						"label": "." + f.Name, "kind": 5, "detail": f.Type, "sortText": "1" + f.Name,
						"textEdit": map[string]any{"range": r, "newText": "." + f.Name},
					})
				}
			}
		}
	}
	if before == "" {
		for _, k := range templateKeywords {
			items = append(items, map[string]any{"label": k, "kind": 14, "sortText": "2" + k,
				"textEdit": map[string]any{"range": r, "newText": k}})
		}
	}
	for _, f := range s.helperFuncs() {
		items = append(items, map[string]any{"label": f.name, "kind": 3, "detail": f.detail, "documentation": f.doc,
			"sortText": "3" + f.name, "textEdit": map[string]any{"range": r, "newText": f.name}})
	}
	return items
}

// named is the module struct a type key names: *Item and Item are Item,
// app/crud.Page[app/pages.Row] is crud's Page with Row for its T; a
// slice, map or outside type is none.
func named(typ string, ts map[string]*typeInfo) *typeInfo {
	typ = strings.TrimPrefix(typ, "*")
	if strings.HasPrefix(typ, "[") || strings.HasPrefix(typ, "map[") {
		return nil
	}
	base, args := typ, []string(nil)
	if i := strings.IndexByte(typ, '['); i >= 0 {
		if !strings.HasSuffix(typ, "]") {
			return nil
		}
		base, args = typ[:i], typeArgs(typ[i+1:len(typ)-1])
	}
	t := ts[base]
	if t == nil || len(args) == 0 {
		return t
	}
	if len(args) != len(t.TypeParams) {
		return nil
	}
	return instance(t, args)
}

// instance is generic t with args for its type parameters.
func instance(t *typeInfo, args []string) *typeInfo {
	sub := func(key string) string {
		for i, p := range t.TypeParams {
			key = replaceParam(key, p, args[i])
		}
		return key
	}
	out := *t
	out.TypeParams = nil
	out.Fields = make(map[string]*fieldInfo, len(t.Fields))
	for n, f := range t.Fields {
		c := *f
		c.Key = sub(f.Key)
		out.Fields[n] = &c
	}
	out.EmbedKeys = nil
	for _, e := range t.EmbedKeys {
		out.EmbedKeys = append(out.EmbedKeys, sub(e))
	}
	return &out
}

// replaceParam replaces the bare name param in key, not the same name
// at the end of a qualified one (app/x.T).
func replaceParam(key, param, arg string) string {
	var b strings.Builder
	for i := 0; i < len(key); {
		if !isIdentByte(key[i]) {
			b.WriteByte(key[i])
			i++
			continue
		}
		j := i
		for j < len(key) && isIdentByte(key[j]) {
			j++
		}
		word := key[i:j]
		if word == param && (i == 0 || key[i-1] != '.' && key[i-1] != '/') && (j == len(key) || key[j] != '.' && key[j] != '/') {
			word = arg
		}
		b.WriteString(word)
		i = j
	}
	return b.String()
}

// typeArgs splits a type argument list at its top-level commas.
func typeArgs(s string) []string {
	var out []string
	depth, from := 0, 0
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '[', '(':
			depth++
		case ']', ')':
			depth--
		case ',':
			if depth == 0 {
				out = append(out, strings.TrimSpace(s[from:i]))
				from = i + 1
			}
		}
	}
	return append(out, strings.TrimSpace(s[from:]))
}

// typeKey is the field's type as named and member follow it.
func (f *fieldInfo) typeKey() string {
	if f.Key != "" {
		return f.Key
	}
	return f.Type
}

// embeds are t's embedded types as keys, with whether each is outside
// the module.
func embeds(t *typeInfo) []string {
	if len(t.EmbedKeys) == len(t.Embeds) {
		return t.EmbedKeys
	}
	return t.Embeds
}

// member finds a field or method of t, through embedded module types;
// open is true when t embeds an outside type that may have it.
func member(t *typeInfo, name string, ts map[string]*typeInfo) (*fieldInfo, *methodInfo, bool) {
	seen := map[*typeInfo]bool{}
	var find func(t *typeInfo) (*fieldInfo, *methodInfo, bool)
	find = func(t *typeInfo) (*fieldInfo, *methodInfo, bool) {
		if t == nil || seen[t] {
			return nil, nil, false
		}
		seen[t] = true
		if f := t.Fields[name]; f != nil {
			return f, nil, false
		}
		if m := t.Methods[name]; m != nil {
			return nil, m, false
		}
		open := false
		for _, e := range embeds(t) {
			et := named(e, ts)
			if et == nil {
				open = open || strings.Contains(e, ".")
				continue
			}
			if f, m, o := find(et); f != nil || m != nil {
				return f, m, false
			} else if o {
				open = true
			}
		}
		return nil, nil, open
	}
	return find(t)
}

// members are the fields and template-callable methods of t.
func members(t *typeInfo, ts map[string]*typeInfo) ([]*fieldInfo, []*methodInfo) {
	fields := map[string]*fieldInfo{}
	methods := map[string]*methodInfo{}
	seen := map[*typeInfo]bool{}
	var walk func(t *typeInfo)
	walk = func(t *typeInfo) {
		if t == nil || seen[t] {
			return
		}
		seen[t] = true
		for n, f := range t.Fields {
			if _, ok := fields[n]; !ok {
				fields[n] = f
			}
		}
		for n, m := range t.Methods {
			if _, ok := methods[n]; !ok && (!m.HasCtx || m.Deferred) && len(m.Params) == 0 && !reserved[n] {
				methods[n] = m
			}
		}
		for _, e := range embeds(t) {
			walk(named(e, ts))
		}
	}
	walk(t)
	var fs []*fieldInfo
	for _, f := range fields {
		fs = append(fs, f)
	}
	var ms []*methodInfo
	for _, m := range methods {
		ms = append(ms, m)
	}
	sort.Slice(fs, func(i, j int) bool { return fs[i].Name < fs[j].Name })
	sort.Slice(ms, func(i, j int) bool { return ms[i].Name < ms[j].Name })
	return fs, ms
}

// chainRe finds field chains: .Item.Name, or $.Title from the root. A
// chain right after a name or a closing bracket ($x.Name, (f).Name) is
// not the dot's, so it is skipped.
var chainRe = regexp.MustCompile(`(^|[^A-Za-z0-9_$)\]"'` + "`" + `.])(\$?)((?:\.[A-Za-z_][A-Za-z0-9_]*)+)`)

type chain struct {
	root   bool
	segs   []string
	starts []int // offset of each segment's name
}

// chains are the field chains of an action, outside string literals.
func chains(text string, a action) []chain {
	body := text[a.at:a.to]
	masked := []byte(body)
	var quote byte
	for i := 0; i < len(masked); i++ {
		c := masked[i]
		switch {
		case quote != 0:
			if c == quote {
				quote = 0
			} else {
				masked[i] = ' '
			}
		case c == '"' || c == '`' || c == '\'':
			quote = c
		}
	}
	var out []chain
	for _, m := range chainRe.FindAllSubmatchIndex(masked, -1) {
		c := chain{root: m[5] > m[4]}
		pos := m[6]
		for _, seg := range strings.Split(body[m[6]+1:m[7]], ".") {
			c.segs = append(c.segs, seg)
			c.starts = append(c.starts, a.at+pos+1)
			pos += 1 + len(seg)
		}
		out = append(out, c)
	}
	return out
}

// diagnoseFields reports fields the template's struct doesn't have.
func (s *lsp) diagnoseFields(uri, text string) []diag {
	root := s.ownerOf(uri)
	if root == nil {
		return nil
	}
	var out []diag
	for _, a := range actions(text, root, s.types) {
		if a.open {
			continue
		}
		for _, c := range chains(text, a) {
			t, known := a.dot, a.known
			if c.root {
				t, known = root, !a.inDef
			}
			for i, seg := range c.segs {
				if !known || t == nil {
					break
				}
				f, m, open := member(t, seg, s.types)
				if f == nil && m == nil {
					if !open {
						fs, ms := members(t, s.types)
						var names []string
						for _, f := range fs {
							names = append(names, f.Name)
						}
						for _, m := range ms {
							names = append(names, m.Name)
						}
						msg := fmt.Sprintf("%s has no field or method %s", t.Name, seg)
						if dm := didYouMean(seg, names); dm != "" {
							msg += fmt.Sprintf(" (did you mean %s?)", dm)
						}
						out = append(out, diag{c.starts[i], c.starts[i] + len(seg), msg})
					}
					break
				}
				if m != nil {
					break // a method's result: not followed further
				}
				t = named(f.typeKey(), s.types)
			}
		}
	}
	return out
}

// fieldAt is the field or method a chain names under the cursor.
func (s *lsp) fieldAt(uri string, off int) (*fieldInfo, *methodInfo, int, int) {
	text := s.docs[uri]
	root := s.ownerOf(uri)
	if root == nil {
		return nil, nil, 0, 0
	}
	for _, a := range actions(text, root, s.types) {
		if off < a.at || off > a.to {
			continue
		}
		for _, c := range chains(text, a) {
			t, known := a.dot, a.known
			if c.root {
				t, known = root, !a.inDef
			}
			for i, seg := range c.segs {
				if !known || t == nil {
					break
				}
				f, m, _ := member(t, seg, s.types)
				if off >= c.starts[i] && off <= c.starts[i]+len(seg) {
					return f, m, c.starts[i], c.starts[i] + len(seg)
				}
				if f == nil {
					break
				}
				t = named(f.typeKey(), s.types)
			}
		}
	}
	return nil, nil, 0, 0
}

// fieldCompletion completes .Field inside an action.
func (s *lsp) fieldCompletion(uri, text string, off int) ([]map[string]any, bool) {
	root := s.ownerOf(uri)
	if root == nil {
		return nil, false
	}
	for _, a := range actions(text, root, s.types) {
		if off < a.at || off > a.to {
			continue
		}
		i := off
		for i > a.at && (isIdentByte(text[i-1]) || text[i-1] == '.' || text[i-1] == '$') {
			i--
		}
		expr := text[i:off]
		isRoot := strings.HasPrefix(expr, "$.")
		if isRoot {
			expr = expr[1:]
		}
		if !strings.HasPrefix(expr, ".") {
			if strings.HasPrefix(expr, "$") || strings.Contains(expr, ".") {
				return nil, true
			}
			return s.funcCompletion(text, a, off, expr), true
		}
		segs := strings.Split(expr[1:], ".")
		t, known := a.dot, a.known
		if isRoot {
			t, known = root, !a.inDef
		}
		for _, seg := range segs[:len(segs)-1] {
			if !known || t == nil {
				return nil, true
			}
			f, _, _ := member(t, seg, s.types)
			if f == nil {
				return nil, true
			}
			t = named(f.typeKey(), s.types)
		}
		if t == nil || !known {
			return nil, true
		}
		partial := segs[len(segs)-1]
		r := rng{offsetPos(text, off-len(partial)), offsetPos(text, off)}
		items := []map[string]any{}
		fs, ms := members(t, s.types)
		for _, f := range fs {
			items = append(items, map[string]any{
				"label": f.Name, "kind": 5, "detail": f.Type, "documentation": f.Doc,
				"textEdit": map[string]any{"range": r, "newText": f.Name},
			})
		}
		for _, m := range ms {
			items = append(items, map[string]any{
				"label": m.Name, "kind": 2, "detail": m.Signature, "documentation": m.Doc,
				"textEdit": map[string]any{"range": r, "newText": m.Name},
			})
		}
		return items, true
	}
	return nil, false
}
