package devtool

import (
	"fmt"
	"path"
	"regexp"
	"sort"
	"strings"
)

// A template imports Go helpers in its <script setup> as it does
// components: import { Commas, Tone } from "@/handlers/shared", or a whole
// package under a name, import format from "@/handlers/format", read as
// format.Date(x). The same name form imports a folder's components, as
// <ui.Card>.

var reSpaceImport = regexp.MustCompile(`(?m)(?:^|;)[ \t]*import\s+([a-z_][\w$]*)\s+from\s*["']([^"']+)["']`)

// spacesOf are the template's imports under a lowercase name.
func spacesOf(text string) []tplImport {
	from, to, ok := setupRange(text)
	if !ok {
		return nil
	}
	var out []tplImport
	for _, m := range reSpaceImport.FindAllStringSubmatchIndex(text[from:to], -1) {
		spec := goSpec(text[from+m[4] : from+m[5]])
		if !localSpec(spec) && !goPackage(spec) {
			continue
		}
		out = append(out, tplImport{name: text[from+m[2] : from+m[3]], spec: spec, at: from + m[2], to: from + m[3]})
	}
	return out
}

// importedHelpers are the Go helpers the template imports, by the name it
// writes: Commas, Tone.Success, format.Date.
func (s *lsp) importedHelpers(uri, text string) map[string]helperInfo {
	from, to, ok := setupRange(text)
	if !ok {
		return nil
	}
	file, mod := uriPath(uri), modulePath(s.root)
	out := map[string]helperInfo{}
	of := func(spec string) map[string]helperInfo {
		_, dir := helperTarget(s.root, mod, file, spec)
		return packageHelperInfo(dir)
	}
	for _, m := range reNamedImport.FindAllStringSubmatch(text[from:to], -1) {
		if !localSpec(m[2]) && !namedGoImport(m[2]) {
			continue
		}
		hs := of(m[2])
		for _, n := range reBracedName.FindAllString(m[1], -1) {
			for name, h := range hs {
				if name == n || strings.HasPrefix(name, n+".") {
					out[name] = h
				}
			}
		}
	}
	for _, sp := range spacesOf(text) {
		for name, h := range of(sp.spec) {
			out[sp.name+"."+name] = h
		}
	}
	return out
}

// dottedAt is the name around off, dots included (format.Date), and its
// range; to stops at off when cut is set, for completion.
func dottedAt(text string, off int, cut bool) (string, int, int) {
	at, to := off, off
	for at > 0 && (isNameByte(text[at-1]) || text[at-1] == '.') {
		at--
	}
	if !cut {
		for to < len(text) && isNameByte(text[to]) {
			to++
		}
	}
	return text[at:to], at, to
}

func (s *lsp) importedHelperAt(uri, text string, off int) (string, helperInfo, int, int, bool) {
	if from, to, ok := setupRange(text); ok && off >= from && off <= to {
		return "", helperInfo{}, 0, 0, false
	}
	hs := s.importedHelpers(uri, text)
	if len(hs) == 0 {
		return "", helperInfo{}, 0, 0, false
	}
	name, at, to := dottedAt(text, off, false)
	if h, ok := hs[name]; ok {
		return name, h, at, to, true
	}
	return "", helperInfo{}, 0, 0, false
}

func (s *lsp) importedHelperHover(uri, text string, off int) (string, int, int, bool) {
	_, h, at, to, ok := s.importedHelperAt(uri, text, off)
	if !ok {
		return "", 0, 0, false
	}
	v := "```go\n" + h.sig + "\n```"
	if h.doc != "" {
		v += "\n\n" + strings.TrimSpace(h.doc)
	}
	return v, at, to, true
}

// importedHelperCompletion lists a namespace's or enum type's helpers
// after its dot: format.|, Tone.|.
func (s *lsp) importedHelperCompletion(uri, text string, off int) ([]map[string]any, bool) {
	if from, to, ok := setupRange(text); ok && off >= from && off <= to {
		return nil, false
	}
	word, at, _ := dottedAt(text, off, true)
	dot := strings.LastIndexByte(word, '.')
	if dot < 0 {
		return nil, false
	}
	prefix := word[:dot+1]
	hs := s.importedHelpers(uri, text)
	var items []map[string]any
	r := rng{offsetPos(text, at+dot+1), offsetPos(text, off)}
	for name, h := range hs {
		rest, ok := strings.CutPrefix(name, prefix)
		if !ok {
			continue
		}
		label := rest
		if i := strings.IndexByte(rest, '.'); i >= 0 {
			label = rest[:i] // an enum type under a namespace: format.Tone
		}
		kind := 3 // function
		if h.value {
			kind = 21 // constant
		}
		if label != rest {
			kind = 13 // enum
		}
		items = append(items, map[string]any{"label": label, "kind": kind, "detail": h.sig, "documentation": h.doc,
			"sortText": label, "textEdit": map[string]any{"range": r, "newText": label}})
	}
	if len(items) == 0 {
		return nil, false
	}
	sort.Slice(items, func(i, j int) bool { return items[i]["label"].(string) < items[j]["label"].(string) })
	return dedupe(items), true
}

func dedupe(items []map[string]any) []map[string]any {
	var out []map[string]any
	for i, it := range items {
		if i > 0 && it["label"] == items[i-1]["label"] {
			continue
		}
		out = append(out, it)
	}
	return out
}

// spaceComponents are the components a name import brings: <ui.Card>.
func (s *lsp) spaceComponents(uri string, sp tplImport) []*compInfo {
	if localSpec(sp.spec) {
		return s.folderComponents(uri, sp.spec)
	}
	for _, p := range s.kitPackages() {
		if p.path == sp.spec {
			return p.comps
		}
	}
	return nil
}

// spaceTagCompletion lists a name import's components after <ui.
func (s *lsp) spaceTagCompletion(uri, text string, off int) ([]map[string]any, bool) {
	word, at, _ := dottedAt(text, off, true)
	if at == 0 || text[at-1] != '<' {
		return nil, false
	}
	ns, _, ok := strings.Cut(word, ".")
	if !ok {
		return nil, false
	}
	for _, sp := range spacesOf(text) {
		if sp.name != ns {
			continue
		}
		r := rng{offsetPos(text, at+len(ns)+1), offsetPos(text, off)}
		items := []map[string]any{}
		for _, c := range s.spaceComponents(uri, sp) {
			items = append(items, map[string]any{"label": c.Name, "kind": 10, "detail": sp.spec, "documentation": c.Doc,
				"textEdit": map[string]any{"range": r, "newText": c.Name}})
		}
		return items, true
	}
	return nil, false
}

// diagnoseHelperImports reports helpers and name imports a template
// doesn't use, and a <ui.X> its import lacks.
func (s *lsp) diagnoseHelperImports(uri, text string) []diag {
	from, to, ok := setupRange(text)
	if !ok {
		return nil
	}
	body := text[:from] + strings.Repeat(" ", to-from) + text[to:]
	var out []diag
	hs := s.importedHelpers(uri, text)
	for _, im := range importsOf(text) {
		if !im.named || !isHelperName(hs, im.name) {
			continue
		}
		if !regexp.MustCompile(`(^|[^\w.$])` + regexp.QuoteMeta(im.name) + `\b`).MatchString(body) {
			spec := im.spec
			if localSpec(spec) {
				spec = path.Dir(spec) // the folder the braces name
			}
			out = append(out, diag{im.at, im.to, fmt.Sprintf("%s is imported from %q but unused; use it, or take it out of the braces", im.name, spec)})
		}
	}
	for _, sp := range spacesOf(text) {
		if !strings.Contains(body, sp.name+".") {
			out = append(out, diag{sp.at, sp.to, fmt.Sprintf("import %s from %q is unused; write <%s.Name> or %s.Name, or remove the import", sp.name, sp.spec, sp.name, sp.name)})
		}
		comps := s.spaceComponents(uri, sp)
		if len(comps) == 0 {
			continue
		}
		have := map[string]bool{}
		var names []string
		for _, c := range comps {
			have[c.Name] = true
			names = append(names, c.Name)
		}
		for _, m := range regexp.MustCompile(`<`+regexp.QuoteMeta(sp.name)+`\.([A-Za-z_][\w]*)`).FindAllStringSubmatchIndex(body, -1) {
			n := body[m[2]:m[3]]
			if !have[n] {
				msg := fmt.Sprintf("<%s.%s>: %q has no component %s", sp.name, n, sp.spec, n)
				if dm := didYouMean(n, names); dm != "" {
					msg += fmt.Sprintf(" (did you mean %s?)", dm)
				}
				out = append(out, diag{m[0] + 1, m[3], msg})
			}
		}
	}
	return out
}

func isHelperName(hs map[string]helperInfo, n string) bool {
	for name := range hs {
		if name == n || strings.HasPrefix(name, n+".") {
			return true
		}
	}
	return false
}
