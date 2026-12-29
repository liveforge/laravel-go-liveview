package devtool

import (
	"fmt"
	"github.com/liveforge/laravel-go-liveview/internal/pagescript"
	"sort"
	"strings"
)

var domEvents = []string{"click", "dblclick", "submit", "change", "input", "keydown", "keyup", "focus", "blur", "mouseenter", "mouseleave", "viewport.bottom", "viewport.top", "window:keydown", "window:keyup", "window:resize", "window:scroll", "document:visibilitychange", "document:keydown"}

var eventMods = []string{"outside", "prevent", "stop", "self", "once", "debounce.300ms", "throttle.300ms", "enter", "escape", "space", "tab", "up", "down", "left", "right", "delete", "backspace"}

var jsCommands = []struct{ name, snippet, doc string }{
	{"js.show", "js.show('$1')", "Show the elements matching a selector; a second argument names a transition."},
	{"js.hide", "js.hide('$1')", "Hide the elements matching a selector."},
	{"js.toggle", "js.toggle('$1')", "Toggle the elements matching a selector."},
	{"js.focus", "js.focus('$1')", "Focus the element matching a selector."},
	{"js.addClass", "js.addClass('$1', '$2')", "Add a class to the elements matching a selector."},
	{"js.removeClass", "js.removeClass('$1', '$2')", "Remove a class from the elements matching a selector."},
	{"js.dispatch", "js.dispatch('$1', '$2')", "Dispatch a DOM event on the elements matching a selector."},
	{"js.toggleClass", "js.toggleClass('$1', '$2')", "Toggle a class on the elements matching a selector."},
	{"js.removeAttr", "js.removeAttr('$1', '$2')", "Remove an attribute from the elements matching a selector."},
	{"js.toggleAttr", "js.toggleAttr('$1', '$2')", "Toggle an attribute on the elements matching a selector."},
	{"js.focusFirst", "js.focusFirst('$1')", "Focus the first focusable element inside a selector."},
	{"js.navigate", "js.navigate('$1')", "Go to a URL."},
	{"js.patch", "js.patch('$1')", "Change the address on the same page; Params runs again."},
	{"js.text", "js.text('$1', '$2')", "Set the text of the elements matching a selector, before the server answers."},
	{"js.set", "js.set('$1', '$2', '$3')", "Set an attribute on the elements matching a selector, before the server answers."},
}

func isEventAttr(name string) bool {
	return strings.HasPrefix(name, "@") || strings.HasPrefix(name, "lv:")
}

// isHandlerAttr reports whether an attribute's value names handlers: an
// event's, or a form's lv-success and lv-error (run on its route's
// answer).
func isHandlerAttr(name string) bool {
	return isEventAttr(name) || name == "lv-success" || name == "lv-error" || name == "lv-handles"
}

// liveAttrs are the lv- attributes the editor completes: on any tag, or
// on a <form> only.
var liveAttrs = []struct {
	name, detail, doc string
	form              bool
}{
	{"lv-navigate", "navigate without a page load", "Links and GET forms inside move without a page load: a patch to the same path (HandleParams runs), else the other live page swapped in. \"replace\" replaces the history entry; \"off\" opts out.", false},
	{"lv-success", "the handler the route's success runs", "The form's handler for its route's 2xx answer, verified by its receipt: func(ctx) error, or func(ctx, live.Response) error. Without it, a redirect refreshes the page in place.", true},
	{"lv-error", "the handler the route's failure runs", "The form's handler for its route's 4xx or 5xx answer (a 422's errors show on the fields too): func(ctx) error, or func(ctx, live.Response) error.", true},
	{"lv-handles", "handlers a script calls", "On the root element: the handlers, by name, that a script the template can't show calls with push (one in an imported file). It opens them to the browser.", false},
	{"lv-native", "post this form in full", "The browser posts the form itself, reloading the page. It keeps its _method and CSRF token.", true},
}

// ownerOf is the struct whose methods the template at uri calls.
func (s *lsp) ownerOf(uri string) *typeInfo {
	comps := s.components()
	return owner(uriPath(uri), comps, s.types)
}

// eventCompletion completes @event names and modifiers in a tag, and
// handler names inside an @event value.
func (s *lsp) eventCompletion(uri, text string, off int, pos position) ([]map[string]any, bool) {
	items := []map[string]any{}
	for _, t := range scanAllTags(text) {
		if off <= t.nameTo || off > t.end || off == t.end && t.end != len(text) && text[t.end-1] == '>' {
			continue
		}
		// Inside an attribute value?
		for _, a := range t.attrs {
			if a.valAt >= 0 && off >= a.valAt && off <= a.valTo {
				if !isHandlerAttr(a.name) {
					return nil, false
				}
				return s.handlerItems(uri, text, a, off), true
			}
		}
		// An attribute name being typed.
		i := off
		for i > t.nameTo && !isSpaceByte(text[i-1]) && text[i-1] != '"' && text[i-1] != '\'' {
			i--
		}
		partial := text[i:off]
		if len(partial) >= 2 && strings.HasPrefix("lv-", partial[:min(len(partial), 3)]) {
			r := rng{offsetPos(text, i), pos}
			var lv []map[string]any
			for _, a := range liveAttrs {
				if !strings.HasPrefix(a.name, partial) || a.form && !strings.EqualFold(t.name, "form") {
					continue
				}
				lv = append(lv, map[string]any{
					"label": a.name, "kind": 10, "detail": a.detail, "documentation": a.doc,
					"textEdit": map[string]any{"range": r, "newText": a.name},
				})
			}
			if len(lv) > 0 {
				return lv, true
			}
		}
		if !strings.HasPrefix(partial, "@") {
			return nil, false
		}
		r := rng{offsetPos(text, i), pos}
		if dot := strings.IndexByte(partial, '.'); dot >= 0 {
			base := partial[:strings.LastIndexByte(partial, '.')+1]
			for _, m := range eventMods {
				items = append(items, map[string]any{
					"label": m, "kind": 14, "detail": "modifier",
					"textEdit": map[string]any{"range": r, "newText": base + m},
				})
			}
			return items, true
		}
		if c := s.liveComponentTag(text, t); c != nil {
			return emitItems(c, r), true // a live component's tag takes its events, not the DOM's
		}
		for _, e := range domEvents {
			items = append(items, map[string]any{
				"label": "@" + e, "kind": 23, "detail": "DOM event",
				"textEdit": map[string]any{"range": r, "newText": "@" + e + `="$1"`}, "insertTextFormat": 2,
				"command": map[string]any{"title": "Suggest", "command": "editor.action.triggerSuggest"},
			})
		}
		return items, true
	}
	return nil, false
}

// handlerItems are the owner's handlers and the js commands.
func (s *lsp) handlerItems(uri, text string, a xattr, off int) []map[string]any {
	items := []map[string]any{}
	i := off
	for i > a.valAt && (isIdentByte(text[i-1]) || text[i-1] == '.') {
		i--
	}
	r := rng{offsetPos(text, i), offsetPos(text, off)}
	// A page script's functions: the browser's handlers.
	for _, d := range pageScriptDecls(text) {
		if d.Kind == pagescript.Func {
			items = append(items, map[string]any{
				"label": d.Name, "kind": 3, "detail": "the page script's function (the browser's)",
				"textEdit": map[string]any{"range": r, "newText": d.Name},
			})
		}
	}
	if t := s.ownerOf(uri); t != nil {
		for _, m := range t.handlers(true) {
			insert := m.Name
			if len(m.Params) > 0 {
				insert += "($1)"
			}
			item := map[string]any{
				"label": m.Name, "kind": 2, "detail": m.Signature, "documentation": m.Doc,
				"textEdit": map[string]any{"range": r, "newText": insert}, "insertTextFormat": 2,
			}
			if !m.Handler {
				item["labelDetails"] = map[string]any{"description": needs(m)}
				item["sortText"] = "y" + m.Name
				item["tags"] = []int{1} // shown struck through
			}
			items = append(items, item)
		}
	}
	for _, c := range jsCommands {
		items = append(items, map[string]any{
			"label": c.name, "kind": 3, "detail": "client command, no round trip", "documentation": c.doc,
			"textEdit": map[string]any{"range": r, "newText": c.snippet}, "insertTextFormat": 2, "sortText": "z" + c.name,
		})
	}
	return items
}

func isIdentByte(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_'
}

// calls are the handler names an event value calls, with their offsets.
func calls(text string, a xattr) [][2]int {
	var out [][2]int
	v := text[a.valAt:a.valTo]
	start := 0
	depth := 0
	var quote byte
	for i := 0; i <= len(v); i++ {
		if i < len(v) {
			c := v[i]
			switch {
			case quote != 0:
				if c == quote {
					quote = 0
				}
				continue
			case c == '\'' || c == '"':
				quote = c
				continue
			case c == '(':
				depth++
				continue
			case c == ')':
				depth--
				continue
			case c != ';' || depth > 0:
				continue
			}
		}
		stmt := v[start:i]
		lead := len(stmt) - len(strings.TrimLeft(stmt, " \t\n"))
		j := lead
		for j < len(stmt) && isIdentByte(stmt[j]) {
			j++
		}
		name := stmt[lead:j]
		if name != "" && name != "js" && !strings.HasPrefix(stmt[lead:], "js.") {
			out = append(out, [2]int{a.valAt + start + lead, a.valAt + start + j})
		}
		start = i + 1
	}
	return out
}

// eventArgs are the spans of the arguments of @event handler calls
// (Edit(row.Key)), read as expressions as a :prop's are.
func eventArgs(text string) [][2]int {
	var out [][2]int
	for _, tag := range scanAllTags(text) {
		for _, a := range tag.attrs {
			if !isEventAttr(a.name) || a.valAt < 0 {
				continue
			}
			for _, c := range calls(text, a) {
				if c[1] >= a.valTo || text[c[1]] != '(' {
					continue
				}
				depth, end := 0, a.valTo
				for i := c[1]; i < a.valTo; i++ {
					if text[i] == '(' {
						depth++
					} else if text[i] == ')' {
						if depth--; depth == 0 {
							end = i
							break
						}
					}
				}
				out = append(out, [2]int{c[1] + 1, end})
			}
		}
	}
	return out
}

// handlerAt is the handler named under the cursor, in an @event value.
func (s *lsp) handlerAt(p docPos) (*methodInfo, int, int) {
	text := s.docs[p.TextDocument.URI]
	off := posOffset(text, p.Position)
	t := s.ownerOf(p.TextDocument.URI)
	if t == nil {
		return nil, 0, 0
	}
	for _, tag := range scanAllTags(text) {
		for _, a := range tag.attrs {
			if !isHandlerAttr(a.name) || a.valAt < 0 || off < a.valAt || off > a.valTo {
				continue
			}
			for _, c := range calls(text, a) {
				if off >= c[0] && off <= c[1] {
					if m := t.Methods[text[c[0]:c[1]]]; m != nil {
						return m, c[0], c[1]
					}
				}
			}
		}
	}
	return nil, 0, 0
}

// diagnoseEvents reports handlers the owner doesn't have.
func (s *lsp) diagnoseEvents(uri, text string) []diag {
	t := s.ownerOf(uri)
	if t == nil {
		return nil
	}
	var names []string
	for _, m := range t.handlers() {
		names = append(names, m.Name)
	}
	sort.Strings(names)
	var out []diag
	decls := pageScriptDecls(text)
	for _, tag := range scanAllTags(text) {
		for _, a := range tag.attrs {
			if !isHandlerAttr(a.name) || a.valAt < 0 {
				continue
			}
			if inlineRefHandler(decls, text[a.valAt:a.valTo]) {
				continue // sets a ref: the browser's
			}
			for _, c := range calls(text, a) {
				name := text[c[0]:c[1]]
				if decls != nil && lowerName(name) {
					// Lowercase: a function of the page's script.
					if scriptFunc(decls, name) == nil {
						msg := "the script has no function " + name
						if dm := didYouMean(name, scriptFuncNames(decls)); dm != "" {
							msg += " (did you mean " + dm + "?)"
						}
						out = append(out, diag{c[0], c[1], msg})
					}
					continue
				}
				m := t.Methods[name]
				switch {
				case m == nil || reserved[name]:
					msg := fmt.Sprintf("%s has no handler %s", t.Name, name)
					if dm := didYouMean(name, names); dm != "" {
						msg += fmt.Sprintf(" (did you mean %s?)", dm)
					}
					out = append(out, diag{c[0], c[1], msg})
				case m.Handler && c[1] < a.valTo && text[c[1]] == '(' && !variadic(m) && countArgs(text[c[1]:a.valTo]) >= 0 && countArgs(text[c[1]:a.valTo]) != len(m.Params):
					out = append(out, diag{c[0], c[1], fmt.Sprintf("%s takes %d arguments, the template passes %d", name, len(m.Params), countArgs(text[c[1]:a.valTo]))})
				case !m.Handler:
					out = append(out, diag{c[0], c[1], fmt.Sprintf("%s.%s %s to answer an event", t.Name, name, needs(m))})
				}
			}
		}
	}
	return out
}

func variadic(m *methodInfo) bool {
	return len(m.Params) > 0 && strings.Contains(m.Params[len(m.Params)-1], "...")
}

// countArgs is how many arguments a call passes, from its "("; -1 when
// it isn't closed.
func countArgs(call string) int {
	depth, n, some := 0, 1, false
	var quote byte
	for i := 0; i < len(call); i++ {
		c := call[i]
		switch {
		case quote != 0:
			if c == quote {
				quote = 0
			}
			continue
		case c == '\'' || c == '"' || c == '`':
			quote, some = c, true
		case c == '(' || c == '[' || c == '{':
			depth++
			some = some || depth > 1
		case c == ')' || c == ']' || c == '}':
			if depth--; depth == 0 {
				if !some {
					return 0
				}
				return n
			}
		case c == ',' && depth == 1:
			n++
		case c != ' ' && c != '\t' && c != '\n':
			some = true
		}
	}
	return -1
}

// needs says what keeps a method from being a handler.
func needs(m *methodInfo) string {
	return "must return nothing, an error or a *web.Response"
}

// inlayHints show, in the template, the context each handler call
// passes for you: Add(1) reads as Add(ctx, 1).
func (s *lsp) inlayHints(uri string) []map[string]any {
	text := s.docs[uri]
	t := s.ownerOf(uri)
	out := []map[string]any{}
	if t == nil {
		return out
	}
	for _, tag := range scanAllTags(text) {
		for _, a := range tag.attrs {
			if !isEventAttr(a.name) || a.valAt < 0 {
				continue
			}
			for _, c := range calls(text, a) {
				m := t.Methods[text[c[0]:c[1]]]
				if m == nil || !m.HasCtx {
					continue
				}
				first, typ := m.first()
				at, label := c[1], "("+first+")"
				if len(m.Params) > 0 {
					label = "(" + first + ", …)"
				}
				if c[1] < len(text) && text[c[1]] == '(' {
					at, label = c[1]+1, first
					if close := c[1] + 1; close < len(text) && text[close] != ')' {
						label = first + ", "
					}
				}
				out = append(out, map[string]any{
					"position": offsetPos(text, at), "label": label, "kind": 2,
					"tooltip": first + " " + typ + " is passed for you",
				})
			}
		}
	}
	return out
}

// signatureHelp shows the handler's parameters while typing its
// arguments, ctx marked as passed for you.
func (s *lsp) signatureHelp(p docPos) any {
	text := s.docs[p.TextDocument.URI]
	off := posOffset(text, p.Position)
	t := s.ownerOf(p.TextDocument.URI)
	if t == nil {
		return nil
	}
	for _, tag := range scanAllTags(text) {
		for _, a := range tag.attrs {
			if !isEventAttr(a.name) || a.valAt < 0 || off < a.valAt || off > a.valTo {
				continue
			}
			for _, c := range calls(text, a) {
				if c[1] >= len(text) || text[c[1]] != '(' || off <= c[1] {
					continue
				}
				// The cursor must be inside this call's parentheses.
				depth, arg, inside := 0, 0, false
				for i := c[1]; i < off && i < a.valTo; i++ {
					switch text[i] {
					case '(':
						depth++
					case ')':
						depth--
					case ',':
						if depth == 1 {
							arg++
						}
					}
					inside = depth > 0
				}
				m := t.Methods[text[c[0]:c[1]]]
				if !inside || m == nil {
					continue
				}
				return methodSignature(m, arg)
			}
		}
	}
	return s.callSignature(text, off, t)
}

// methodSignature is signature help for m, at its argument arg.
func methodSignature(m *methodInfo, arg int) any {
	params := []map[string]any{}
	label := m.Name + "("
	if m.HasCtx {
		first, typ := m.first()
		params = append(params, map[string]any{"label": first, "documentation": typ + ", passed for you"})
		label += first
		if len(m.Params) > 0 {
			label += ", "
		}
	}
	for i, prm := range m.Params {
		if i > 0 {
			label += ", "
		}
		params = append(params, map[string]any{"label": prm})
		label += prm
	}
	label += ")"
	active := arg
	if m.HasCtx {
		active++
	}
	doc := m.Doc
	if m.HasCtx {
		first, _ := m.first()
		doc = first + " is passed for you: write only the arguments after it."
		if m.Doc != "" {
			doc = m.Doc + "\n\n" + doc
		}
	}
	return map[string]any{
		"signatures":      []map[string]any{{"label": label, "documentation": doc, "parameters": params}},
		"activeSignature": 0, "activeParameter": active,
	}
}

// callSignature is signature help inside a Go-syntax call in an action
// or a :prop: CanEdit(row), Page.State.Of("permit").
func (s *lsp) callSignature(text string, off int, root *typeInfo) any {
	for _, a := range actions(text, root, s.types, s.slotRegions(text)...) {
		if off < a.at || off > a.to {
			continue
		}
		// The innermost call still open at the cursor, and its argument.
		var opens []int
		var args []int
		var quote byte
		for i := a.at; i < off; i++ {
			c := text[i]
			switch {
			case quote != 0:
				if c == quote {
					quote = 0
				}
			case c == '"' || c == '\'' || c == '`':
				quote = c
			case c == '(':
				opens, args = append(opens, i), append(args, 0)
			case c == ')' && len(opens) > 0:
				opens, args = opens[:len(opens)-1], args[:len(args)-1]
			case c == ',' && len(args) > 0:
				args[len(args)-1]++
			}
		}
		if len(opens) == 0 {
			return nil
		}
		open := opens[len(opens)-1]
		j := open
		for j > a.at && (isIdentByte(text[j-1]) || text[j-1] == '.' || text[j-1] == '$') {
			j--
		}
		name := text[j:open]
		if f := s.appFunc(name); f != nil {
			return funcSignature(f, args[len(args)-1])
		}
		k := strings.LastIndexByte(name, '.')
		var t *typeInfo
		switch {
		case k < 0 && name != "" && isUpper(name[0]) && !a.inDef:
			t = root
		case k == 0:
			if a.known {
				t = a.dot
			}
		case k == 1 && name[0] == '$':
			if !a.inDef {
				t = root
			}
		case k > 0:
			_, t = a.scope().typeOf(name[:k], root, a.inDef, s.types)
		}
		if t == nil {
			return nil
		}
		_, m, _ := member(t, name[k+1:], s.types)
		if m == nil {
			return nil
		}
		return methodSignature(m, args[len(args)-1])
	}
	return nil
}
