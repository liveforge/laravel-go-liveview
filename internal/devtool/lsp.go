package devtool

import (
	"bufio"
	"encoding/json"
	"fmt"
	"github.com/liveforge/laravel-go-liveview/internal/tmplcheck"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"runtime/debug"
	"slices"
	"strconv"
	"strings"
	"sync"
	"unicode/utf16"
	"unicode/utf8"
)

// lsp is `live lsp`: a language server for templates over stdio. It
// completes component tags (adding their import) and their props, shows a prop's Go type and doc
// on hover, jumps from a tag or prop to its Go struct or field, and
// reports unknown components and missing required props as you type.
// Components are read from the module's Go source, so a new struct or
// field shows up on save, without a build.
type lsp struct {
	out  io.Writer
	mu   sync.Mutex
	root string
	docs map[string]string // uri -> text

	comps map[string]*compInfo
	kits  map[string]*compInfo // a kit's component, by package dir and import name
	dirs  map[string]string    // a package's dir, by import path
	pkgs  []kitPkg             // the component packages of the modules go.mod requires
	types map[string]*typeInfo
	funcs []appFunc
	sent  sendInfo
	stamp string
	held  bool            // see hold
	ui    map[string]bool // see inUI
}

// ServeLSP runs the language server on r and w until exit.
func ServeLSP(r io.Reader, w io.Writer) error {
	s := &lsp{out: w, docs: map[string]string{}}
	br := bufio.NewReader(r)
	for {
		body, err := readMessage(br)
		if err != nil {
			if err == io.EOF {
				return nil
			}
			return err
		}
		var m struct {
			ID     *json.RawMessage `json:"id"`
			Method string           `json:"method"`
			Params json.RawMessage  `json:"params"`
		}
		if json.Unmarshal(body, &m) != nil {
			continue
		}
		if m.Method == "exit" {
			return nil
		}
		result, err := s.safeHandle(m.Method, m.Params)
		if m.ID == nil {
			continue // a notification
		}
		resp := map[string]any{"jsonrpc": "2.0", "id": m.ID}
		if err != nil {
			resp["error"] = map[string]any{"code": -32601, "message": err.Error()}
		} else {
			resp["result"] = result
		}
		s.send(resp)
	}
}

// safeHandle answers a request whose handling panicked with an error,
// so one bad document (a template half typed) doesn't end the server
// and with it the editor's completion for every file.
func (s *lsp) safeHandle(method string, params json.RawMessage) (result any, err error) {
	defer func() {
		if r := recover(); r != nil {
			fmt.Fprintf(os.Stderr, "live lsp: %s panicked: %v\n%s", method, r, debug.Stack())
			result, err = nil, fmt.Errorf("live lsp: %s: %v", method, r)
		}
	}()
	if strings.HasPrefix(method, "textDocument/") || strings.HasPrefix(method, "workspace/") {
		defer s.hold()()
	}
	return s.handle(method, params)
}

func readMessage(r *bufio.Reader) ([]byte, error) {
	n := -1
	for {
		line, err := r.ReadString('\n')
		if err != nil {
			return nil, err
		}
		line = strings.TrimSpace(line)
		if line == "" {
			break
		}
		if v, ok := strings.CutPrefix(strings.ToLower(line), "content-length:"); ok {
			n, _ = strconv.Atoi(strings.TrimSpace(v))
		}
	}
	if n < 0 {
		return nil, fmt.Errorf("lsp: no Content-Length")
	}
	b := make([]byte, n)
	_, err := io.ReadFull(r, b)
	return b, err
}

func (s *lsp) send(v any) {
	b, _ := json.Marshal(v)
	s.mu.Lock()
	defer s.mu.Unlock()
	fmt.Fprintf(s.out, "Content-Length: %d\r\n\r\n%s", len(b), b)
}

type position struct {
	Line      int `json:"line"`
	Character int `json:"character"`
}

type rng struct {
	Start position `json:"start"`
	End   position `json:"end"`
}

type docPos struct {
	TextDocument struct {
		URI string `json:"uri"`
	} `json:"textDocument"`
	Position position `json:"position"`
}

func (s *lsp) handle(method string, params json.RawMessage) (any, error) {
	switch method {
	case "initialize":
		var p struct {
			RootURI string `json:"rootUri"`
		}
		json.Unmarshal(params, &p)
		s.root = moduleOf(uriPath(p.RootURI))
		return map[string]any{
			"capabilities": map[string]any{
				"textDocumentSync":           1, // full
				"completionProvider":         map[string]any{"triggerCharacters": []string{"<", "-", " ", ":", "@", "\"", "'", ".", "(", "/", "{"}},
				"hoverProvider":              true,
				"definitionProvider":         true,
				"codeActionProvider":         true,
				"renameProvider":             true,
				"inlayHintProvider":          true,
				"signatureHelpProvider":      map[string]any{"triggerCharacters": []string{"(", ","}},
				"documentFormattingProvider": true,
			},
			"serverInfo": map[string]any{"name": "live"},
		}, nil
	case "initialized", "$/cancelRequest", "workspace/didChangeConfiguration", "textDocument/didSave", "workspace/didChangeWatchedFiles":
		if method == "textDocument/didSave" || method == "workspace/didChangeWatchedFiles" {
			s.refreshAll()
		}
		return nil, nil
	case "shutdown":
		return nil, nil
	case "textDocument/didOpen":
		var p struct {
			TextDocument struct {
				URI, Text string
			} `json:"textDocument"`
		}
		json.Unmarshal(params, &p)
		s.setDoc(p.TextDocument.URI, p.TextDocument.Text)
		return nil, nil
	case "textDocument/didChange":
		var p struct {
			TextDocument   struct{ URI string }    `json:"textDocument"`
			ContentChanges []struct{ Text string } `json:"contentChanges"`
		}
		json.Unmarshal(params, &p)
		if n := len(p.ContentChanges); n > 0 {
			s.setDoc(p.TextDocument.URI, p.ContentChanges[n-1].Text)
		}
		return nil, nil
	case "textDocument/didClose":
		var p struct {
			TextDocument struct{ URI string } `json:"textDocument"`
		}
		json.Unmarshal(params, &p)
		delete(s.docs, p.TextDocument.URI)
		s.publish(p.TextDocument.URI, "")
		return nil, nil
	case "textDocument/completion":
		var p docPos
		json.Unmarshal(params, &p)
		return s.completion(p), nil
	case "textDocument/hover":
		var p docPos
		json.Unmarshal(params, &p)
		return s.hover(p), nil
	case "textDocument/inlayHint":
		var p struct {
			TextDocument struct{ URI string } `json:"textDocument"`
		}
		json.Unmarshal(params, &p)
		return s.inlayHints(p.TextDocument.URI), nil
	case "textDocument/signatureHelp":
		var p docPos
		json.Unmarshal(params, &p)
		return s.signatureHelp(p), nil
	case "textDocument/definition":
		var p docPos
		json.Unmarshal(params, &p)
		return s.definition(p), nil
	case "textDocument/codeAction":
		var p codeActionParams
		json.Unmarshal(params, &p)
		return s.codeActions(p), nil
	case "textDocument/rename":
		var p renameParams
		json.Unmarshal(params, &p)
		return s.rename(p)
	case "textDocument/formatting":
		var p struct {
			TextDocument struct{ URI string } `json:"textDocument"`
		}
		json.Unmarshal(params, &p)
		return s.format(p.TextDocument.URI), nil
	}
	if strings.HasPrefix(method, "$/") {
		return nil, nil
	}
	return nil, fmt.Errorf("unsupported: %s", method)
}

// components re-reads the module's components when a Go file changed.
func (s *lsp) components() map[string]*compInfo {
	if s.held && s.comps != nil {
		return s.comps
	}
	if s.root == "" {
		s.root = moduleOf(".")
	}
	if st := stamp(s.root, ".go", ".html"); st != s.stamp || s.comps == nil {
		s.stamp, s.comps, s.types, s.sent = st, index(s.root), typesIndex(s.root), sends(s.root)
		inferLive(s.root, s.comps, s.types)
		s.kits, s.pkgs = nil, nil
		withOptions(s.comps, s.pkgDir)
		s.funcs = appFuncs(s.root)
	}
	return s.comps
}

// hold reads the module's files for changes now and not again until the
// function it returns runs: one request asks for the components many
// times, and looking takes as long as walking the module.
func (s *lsp) hold() (release func()) {
	if s.held {
		return func() {}
	}
	s.components()
	s.held = true
	return func() { s.held = false }
}

func (s *lsp) setDoc(uri, text string) {
	s.docs[uri] = text
	s.publish(uri, text)
}

func (s *lsp) refreshAll() {
	for uri, text := range s.docs {
		s.publish(uri, text)
	}
}

func (s *lsp) publish(uri, text string) {
	diags := []map[string]any{}
	if text != "" {
		errs, warns := s.check(uri, text)
		for severity, ds := range map[int][]diag{1: errs, 2: warns} {
			for _, d := range ds {
				diags = append(diags, map[string]any{
					"range": rng{offsetPos(text, d.at), offsetPos(text, d.to)}, "severity": severity,
					"source": "live", "message": d.msg,
				})
			}
		}
	}
	s.send(map[string]any{"jsonrpc": "2.0", "method": "textDocument/publishDiagnostics",
		"params": map[string]any{"uri": uri, "diagnostics": diags}})
}

// check is what is wrong with a template: what the engine would refuse,
// and what it would take but is likely a mistake. The editor and live vet
// both show it.
func (s *lsp) check(uri, text string) (errs, warns []diag) {
	defer s.hold()()
	errs = append(s.diagnose(text), s.diagnoseEvents(uri, text)...)
	errs = append(errs, s.diagnoseImports(uri, text)...)
	errs = append(errs, s.diagnoseHelperImports(uri, text)...)
	errs = append(errs, s.diagnoseSetup(uri, text)...)
	errs = append(errs, s.diagnoseRanges(uri, text)...)
	comps := s.components()
	errs = append(errs, s.diagnoseAsync(text)...)
	errs = append(errs, diagnoseModels(uriPath(uri), text, comps, s.types)...)
	errs = append(errs, s.diagnoseAttrs(text)...)
	errs = append(errs, diagnoseUnclosed(text)...)
	events, warns := s.diagnoseComponentEvents(text)
	errs = append(errs, events...)
	errs = append(errs, s.diagnoseFields(uri, text)...)
	warns = append(warns, s.slotWarnings(text)...)
	warns = append(warns, blankInputs(uriPath(uri), text, comps, s.types)...)
	for _, p := range tmplcheck.PaddedStrings(text) {
		warns = append(warns, diag{p.At, p.To, p.Message()})
	}
	return errs, warns
}

type diag struct {
	at, to int
	msg    string
}

// diagnose reports what the template compiler would refuse at startup.
func (s *lsp) diagnose(text string) []diag {
	comps := s.componentsFor(text)
	out := layoutDiagnostics(text, comps)
	imported := map[string]bool{}
	for _, im := range importsOf(text) {
		imported[im.name] = !isIslandSpec(im.spec) && !goPackage(im.spec) // a kit's: checked when the app starts
	}
	for _, t := range scanTags(text) {
		name := t.component()
		if name == "" || strings.HasPrefix(t.name, "x-") || builtin[t.name] {
			continue // diagnoseImports, or built in
		}
		if ok, in := imported[t.name]; in && !ok && comps[name] == nil {
			continue // an island, or a kit's component the editor can't read
		}
		c, ok := comps[name]
		if _, in := imported[t.name]; !ok && !in && s.inUI(t.name) {
			continue // the kit's: diagnoseImports says what to import
		}
		if !ok {
			msg := fmt.Sprintf("<%s>: no component %s", t.name, t.name)
			var names []string
			for _, tag := range sortedTags(comps) {
				names = append(names, comps[tag].Name)
			}
			if dm := didYouMean(t.name, names); dm != "" {
				msg += fmt.Sprintf(" (did you mean %s?)", dm)
			} else {
				msg += fmt.Sprintf(": define a struct %s embedding live.Component", t.name)
			}
			out = append(out, diag{t.nameAt, t.nameTo, msg})
			continue
		}
		set := map[string]bool{}
		for _, a := range t.attrs {
			set[a.prop()] = true
			if a.valAt < 0 || strings.HasPrefix(a.name, ":") {
				continue
			}
			val := text[a.valAt:a.valTo]
			if strings.Contains(val, "{{") {
				continue
			}
			for _, p := range c.Props {
				if p.Name == a.prop() && len(p.Options) > 0 && !slices.Contains(optionValues(p.Options), val) {
					typ := p.Type[strings.LastIndex(p.Type, ".")+1:]
					msg := fmt.Sprintf("%q isn't %s: it is %s", val, article(typ), orList(optionValues(p.Options)))
					if dm := didYouMean(val, optionValues(p.Options)); dm != "" {
						msg += fmt.Sprintf(" (did you mean %s?)", dm)
					}
					out = append(out, diag{a.valAt, a.valTo, msg})
				}
			}
		}
		for _, p := range c.Props {
			if p.Required && !set[p.Name] && !set["v-bind"] {
				out = append(out, diag{t.nameAt, t.nameTo, fmt.Sprintf("<%s>: %s is required", t.name, p.Name)})
			}
		}
	}
	return append(out, s.diagnoseSlots(text)...)
}

func (s *lsp) completion(p docPos) any {
	text := s.docs[p.TextDocument.URI]
	off := posOffset(text, p.Position)
	comps := s.components()
	items := []map[string]any{}

	if items, ok := s.setupCompletion(p.TextDocument.URI, text, off); ok {
		return items
	}
	if ts, ok := s.templateNameCompletion(p.TextDocument.URI, text, off); ok {
		return ts
	}
	if cs, ok := s.choiceCompletion(text, off); ok {
		return cs
	}
	if hs, ok := s.importedHelperCompletion(p.TextDocument.URI, text, off); ok {
		return hs
	}
	if ts, ok := s.spaceTagCompletion(p.TextDocument.URI, text, off); ok {
		return ts
	}
	if ms, ok := s.helperMemberCompletion(text, off); ok {
		return ms
	}
	if ms, ok := s.modelCompletion(p.TextDocument.URI, text, off); ok {
		return ms
	}
	if fs, ok := s.fieldCompletion(p.TextDocument.URI, text, off); ok {
		if fs == nil {
			fs = items
		}
		return fs
	}

	// A component tag being typed: after '<', capitalized. Picking one
	// adds its import.
	i := off
	for i > 0 && isNameByte(text[i-1]) {
		i--
	}
	if i > 0 && text[i-1] == '<' && (i == off || text[i] >= 'A' && text[i] <= 'Z') {
		r := rng{offsetPos(text, i), p.Position}
		imported := map[string]bool{}
		for _, im := range importsOf(text) {
			imported[im.name] = true
		}
		own := s.fileComponent(p.TextDocument.URI)
		for _, tag := range sortedTags(comps) {
			c := comps[tag]
			item := map[string]any{
				"label": c.Name, "kind": 10, "detail": c.Name + kindLabel(c),
				"documentation": c.Doc, "textEdit": map[string]any{"range": r, "newText": c.Name},
			}
			if !imported[c.Name] && (own == nil || own.Name != c.Name) {
				if l := s.importLine(p.TextDocument.URI, tag); l != "" {
					item["additionalTextEdits"] = []any{importEdit(text, l)}
					item["detail"] = l
				}
			}
			items = append(items, item)
		}
		return items
	}

	if ev, ok := s.eventCompletion(p.TextDocument.URI, text, off, p.Position); ok {
		return ev
	}
	if sl, ok := s.slotCompletion(text, off); ok {
		return sl
	}

	// A prop inside a component tag: its name, or the value of one
	// with options.
	comps = s.componentsFor(text)
	for _, t := range scanTags(text) {
		if off <= t.nameTo || off >= t.end && t.end != len(text) {
			continue
		}
		c := comps[t.component()]
		if c == nil {
			return items
		}
		for _, a := range t.attrs {
			if a.valAt >= 0 && off >= a.valAt && off <= a.valTo {
				if strings.HasPrefix(a.name, ":") {
					return items
				}
				for _, pr := range c.Props {
					if pr.Name != a.prop() {
						continue
					}
					r := rng{offsetPos(text, a.valAt), offsetPos(text, a.valTo)}
					for i, o := range pr.Options {
						detail := pr.Type
						if o.Name != "" {
							detail = o.Name + " " + pr.Type
						}
						if pr.HasDefault && pr.Default == o.Value {
							detail += " (default)"
						}
						items = append(items, map[string]any{
							"label": o.Value, "kind": 20, "detail": detail, "documentation": o.Doc,
							"sortText": fmt.Sprintf("%03d", i), "filterText": o.Value,
							"textEdit": map[string]any{"range": r, "newText": o.Value},
						})
					}
				}
				return items
			}
		}
		set := map[string]bool{}
		for _, a := range t.attrs {
			if !(off >= a.nameAt && off <= a.nameTo) {
				set[a.prop()] = true
			}
		}
		for _, pr := range c.Props {
			if set[pr.Name] {
				continue
			}
			sort := "1"
			if pr.Required {
				sort = "0"
			}
			items = append(items, map[string]any{
				"label": pr.Name, "kind": 5, "detail": propDetail(pr), "documentation": pr.Doc,
				"insertText": pr.Name + `="$1"`, "insertTextFormat": 2, "sortText": sort + pr.Name,
			}, map[string]any{
				"label": ":" + pr.Name, "kind": 5, "detail": propDetail(pr) + " (a Go expression)",
				"documentation": pr.Doc, "insertText": ":" + pr.Name + `="$1"`, "insertTextFormat": 2,
				"sortText": "2" + pr.Name,
			})
		}
		items = append(items, s.asyncItem(c, set)...)
		items = append(items, confirmItems(t)...)
		return append(append(items, s.modelItem(p.TextDocument.URI, text, t, set)...), directiveItems(set, true)...)
	}
	return append(append(items, plainConfirmItems(text, off)...), s.plainModelItem(p.TextDocument.URI, text, off)...)
}

func kindLabel(c *compInfo) string {
	if c.Live && c.Why != "" {
		return " (live component: because of " + c.Why + ")"
	}
	if c.Live {
		return " (live component)"
	}
	return " (component)"
}

func propDetail(p propInfo) string {
	d := p.Field + " " + p.Type
	if p.Required {
		d += ", required"
	}
	if p.HasDefault {
		d += fmt.Sprintf(", default %q", p.Default)
	}
	return d
}

// at finds the component, and prop if any, under the cursor.
func (s *lsp) at(p docPos) (*compInfo, *propInfo, int, int) {
	text := s.docs[p.TextDocument.URI]
	off := posOffset(text, p.Position)
	comps := s.componentsFor(text)
	for _, t := range scanTags(text) {
		if off < t.start || off > t.end {
			continue
		}
		c := comps[t.component()]
		if c == nil {
			return nil, nil, 0, 0
		}
		if off <= t.nameTo {
			return c, nil, t.nameAt, t.nameTo
		}
		for _, a := range t.attrs {
			if off >= a.nameAt && off <= a.nameTo {
				for i := range c.Props {
					if c.Props[i].Name == a.prop() {
						return c, &c.Props[i], a.nameAt, a.nameTo
					}
				}
			}
		}
		return nil, nil, 0, 0
	}
	return nil, nil, 0, 0
}

func (s *lsp) hover(p docPos) any {
	if v, at, to, ok := s.setupHover(p.TextDocument.URI, s.docs[p.TextDocument.URI], posOffset(s.docs[p.TextDocument.URI], p.Position)); ok {
		text := s.docs[p.TextDocument.URI]
		return map[string]any{
			"contents": map[string]any{"kind": "markdown", "value": v},
			"range":    rng{offsetPos(text, at), offsetPos(text, to)},
		}
	}
	if v, at, to, ok := s.importedHelperHover(p.TextDocument.URI, s.docs[p.TextDocument.URI], posOffset(s.docs[p.TextDocument.URI], p.Position)); ok {
		text := s.docs[p.TextDocument.URI]
		return map[string]any{
			"contents": map[string]any{"kind": "markdown", "value": v},
			"range":    rng{offsetPos(text, at), offsetPos(text, to)},
		}
	}
	if v, at, to, ok := s.helperHover(s.docs[p.TextDocument.URI], posOffset(s.docs[p.TextDocument.URI], p.Position)); ok {
		text := s.docs[p.TextDocument.URI]
		return map[string]any{
			"contents": map[string]any{"kind": "markdown", "value": v},
			"range":    rng{offsetPos(text, at), offsetPos(text, to)},
		}
	}
	if f, m, at, to := s.fieldAt(p.TextDocument.URI, posOffset(s.docs[p.TextDocument.URI], p.Position)); f != nil || m != nil {
		text := s.docs[p.TextDocument.URI]
		v, doc := "", ""
		if f != nil {
			v, doc = f.Name+" "+f.Type, f.Doc
		} else {
			v, doc = m.Signature, m.Doc
		}
		v = "```go\n" + v + "\n```"
		if doc != "" {
			v += "\n\n" + doc
		}
		return map[string]any{
			"contents": map[string]any{"kind": "markdown", "value": v},
			"range":    rng{offsetPos(text, at), offsetPos(text, to)},
		}
	}
	if m, at, to := s.handlerAt(p); m != nil {
		text := s.docs[p.TextDocument.URI]
		v := "```go\n" + m.Signature + "\n```"
		if m.Doc != "" {
			v += "\n\n" + m.Doc
		}
		return map[string]any{
			"contents": map[string]any{"kind": "markdown", "value": v},
			"range":    rng{offsetPos(text, at), offsetPos(text, to)},
		}
	}
	if text := s.docs[p.TextDocument.URI]; text != "" {
		if c, e, at, to := s.componentEventAt(text, posOffset(text, p.Position)); e != nil {
			return map[string]any{
				"contents": map[string]any{"kind": "markdown", "value": emitHover(c, e)},
				"range":    rng{offsetPos(text, at), offsetPos(text, to)},
			}
		}
		if c, slot, row, attr, at, to := s.slotAttrAt(text, posOffset(text, p.Position)); row != nil {
			return map[string]any{
				"contents": map[string]any{"kind": "markdown", "value": slotHover(c, slot, row, attr)},
				"range":    rng{offsetPos(text, at), offsetPos(text, to)},
			}
		}
	}
	if m, at, to := s.asyncAt(s.docs[p.TextDocument.URI], posOffset(s.docs[p.TextDocument.URI], p.Position)); m != nil {
		text := s.docs[p.TextDocument.URI]
		return map[string]any{
			"contents": map[string]any{"kind": "markdown", "value": "```go\n" + m.Signature + "\n```\n\n" + asyncDoc},
			"range":    rng{offsetPos(text, at), offsetPos(text, to)},
		}
	}
	if doc, at, to := s.delayAt(s.docs[p.TextDocument.URI], posOffset(s.docs[p.TextDocument.URI], p.Position)); doc != "" {
		text := s.docs[p.TextDocument.URI]
		return map[string]any{
			"contents": map[string]any{"kind": "markdown", "value": doc},
			"range":    rng{offsetPos(text, at), offsetPos(text, to)},
		}
	}
	if doc, at, to := confirmAt(s.docs[p.TextDocument.URI], posOffset(s.docs[p.TextDocument.URI], p.Position)); doc != "" {
		text := s.docs[p.TextDocument.URI]
		return map[string]any{
			"contents": map[string]any{"kind": "markdown", "value": doc},
			"range":    rng{offsetPos(text, at), offsetPos(text, to)},
		}
	}
	c, pr, at, to := s.at(p)
	if c == nil {
		return nil
	}
	text := s.docs[p.TextDocument.URI]
	var b strings.Builder
	if pr != nil {
		fmt.Fprintf(&b, "```go\n%s %s\n```\n", pr.Field, pr.Type)
		if pr.Required {
			b.WriteString("Required. ")
		}
		if pr.HasDefault {
			fmt.Fprintf(&b, "Default `%s`. ", pr.Default)
		}
		if len(pr.Options) > 0 {
			b.WriteString("\n\nOne of:\n")
			for _, o := range pr.Options {
				fmt.Fprintf(&b, "- `%s`", o.Value)
				if o.Doc != "" {
					b.WriteString(" — " + o.Doc)
				}
				b.WriteString("\n")
			}
		}
		if pr.Doc != "" {
			b.WriteString("\n\n" + pr.Doc)
		}
	} else {
		fmt.Fprintf(&b, "```go\ntype %s struct //%s\n```\n", c.Name, kindLabel(c))
		if c.Doc != "" {
			b.WriteString(c.Doc + "\n\n")
		}
		for _, pr := range c.Props {
			fmt.Fprintf(&b, "- `%s` %s\n", pr.Name, propDetail(pr))
		}
		for _, sl := range c.Slots {
			if sl == "" {
				b.WriteString("- children\n")
			} else {
				fmt.Fprintf(&b, "- `<slot:%s>`\n", sl)
			}
		}
	}
	return map[string]any{
		"contents": map[string]any{"kind": "markdown", "value": b.String()},
		"range":    rng{offsetPos(text, at), offsetPos(text, to)},
	}
}

func (s *lsp) definition(p docPos) any {
	if text := s.docs[p.TextDocument.URI]; text != "" {
		if _, h, _, _, ok := s.importedHelperAt(p.TextDocument.URI, text, posOffset(text, p.Position)); ok {
			pos := position{h.line, 0}
			return map[string]any{"uri": pathURI(h.file), "range": rng{pos, pos}}
		}
		if f := s.importTarget(p.TextDocument.URI, text, posOffset(text, p.Position)); f != "" {
			return map[string]any{"uri": pathURI(f), "range": rng{}}
		}
	}
	s.components()
	if f, _, _ := s.appFuncAt(s.docs[p.TextDocument.URI], posOffset(s.docs[p.TextDocument.URI], p.Position)); f != nil {
		pos := position{f.line - 1, f.col - 1}
		return map[string]any{"uri": pathURI(f.file), "range": rng{pos, pos}}
	}
	if f, m, _, _ := s.fieldAt(p.TextDocument.URI, posOffset(s.docs[p.TextDocument.URI], p.Position)); f != nil || m != nil {
		file, line, col := "", 0, 0
		if f != nil {
			file, line, col = f.File, f.Line, f.Col
		} else {
			file, line, col = m.File, m.Line, m.Col
		}
		if file == "" {
			return nil // the library's
		}
		pos := position{line - 1, col - 1}
		return map[string]any{"uri": pathURI(file), "range": rng{pos, pos}}
	}
	if m, _, _ := s.handlerAt(p); m != nil {
		pos := position{m.Line - 1, m.Col - 1}
		return map[string]any{"uri": pathURI(m.File), "range": rng{pos, pos}}
	}
	if text := s.docs[p.TextDocument.URI]; text != "" {
		if _, e, _, _ := s.componentEventAt(text, posOffset(text, p.Position)); e != nil {
			pos := position{e.Line - 1, e.Col - 1}
			return map[string]any{"uri": pathURI(e.File), "range": rng{pos, pos}}
		}
		if _, _, _, attr, _, _ := s.slotAttrAt(text, posOffset(text, p.Position)); attr != nil {
			pos := position{attr.Line - 1, attr.Col - 1}
			return map[string]any{"uri": pathURI(attr.File), "range": rng{pos, pos}}
		}
	}
	if m, _, _ := s.asyncAt(s.docs[p.TextDocument.URI], posOffset(s.docs[p.TextDocument.URI], p.Position)); m != nil {
		pos := position{m.Line - 1, m.Col - 1}
		return map[string]any{"uri": pathURI(m.File), "range": rng{pos, pos}}
	}
	c, pr, _, _ := s.at(p)
	if c == nil {
		return nil
	}
	file, line, col := c.File, c.Line, c.Col
	if pr != nil {
		line, col = pr.Line, pr.Col
		if pr.File != "" { // the component's at the root of this one
			file = pr.File
		}
	}
	pos := position{line - 1, col - 1}
	return map[string]any{"uri": pathURI(file), "range": rng{pos, pos}}
}

// moduleOf is the directory of the go.mod at or above dir.
func moduleOf(dir string) string {
	if dir == "" {
		dir = "."
	}
	dir, _ = filepath.Abs(dir)
	for d := dir; ; {
		if _, err := os.Stat(filepath.Join(d, "go.mod")); err == nil {
			return d
		}
		up := filepath.Dir(d)
		if up == d {
			return dir
		}
		d = up
	}
}

func uriPath(uri string) string {
	u, err := url.Parse(uri)
	if err != nil || u.Scheme != "file" {
		return ""
	}
	return filepath.FromSlash(u.Path)
}

func pathURI(p string) string {
	return (&url.URL{Scheme: "file", Path: filepath.ToSlash(p)}).String()
}

// LSP positions count UTF-16 code units.

func posOffset(text string, p position) int {
	off, line := 0, 0
	for line < p.Line {
		k := strings.IndexByte(text[off:], '\n')
		if k < 0 {
			return len(text)
		}
		off += k + 1
		line++
	}
	for units := 0; off < len(text) && text[off] != '\n' && units < p.Character; {
		r, n := utf8.DecodeRuneInString(text[off:])
		units += len(utf16.Encode([]rune{r}))
		off += n
	}
	return off
}

func offsetPos(text string, off int) position {
	if off > len(text) {
		off = len(text)
	}
	line := strings.Count(text[:off], "\n")
	start := strings.LastIndexByte(text[:off], '\n') + 1
	return position{line, len(utf16.Encode([]rune(text[start:off])))}
}

// pascal is the struct name of a tag: cart-item is CartItem.
func pascal(tag string) string {
	var b strings.Builder
	for _, part := range strings.Split(tag, "-") {
		if part != "" {
			b.WriteString(strings.ToUpper(part[:1]) + part[1:])
		}
	}
	return b.String()
}
