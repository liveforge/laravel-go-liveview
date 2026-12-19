package devtool

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

// emitInfo is an event a live component emits: live.Emit(ctx, "name", args…).
type emitInfo struct {
	Name      string
	Args      []string // the emitted values, as written
	Method    string   // the method that emits it
	File      string
	Line, Col int // of the Emit call
}

// componentEvents finds, for each component, the events its methods
// emit, reading each component's package once.
func componentEvents(comps map[string]*compInfo) {
	byDir := map[string]map[string]*compInfo{}
	for _, c := range comps {
		dir := filepath.Dir(c.File)
		if byDir[dir] == nil {
			byDir[dir] = map[string]*compInfo{}
		}
		byDir[dir][c.Name] = c
	}
	for dir, named := range byDir {
		files, _ := filepath.Glob(filepath.Join(dir, "*.go"))
		for _, path := range files {
			if strings.HasSuffix(path, "_test.go") {
				continue
			}
			src, err := os.ReadFile(path)
			if err != nil || !strings.Contains(string(src), "Emit(") {
				continue
			}
			fset := token.NewFileSet()
			f, _ := parser.ParseFile(fset, path, src, parser.SkipObjectResolution)
			if f == nil {
				continue
			}
			alias := ""
			for _, im := range f.Imports {
				if p, _ := strconv.Unquote(im.Path.Value); p == livePath {
					alias = "live"
					if im.Name != nil {
						alias = im.Name.Name
					}
				}
			}
			if alias == "" || alias == "_" {
				continue
			}
			for _, d := range f.Decls {
				fn, ok := d.(*ast.FuncDecl)
				if !ok || fn.Recv == nil || len(fn.Recv.List) == 0 || fn.Body == nil {
					continue
				}
				recv := fn.Recv.List[0].Type
				if st, ok := recv.(*ast.StarExpr); ok {
					recv = st.X
				}
				id, ok := recv.(*ast.Ident)
				if !ok || named[id.Name] == nil {
					continue
				}
				c := named[id.Name]
				ast.Inspect(fn.Body, func(n ast.Node) bool {
					call, ok := n.(*ast.CallExpr)
					if !ok || len(call.Args) < 2 {
						return true
					}
					sel, ok := call.Fun.(*ast.SelectorExpr)
					if !ok || sel.Sel.Name != "Emit" {
						return true
					}
					if x, ok := sel.X.(*ast.Ident); !ok || x.Name != alias {
						return true
					}
					lit, ok := call.Args[1].(*ast.BasicLit)
					if !ok || lit.Kind != token.STRING {
						return true
					}
					name, err := strconv.Unquote(lit.Value)
					if err != nil || name == "" {
						return true
					}
					for _, e := range c.Events {
						if e.Name == name {
							return true
						}
					}
					var args []string
					for _, a := range call.Args[2:] {
						args = append(args, types.ExprString(a))
					}
					pos := fset.Position(call.Pos())
					c.Events = append(c.Events, emitInfo{Name: name, Args: args, Method: fn.Name.Name, File: path, Line: pos.Line, Col: pos.Column})
					return true
				})
			}
		}
	}
	for _, c := range comps {
		sort.Slice(c.Events, func(i, j int) bool { return c.Events[i].Name < c.Events[j].Name })
	}
}

func (c *compInfo) event(name string) *emitInfo {
	for i := range c.Events {
		if c.Events[i].Name == name {
			return &c.Events[i]
		}
	}
	return nil
}

// detail is how an event reads: emitted by Save(id, name).
func (e emitInfo) detail() string {
	return "emitted by " + e.Method + "(" + strings.Join(e.Args, ", ") + ")"
}

// engineDOMEvents are the events the engine refuses on a live
// component's tag (its events.go domEvents).
var engineDOMEvents = map[string]bool{
	"click": true, "dblclick": true, "submit": true, "change": true, "input": true,
	"keydown": true, "keyup": true, "focus": true, "blur": true,
	"mouseenter": true, "mouseleave": true,
}

// eventName is the event an attribute handles: @success and lv:success
// are success.
func eventName(attr string) string {
	return strings.TrimPrefix(strings.TrimPrefix(attr, "@"), "lv:")
}

// liveComponentTag is the live component a tag is, if it is one.
func (s *lsp) liveComponentTag(text string, t xtag) *compInfo {
	if t.name == "" || t.name[0] < 'A' || t.name[0] > 'Z' {
		return nil
	}
	if c := s.componentsFor(text)[t.component()]; c != nil && c.Live {
		return c
	}
	return nil
}

// emitItems are a live component's events, for @ on its tag.
func emitItems(c *compInfo, r rng) []map[string]any {
	items := []map[string]any{}
	for _, e := range c.Events {
		items = append(items, map[string]any{
			"label": "@" + e.Name, "kind": 23, "detail": e.detail(),
			"documentation": c.Name + " emits " + e.Name + "; the handler gets " + gets(e) + ".",
			"textEdit":      map[string]any{"range": r, "newText": "@" + e.Name + `="$1"`}, "insertTextFormat": 2,
			"command": map[string]any{"title": "Suggest", "command": "editor.action.triggerSuggest"},
		})
	}
	return items
}

func gets(e emitInfo) string {
	if len(e.Args) == 0 {
		return "no values"
	}
	return strings.Join(e.Args, ", ")
}

// componentEventAt is the live component event whose @name is under off.
func (s *lsp) componentEventAt(text string, off int) (c *compInfo, e *emitInfo, at, to int) {
	for _, t := range scanTags(text) {
		if off < t.nameTo || off > t.end {
			continue
		}
		lc := s.liveComponentTag(text, t)
		if lc == nil {
			return nil, nil, 0, 0
		}
		for _, a := range t.attrs {
			if isEventAttr(a.name) && off >= a.nameAt && off <= a.nameTo {
				if ev := lc.event(eventName(a.name)); ev != nil {
					return lc, ev, a.nameAt, a.nameTo
				}
			}
		}
		return nil, nil, 0, 0
	}
	return nil, nil, 0, 0
}

func emitHover(c *compInfo, e *emitInfo) string {
	call := "live.Emit(ctx, " + strconv.Quote(e.Name)
	for _, a := range e.Args {
		call += ", " + a
	}
	return "```go\n" + call + ")\n```\n" + c.Name + "." + e.Method + " emits " + e.Name + "; the handler gets " + gets(*e) + "."
}

// diagnoseComponentEvents checks the @events on live component tags:
// errors the engine raises at startup (a DOM event, a value that isn't
// a handler's name), and warnings for an event the component never
// emits, which the engine ignores without a word.
func (s *lsp) diagnoseComponentEvents(text string) (errs, warns []diag) {
	for _, t := range scanTags(text) {
		c := s.liveComponentTag(text, t)
		if c == nil {
			continue
		}
		var names []string
		for _, e := range c.Events {
			names = append(names, e.Name)
		}
		for _, a := range t.attrs {
			if !isEventAttr(a.name) {
				continue
			}
			ev := eventName(a.name)
			if ev == "" {
				continue // still being typed
			}
			if engineDOMEvents[strings.Split(ev, ".")[0]] {
				errs = append(errs, diag{a.nameAt, a.nameTo, fmt.Sprintf("<%s %s>: %s is a live component, so its DOM events are its own: handle them in its template (or live.Emit a named event)", t.name, a.name, c.Name)})
				continue
			}
			val := ""
			if a.valAt >= 0 {
				val = strings.TrimSpace(text[a.valAt:a.valTo])
			}
			if !isExportedIdent(val) {
				at, to := a.nameAt, a.nameTo
				if a.valAt >= 0 {
					at, to = a.valAt, a.valTo
				}
				errs = append(errs, diag{at, to, fmt.Sprintf("<%s %s=%q>: name a handler, as @%s=\"Drop\"; it gets the emitted values", t.name, a.name, val, ev)})
			}
			if len(c.Events) > 0 && c.event(ev) == nil {
				msg := fmt.Sprintf("<%s %s>: %s never emits %s, so this handler never runs", t.name, a.name, c.Name, ev)
				if dm := didYouMean(ev, names); dm != "" {
					msg += fmt.Sprintf(" (did you mean %s?)", dm)
				}
				warns = append(warns, diag{a.nameAt, a.nameTo, msg})
			}
		}
	}
	return errs, warns
}

func isExportedIdent(s string) bool {
	if s == "" || s[0] < 'A' || s[0] > 'Z' {
		return false
	}
	for i := 0; i < len(s); i++ {
		if !isIdentByte(s[i]) {
			return false
		}
	}
	return true
}
