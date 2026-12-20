package devtool

import (
	"fmt"
	"regexp"
	"sort"
	"strings"

	"github.com/liveforge/laravel-go-liveview/internal/pagescript"
)

// A page's <script setup> in the editor (#147): what it has in scope
// (ref, computed, the page's Go handlers and fields, its own
// declarations), the ctx a function the template calls gets, and .value
// on a ref, as completion, hover and diagnostics.

// pageScope is what a page script has in scope besides its own names and
// the page's, with an example of each.
var pageScope = []struct{ name, detail, doc, example string }{
	{"ref", "ref<T>(initial: T): { value: T }", "Browser state. The template reads it as a name (`{{ open }}`, `:if=\"open\"`) and changes at once when it changes; the server keeps a mirror, so a redraw never sets it back. Starts as a literal, which the server's first paint uses.",
		"const open = ref(false)\nfunction toggle() { open.value = !open.value }"},
	{"computed", "computed<T>(fn: () => T): { readonly value: T }", "A value worked out from refs, read in the template as a name. The server draws it on the first paint, so its body is one expression.",
		"const title = computed(() => editing.value ? \"Edit order\" : \"New order\")"},
	{"watch", "watch(source, fn: (now, before) => void): () => void", "fn runs when source (a ref, or a function reading refs) changes. Returns a function that stops it.",
		"watch(query, (q) => { page.value = 1 })"},
	{"watchEffect", "watchEffect(fn: () => void): () => void", "fn runs now, and again whenever a ref it read changes. Returns a function that stops it.",
		"watchEffect(() => { document.title = title.value })"},
	{"onMount", "onMount(fn: () => void | (() => void))", "fn runs once the page's script is set up and bound. A function it returns runs when the page goes.",
		"onMount(() => {\n  const id = setInterval(tick, 1000)\n  return () => clearInterval(id)\n})"},
	{"nextTick", "nextTick(fn: () => void): Promise<void>", "fn runs after the current changes are applied to the page.",
		"open.value = true\nnextTick(() => input.focus())"},
}

// ctxMembers are the members of the ctx a page script's function gets
// when the template calls it without (…).
var ctxMembers = []struct{ name, detail, doc, example string }{
	{"event", "event: Event", "The DOM event: a SubmitEvent for @submit, an InputEvent for @input.",
		"function pick(ctx) { ctx.event.stopPropagation() }"},
	{"el", "el: HTMLElement", "The element the handler is on (the <form> for @submit, the <button> for @click).",
		"function copy(ctx) { navigator.clipboard.writeText(ctx.el.dataset.sku) }"},
	{"form", "form: HTMLFormElement | null", "The element's form: the <form> itself, or the form a button or field is in.",
		"function cancel(ctx) { ctx.form.reset(); open.value = false }"},
	{"fields", "fields: Record<string, string | string[]>", "The form's fields as a plain object, read when you use it; {} without a form. A name given twice is a list.",
		"if (ctx.fields.Quantity > 10) { warning.value = \"Over 10 needs approval\"; return }"},
	{"value", "value: string | boolean | undefined", "The value of the field the event is on (a checkbox's checked); undefined on other elements.",
		"function filter(ctx) { query.value = ctx.value.toLowerCase() }"},
}

func memberDoc(detail, doc, example string) map[string]any {
	return map[string]any{"kind": "markdown", "value": "```ts\n" + detail + "\n```\n" + doc + "\n\n```js\n" + example + "\n```"}
}

var (
	reScriptFuncParam = regexp.MustCompile(`function\s+[A-Za-z_$][\w$]*\s*\(\s*([A-Za-z_$][\w$]*)`)
	reCtxUse          = regexp.MustCompile(`(?:^|[^\w$.])([A-Za-z_$][\w$]*)\s*\.\s*([A-Za-z_$][\w$]*)`)
)

// ctxNames are the names a page script's functions call their ctx: ctx,
// and the first parameter of each function the template calls without
// (…).
func ctxNames(text string, decls []scriptDecl, from, to int) map[string]bool {
	names := map[string]bool{"ctx": true}
	bare := map[string]bool{}
	for _, m := range reBareHandler.FindAllStringSubmatch(text, -1) {
		bare[m[1]] = true
	}
	body := text[from:to]
	for _, d := range decls {
		if d.Kind != pagescript.Func || !bare[d.Name] {
			continue
		}
		if m := reScriptFuncParam.FindStringSubmatch(body[d.At:]); m != nil {
			names[m[1]] = true
		}
	}
	return names
}

// reBareHandler is an @event whose value names a function without (…).
var reBareHandler = regexp.MustCompile(`@[\w.:-]+\s*=\s*["']\s*([a-z_$][\w$]*)\s*["']`)

// isPageScript says text, at uri, has a page's browser script: a page's
// template, or a co-located page's (a component too) whose setup
// declares a ref or computed, or a function a lowercase @event calls.
func (s *lsp) isPageScript(uri, text string) bool {
	if s.fileComponent(uri) == nil {
		return true
	}
	for _, d := range pageScriptDecls(text) {
		if d.Kind == pagescript.Ref || d.Kind == pagescript.Computed {
			return true
		}
		if d.Kind == pagescript.Func && regexp.MustCompile(`@[\w.:-]+\s*=\s*["']\s*`+regexp.QuoteMeta(d.Name)+`\b`).MatchString(text) {
			return true
		}
	}
	return false
}

// pageFields are the page's exported fields the script may read, by
// name.
func pageFields(t *typeInfo) []*fieldInfo {
	if t == nil {
		return nil
	}
	var out []*fieldInfo
	for _, f := range t.Fields {
		if f.Name == "" || !isUpper(f.Name[0]) || f.Tag == "-" {
			continue // unexported, or never sent
		}
		out = append(out, f)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// pageSetupCompletion completes in a page's <script setup>: ctx's
// members, a ref's .value, and else what the script has in scope.
func (s *lsp) pageSetupCompletion(uri, text string, from, to, off int) []map[string]any {
	decls := pageScriptDecls(text)
	items := []map[string]any{}
	i := off
	for i > from && isIdentByte(text[i-1]) {
		i--
	}
	before := strings.TrimRight(text[from:i], " \t")
	if strings.HasSuffix(before, ".") {
		obj := strings.TrimRight(before[:len(before)-1], " \t")
		j := len(obj)
		for j > 0 && isIdentByte(obj[j-1]) {
			j--
		}
		name := obj[j:]
		if j > 0 && obj[j-1] == '.' {
			return nil // a member's member: the editor's own
		}
		if ctxNames(text, decls, from, to)[name] {
			for _, m := range ctxMembers {
				items = append(items, map[string]any{"label": m.name, "kind": 10, "detail": m.detail, "documentation": memberDoc(m.detail, m.doc, m.example)})
			}
			return items
		}
		for _, d := range decls {
			if d.Name == name && (d.Kind == pagescript.Ref || d.Kind == pagescript.Computed) {
				return []map[string]any{{"label": "value", "kind": 10, "detail": name + ".value", "documentation": "The ref's value: read it, or set it to change the page at once."}}
			}
		}
		return nil
	}
	for _, v := range pageScope {
		items = append(items, map[string]any{"label": v.name, "kind": 3, "detail": v.detail, "documentation": memberDoc(v.detail, v.doc, v.example)})
	}
	for _, d := range decls {
		kind, detail := 6, "const "+d.Name+" = ref("+d.Expr+")"
		switch d.Kind {
		case pagescript.Computed:
			detail = "const " + d.Name + " = computed(…)"
		case pagescript.Func:
			kind, detail = 3, "function "+d.Name
		}
		items = append(items, map[string]any{"label": d.Name, "kind": kind, "detail": detail, "documentation": "The page script's own."})
	}
	t := s.ownerOf(uri)
	if t != nil {
		for _, m := range t.handlers() {
			items = append(items, map[string]any{"label": m.Name, "kind": 3, "detail": m.Signature, "documentation": handlerDoc(t, m)})
		}
	}
	for _, f := range pageFields(t) {
		items = append(items, map[string]any{"label": f.Name, "kind": 5, "detail": tsType(f.Type), "documentation": fieldDoc(t, f)})
	}
	return items
}

func handlerDoc(t *typeInfo, m *methodInfo) map[string]any {
	v := "```go\n" + m.Signature + "\n```\nThe page's Go handler, a live event: `await " + m.Name + "(…)` resolves to `null`, or to `{ error, errors }` when it failed. Pass `ctx` (or a form) to send a form's fields, as `@submit=\"" + m.Name + "\"` does."
	if m.Doc != "" {
		v += "\n\n" + m.Doc
	}
	return map[string]any{"kind": "markdown", "value": v}
}

func fieldDoc(t *typeInfo, f *fieldInfo) map[string]any {
	v := "```go\n" + t.Name + "." + f.Name + " " + f.Type + "\n```\nThe page's field, as JSON: sent with the page and each patch, read-only here."
	if f.Doc != "" {
		v += "\n\n" + f.Doc
	}
	return map[string]any{"kind": "markdown", "value": v}
}

// pageSetupHover describes a page script's name under the cursor: a
// scope function, a member of ctx, a Go handler or field.
func (s *lsp) pageSetupHover(uri, text string, from, to, off int) (string, int, int, bool) {
	at, end := off, off
	for at > from && isIdentByte(text[at-1]) {
		at--
	}
	for end < to && isIdentByte(text[end]) {
		end++
	}
	if at == end {
		return "", 0, 0, false
	}
	word := text[at:end]
	if at > from && text[at-1] == '.' {
		j := at - 1
		for j > from && isIdentByte(text[j-1]) {
			j--
		}
		if ctxNames(text, pageScriptDecls(text), from, to)[text[j:at-1]] {
			for _, m := range ctxMembers {
				if m.name == word {
					return memberDoc(m.detail, m.doc, m.example)["value"].(string), at, end, true
				}
			}
		}
		return "", 0, 0, false
	}
	for _, v := range pageScope {
		if v.name == word {
			return memberDoc(v.detail, v.doc, v.example)["value"].(string), at, end, true
		}
	}
	t := s.ownerOf(uri)
	if t == nil {
		return "", 0, 0, false
	}
	for _, m := range t.handlers() {
		if m.Name == word {
			return handlerDoc(t, m)["value"].(string), at, end, true
		}
	}
	for _, f := range pageFields(t) {
		if f.Name == word {
			return fieldDoc(t, f)["value"].(string), at, end, true
		}
	}
	return "", 0, 0, false
}

// diagnosePageSetup reports ctx.member that ctx doesn't have.
func diagnosePageSetup(text string, from, to int) []diag {
	names := ctxNames(text, pageScriptDecls(text), from, to)
	var known []string
	for _, m := range ctxMembers {
		known = append(known, m.name)
	}
	body := stripComments(text[from:to])
	var out []diag
	for _, m := range reCtxUse.FindAllStringSubmatchIndex(body, -1) {
		obj, member := body[m[2]:m[3]], body[m[4]:m[5]]
		if !names[obj] || containsStr(known, member) {
			continue
		}
		msg := fmt.Sprintf("%s.%s: ctx has no %s (it has event, el, form, fields and value)", obj, member, member)
		if dm := didYouMean(member, known); dm != "" {
			msg = fmt.Sprintf("%s.%s: ctx has no %s (did you mean %s?)", obj, member, member, dm)
		}
		out = append(out, diag{from + m[4], from + m[5], msg})
	}
	return out
}

func containsStr(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}
