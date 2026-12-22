package live

import (
	"encoding/json"
	"fmt"
	"slices"
	"sort"
	"strconv"
	"strings"
	"unicode"
)

// Event attributes, Vue style, compiled to the lv-* attributes the
// client reads:
//
//	@click="Add(1)"               lv-click="Add" lv-click-args="[1]"
//	@click="Delete(.ID)"          the argument is a template expression
//	@input.debounce.300ms="Find"  lv-input="Find" lv-input-mods="debounce:300"
//	@keydown.enter="Add"          only on Enter
//	@click="js.toggle('#menu')"   a client command, no round trip
//	@click="js.hide('#m'); Save"  commands, then the event
//
// lv:click is an alias of @click.

// handlerUse is a handler a template names, for checking at Page.
type handlerUse struct {
	name  string
	nargs int // -1: no parentheses, the client sends what it has
	file  string
	line  int
	// A form's (nargs formUse): its key, its route when the template
	// names one, and its lv-success and lv-error handlers.
	form, route, success, fail string
	action, method             string // literal path and effective method, when known
}

var domEvents = map[string]bool{
	"click": true, "dblclick": true, "submit": true, "change": true, "input": true,
	"keydown": true, "keyup": true, "focus": true, "blur": true,
	"mouseenter": true, "mouseleave": true,
}

// jsOps are the template's js.* commands: the op, and the arguments
// they take: "t" a target selector, "t?" an optional transition after
// it, "a" one more string, "aa" two more. The names match package js's,
// lowercased.
var jsOps = map[string]struct{ op, args string }{
	"show": {"show", "t?"}, "hide": {"hide", "t?"}, "toggle": {"toggle", "t?"},
	"focus": {"focus", "t"}, "focusFirst": {"focus_first", "t"},
	"addClass": {"add_class", "ta"}, "removeClass": {"remove_class", "ta"}, "toggleClass": {"toggle_class", "ta"},
	"dispatch": {"dispatch", "ta"}, "text": {"text", "ta"},
	"set": {"set_attr", "taa"}, "setAttr": {"set_attr", "taa"}, "removeAttr": {"remove_attr", "ta"}, "toggleAttr": {"toggle_attr", "ta"},
	"navigate": {"navigate", "a"}, "patch": {"patch", "a"},
	"open": {"open", "t"}, "close": {"close", "t"},
}

var keyMods = map[string]bool{
	"enter": true, "escape": true, "esc": true, "space": true, "tab": true,
	"up": true, "down": true, "left": true, "right": true, "delete": true, "backspace": true,
}

func knownMod(m string) bool {
	switch m {
	case "prevent", "stop", "self", "once", "debounce", "throttle":
		return true
	}
	return keyMods[m] || len(m) == 1 && isLetter(m[0])
}

// isEventAttr reports whether an attribute is @event or lv:event.
func isEventAttr(name string) bool {
	return strings.HasPrefix(name, "@") || strings.HasPrefix(name, "lv:")
}

// eventAttrs compiles one @event attribute to lv-* attributes.
func (c *compiler) eventAttrs(a tagAttr, ln int) ([]tagAttr, error) {
	spec := strings.TrimPrefix(strings.TrimPrefix(a.name, "@"), "lv:")
	parts := strings.Split(spec, ".")
	event, err := c.eventName(a, ln, parts)
	if err != nil {
		return nil, err
	}
	var mods []string
	for i := 1; i < len(parts); i++ {
		m := parts[i]
		switch m {
		case "outside", "bottom", "top":
			continue // part of the event's name
		case "debounce", "throttle":
			ms := "300"
			if i+1 < len(parts) && !knownMod(parts[i+1]) {
				ms = strings.TrimSuffix(parts[i+1], "ms")
				i++
			}
			if _, err := strconv.Atoi(ms); err != nil {
				return nil, fmt.Errorf("%s:%d: %s: %q is not a duration like 300ms", c.file, ln, a.name, parts[i])
			}
			mods = append(mods, m+":"+ms)
		case "":
			return nil, fmt.Errorf("%s:%d: %s: empty modifier", c.file, ln, a.name)
		default:
			if !knownMod(m) {
				names := []string{"prevent", "stop", "self", "once", "debounce", "throttle"}
				for k := range keyMods {
					names = append(names, k)
				}
				return nil, fmt.Errorf("%s:%d: %s: no modifier %q%s", c.file, ln, a.name, m, didYouMean(m, names))
			}
			mods = append(mods, m)
		}
	}

	var out []tagAttr
	var cmds []Command
	handler := ""
	for _, stmt := range splitTop(a.value, ';') {
		stmt = strings.TrimSpace(stmt)
		if stmt == "" {
			continue
		}
		if rest, ok := strings.CutPrefix(stmt, "js."); ok {
			cmd, err := parseJS(rest)
			if err != nil {
				return nil, fmt.Errorf("%s:%d: %s=%q: %v", c.file, ln, a.name, a.value, err)
			}
			cmds = append(cmds, cmd)
			continue
		}
		if handler != "" {
			return nil, fmt.Errorf("%s:%d: %s: one event per attribute (%s and %s)", c.file, ln, a.name, handler, stmt)
		}
		// A handler named by the data: @click="{{.Action}}" or
		// @click="{{.Action}}(.ID)". The name is checked when the event
		// comes, not when templates load.
		dynamic := ""
		if strings.HasPrefix(stmt, "{{") {
			end := strings.Index(stmt, "}}")
			if end < 0 {
				return nil, fmt.Errorf("%s:%d: %s=%q: unclosed {{", c.file, ln, a.name, a.value)
			}
			dynamic, stmt = stmt[:end+2], "Dynamic"+strings.TrimSpace(stmt[end+2:])
		}
		// A page script's names are lowercase, the browser's.
		name, args, hasParens, err := splitCallOf(stmt, c.script != nil)
		if err != nil {
			return nil, fmt.Errorf("%s:%d: %s=%q: %v", c.file, ln, a.name, a.value, err)
		}
		nargs := -1
		if hasParens {
			nargs = len(args)
		}
		switch browser := c.scriptHandler(name); {
		case dynamic != "":
			name = dynamic
		case browser != "":
			// A page script's function, or an inline handler: the
			// browser's, sent nowhere (pagescripts.go).
			name = browser
		case c.script != nil && name != "" && name[0] >= 'a' && name[0] <= 'z':
			return nil, fmt.Errorf("%s:%d: %s=%q: the script has no function %s (lowercase names are the browser's; a Go method is exported)%s", c.file, ln, a.name, a.value, name, didYouMean(name, c.script.funcNames()))
		default:
			c.handlers = append(c.handlers, handlerUse{name: name, nargs: nargs, file: c.file, line: ln})
		}
		handler = name
		out = append(out, tagAttr{name: "lv-" + event, value: name, hasValue: true})
		if hasParens {
			exprs := make([]string, len(args))
			for i, arg := range args {
				exprs[i] = "(" + templateLiteral(arg) + ")"
			}
			v := "[]"
			if len(exprs) > 0 {
				v = "{{json (list " + strings.Join(exprs, " ") + ")}}"
			}
			out = append(out, tagAttr{name: "lv-" + event + "-args", value: v, hasValue: true})
		}
	}
	if len(cmds) > 0 {
		b, _ := json.Marshal(cmds)
		out = append(out, tagAttr{name: "lv-" + event + "-js", value: string(b), hasValue: true})
		if handler == "" {
			out = append(out, tagAttr{name: "lv-" + event, value: "", hasValue: true})
		}
	}
	if len(mods) > 0 {
		out = append(out, tagAttr{name: "lv-" + event + "-mods", value: strings.Join(mods, " "), hasValue: true})
	}
	if handler == "" && len(cmds) == 0 {
		return nil, fmt.Errorf("%s:%d: %s: name a handler, like %s=\"Save\"", c.file, ln, a.name, a.name)
	}
	return out, nil
}

// Events outside the element: on the window or the document.
var globalEvents = map[string]map[string]bool{
	"window":   {"keydown": true, "keyup": true, "resize": true, "scroll": true, "focus": true, "blur": true, "online": true, "offline": true},
	"document": {"visibilitychange": true, "keydown": true, "keyup": true, "click": true},
}

// eventName is the lv-* name of an @event: click, click-outside
// (@click.outside), window-keydown (@window:keydown), viewport-bottom
// (@viewport.bottom).
func (c *compiler) eventName(a tagAttr, ln int, parts []string) (string, error) {
	event := parts[0]
	has := func(m string) bool { return slices.Contains(parts[1:], m) }
	if where, name, ok := strings.Cut(event, ":"); ok {
		evs, known := globalEvents[where]
		if !known {
			return "", fmt.Errorf("%s:%d: %s: @window: or @document:, not @%s:", c.file, ln, a.name, where)
		}
		if !evs[name] {
			names := make([]string, 0, len(evs))
			for n := range evs {
				names = append(names, n)
			}
			sort.Strings(names)
			return "", fmt.Errorf("%s:%d: %s: no %s event %q%s", c.file, ln, a.name, where, name, didYouMean(name, names))
		}
		return where + "-" + name, nil
	}
	if event == "viewport" {
		switch {
		case has("bottom"):
			return "viewport-bottom", nil
		case has("top"):
			return "viewport-top", nil
		}
		return "", fmt.Errorf("%s:%d: %s: say which end: @viewport.bottom or @viewport.top", c.file, ln, a.name)
	}
	if !domEvents[event] {
		names := make([]string, 0, len(domEvents)+3)
		for n := range domEvents {
			names = append(names, n)
		}
		names = append(names, "viewport", "window:", "document:")
		return "", fmt.Errorf("%s:%d: %s: no event %q%s", c.file, ln, a.name, event, didYouMean(event, names))
	}
	if has("outside") {
		if event != "click" {
			return "", fmt.Errorf("%s:%d: %s: .outside works on @click", c.file, ln, a.name)
		}
		return "click-outside", nil
	}
	return event, nil
}

// splitCall splits "Move(.ID, 1)" into Move and its arguments.
func splitCall(s string) (name string, args []string, parens bool, err error) {
	return splitCallOf(s, false)
}

// splitCallOf is splitCall; lower allows a lowercase name, a page
// script's function.
func splitCallOf(s string, lower bool) (name string, args []string, parens bool, err error) {
	open := strings.IndexByte(s, '(')
	if open < 0 {
		name = s
	} else {
		if !strings.HasSuffix(s, ")") {
			return "", nil, false, fmt.Errorf("unclosed (")
		}
		name, parens = strings.TrimSpace(s[:open]), true
		inner := strings.TrimSpace(s[open+1 : len(s)-1])
		if inner != "" {
			for _, a := range splitTop(inner, ',') {
				a = strings.TrimSpace(a)
				if a == "" {
					return "", nil, false, fmt.Errorf("empty argument")
				}
				args = append(args, a)
			}
		}
	}
	for i, r := range name {
		if !(unicode.IsLetter(r) || r == '_' || i > 0 && unicode.IsDigit(r)) {
			return "", nil, false, fmt.Errorf("%q is not a method name", name)
		}
	}
	if name == "" || !unicode.IsUpper(rune(name[0])) && !lower {
		return "", nil, false, fmt.Errorf("%q is not an exported method name", name)
	}
	return name, args, parens, nil
}

// splitTop splits s at sep outside quotes and parentheses.
func splitTop(s string, sep byte) []string {
	var out []string
	depth, start := 0, 0
	var quote byte
	for i := 0; i < len(s); i++ {
		ch := s[i]
		switch {
		case quote != 0:
			if ch == '\\' {
				i++
			} else if ch == quote {
				quote = 0
			}
		case ch == '"' || ch == '\'' || ch == '`':
			quote = ch
		case ch == '(':
			depth++
		case ch == ')':
			depth--
		case ch == sep && depth == 0:
			out = append(out, s[start:i])
			start = i + 1
		}
	}
	return append(out, s[start:])
}

// templateLiteral turns a JS-style 'string' into a Go one.
func templateLiteral(arg string) string {
	if len(arg) >= 2 && arg[0] == '\'' && arg[len(arg)-1] == '\'' {
		return strconv.Quote(strings.ReplaceAll(arg[1:len(arg)-1], `\'`, `'`))
	}
	return arg
}

// parseJS parses toggle('#menu') or addClass('#m', 'open').
func parseJS(s string) (Command, error) {
	name, rawArgs, _, err := splitCallAny(s)
	if err != nil {
		return Command{}, err
	}
	spec, ok := jsOps[name]
	if !ok {
		names := make([]string, 0, len(jsOps))
		for n := range jsOps {
			names = append(names, n)
		}
		sort.Strings(names)
		return Command{}, fmt.Errorf("no command js.%s%s", name, didYouMean(name, names))
	}
	var args []string
	for _, a := range rawArgs {
		lit := templateLiteral(a)
		v, err := strconv.Unquote(lit)
		if err != nil {
			return Command{}, fmt.Errorf("js.%s: arguments are string literals, not %s", name, a)
		}
		args = append(args, v)
	}
	cmd := Command{Op: spec.op}
	switch {
	case spec.args == "t?" && (len(args) == 1 || len(args) == 2):
		cmd.Target = args[0]
		if len(args) == 2 {
			cmd.Arg = args[1] // the transition
		}
	case spec.args == "t" && len(args) == 1:
		cmd.Target = args[0]
	case spec.args == "a" && len(args) == 1:
		cmd.Arg = args[0]
	case spec.args == "ta" && len(args) == 2:
		cmd.Target, cmd.Arg = args[0], args[1]
	case spec.args == "taa" && len(args) == 3:
		cmd.Target, cmd.Arg = args[0], []string{args[1], args[2]}
	default:
		want := map[string]string{"t?": "a selector, and a transition if you like", "t": "a selector", "a": "a URL", "ta": "a selector and a value", "taa": "a selector, a name and a value"}[spec.args]
		return Command{}, fmt.Errorf("js.%s takes %s", name, want)
	}
	return cmd, nil
}

func splitCallAny(s string) (string, []string, bool, error) {
	open := strings.IndexByte(s, '(')
	if open < 0 || !strings.HasSuffix(s, ")") {
		return "", nil, false, fmt.Errorf("js.%s: call it like js.toggle('#menu')", s)
	}
	var args []string
	if inner := strings.TrimSpace(s[open+1 : len(s)-1]); inner != "" {
		for _, a := range splitTop(inner, ',') {
			args = append(args, strings.TrimSpace(a))
		}
	}
	return s[:open], args, true, nil
}

// bindUse marks a handlerUse that is a bound field, not a handler;
// bindFileUse one bound with bind:file, a live.Upload.
const (
	bindUse     = -2
	bindFileUse = -3
	bindPathUse = -4 // bind:value="Form.Items[$i].Name"
	// receiptUse is a handler a form's lv-success or lv-error names: it
	// runs on a verified receipt only, never as a plain event.
	receiptUse = -5
	// formUse records a live form: not a handler.
	formUse = -6
)

// bindAttrs compiles bind:value="Query" (and bind:checked="Done") on a
// form field: the field renders with the value, and the browser writes
// it back on input (on change with .lazy, or for checkboxes, radios and
// selects). The field must be tagged live:"client".
func (c *compiler) bindAttrs(t *tagToken, a tagAttr, ln int) ([]tagAttr, error) {
	parts := strings.Split(strings.TrimPrefix(a.name, "bind:"), ".")
	prop := parts[0]
	if prop == "file" {
		return c.bindFile(t, a, ln)
	}
	if prop != "value" && prop != "checked" {
		return nil, fmt.Errorf("%s:%d: %s: bind value, checked or file%s", c.file, ln, a.name, didYouMean(prop, []string{"value", "checked", "file"}))
	}
	tag := strings.ToLower(t.name)
	if tag != "input" && tag != "textarea" && tag != "select" {
		return nil, fmt.Errorf("%s:%d: <%s %s>: bind works on input, textarea and select", c.file, ln, t.name, a.name)
	}
	field := strings.TrimSpace(a.value)
	if strings.ContainsAny(field, ".[") {
		return c.bindPath(t, a, ln, prop, tag, parts)
	}
	for i, r := range field {
		if !(unicode.IsLetter(r) || r == '_' || i > 0 && unicode.IsDigit(r)) {
			return nil, fmt.Errorf("%s:%d: %s=%q: name a field of the page, like %s=\"Query\"", c.file, ln, a.name, field, a.name)
		}
	}
	if field == "" || !unicode.IsUpper(rune(field[0])) {
		return nil, fmt.Errorf("%s:%d: %s=%q: name an exported field of the page", c.file, ln, a.name, field)
	}
	mods, err := c.bindMods(a, ln, parts)
	if err != nil {
		return nil, err
	}
	c.binds = append(c.binds, handlerUse{name: field, file: c.file, line: ln})
	return bindOut(t, tag, prop, field, "."+field, mods), nil
}

// bindPath compiles bind:value="Form.Items[$i].Name": a path into a
// client field, its indexes the template's variables.
func (c *compiler) bindPath(t *tagToken, a tagAttr, ln int, prop, tag string, parts []string) ([]tagAttr, error) {
	path := strings.TrimSpace(a.value)
	segs, err := parseBindPath(path)
	if err != nil {
		return nil, fmt.Errorf("%s:%d: %s=%q: %v", c.file, ln, a.name, path, err)
	}
	mods, err := c.bindMods(a, ln, parts)
	if err != nil {
		return nil, err
	}
	c.binds = append(c.binds, handlerUse{name: path, nargs: bindPathUse, file: c.file, line: ln})
	addr, expr := bindTemplate(segs)
	return bindOut(t, tag, prop, addr, expr, mods), nil
}

func (c *compiler) bindMods(a tagAttr, ln int, parts []string) ([]string, error) {
	var mods []string
	for i := 1; i < len(parts); i++ {
		switch m := parts[i]; m {
		case "lazy":
			mods = append(mods, m)
		case "debounce", "throttle":
			ms := "300"
			if i+1 < len(parts) && strings.HasSuffix(parts[i+1], "ms") {
				ms = strings.TrimSuffix(parts[i+1], "ms")
				i++
			}
			if _, err := strconv.Atoi(ms); err != nil {
				return nil, fmt.Errorf("%s:%d: %s: %q is not a duration like 300ms", c.file, ln, a.name, parts[i])
			}
			mods = append(mods, m+":"+ms)
		default:
			return nil, fmt.Errorf("%s:%d: %s: no modifier %q%s", c.file, ln, a.name, m, didYouMean(m, []string{"lazy", "debounce", "throttle"}))
		}
	}
	return mods, nil
}

// bindOut is a bound field's attributes: addr is what the browser sends
// back, expr the template expression of its value.
func bindOut(t *tagToken, tag, prop, addr, expr string, mods []string) []tagAttr {
	out := []tagAttr{
		{name: "lv-bind", value: addr, hasValue: true},
		{name: "lv-bind-value", value: "{{" + expr + "}}", hasValue: true},
	}
	if len(mods) > 0 {
		out = append(out, tagAttr{name: "lv-bind-mods", value: strings.Join(mods, " "), hasValue: true})
	}
	switch {
	case prop == "checked":
		out = append(out, tagAttr{raw: "{{if " + expr + "}}checked{{end}}"})
	case tag == "input" && !hasAttrNamed(t, "value") && !isChoice(t):
		out = append(out, tagAttr{name: "value", value: "{{" + expr + "}}", hasValue: true})
	}
	return out
}

// bindFile compiles bind:file="Photo" on a file input: what the user
// picks uploads to the live.Upload field Photo. On another element it
// makes a drop zone: files dropped on it upload there.
func (c *compiler) bindFile(t *tagToken, a tagAttr, ln int) ([]tagAttr, error) {
	if a.name != "bind:file" {
		return nil, fmt.Errorf("%s:%d: %s: bind:file takes no modifiers", c.file, ln, a.name)
	}
	isFile := false
	for _, x := range t.attrs {
		if x.name == "type" && x.value == "file" {
			isFile = true
		}
	}
	if strings.ToLower(t.name) == "input" && !isFile {
		return nil, fmt.Errorf("%s:%d: <%s %s>: bind:file works on <input type=\"file\">, or on another element as a drop zone", c.file, ln, t.name, a.name)
	}
	attr := "lv-upload"
	if strings.ToLower(t.name) != "input" {
		attr = "lv-drop" // a drop zone: files dropped on it upload
	}
	field := strings.TrimSpace(a.value)
	if field == "" || !unicode.IsUpper(rune(field[0])) || strings.ContainsAny(field, ". ()") {
		return nil, fmt.Errorf("%s:%d: %s=%q: name a live.Upload field of the page, like bind:file=\"Photo\"", c.file, ln, a.name, field)
	}
	c.binds = append(c.binds, handlerUse{name: field, nargs: bindFileUse, file: c.file, line: ln})
	return []tagAttr{{name: attr, value: field, hasValue: true}}, nil
}

func hasAttrNamed(t *tagToken, name string) bool {
	for _, a := range t.attrs {
		if a.name == name {
			return true
		}
	}
	return false
}

// isChoice reports a radio or checkbox input, whose value attribute is
// its own and not the bound field's.
func isChoice(t *tagToken) bool {
	for _, a := range t.attrs {
		if a.name == "type" && (a.value == "radio" || a.value == "checkbox") {
			return true
		}
	}
	return false
}
