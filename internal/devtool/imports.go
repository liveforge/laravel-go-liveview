package devtool

import (
	"fmt"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
)

// A template imports the components it uses in its <script setup>:
// import CartItem from "./cart_item".

type tplImport struct {
	name, spec string
	at, to     int  // the import statement, or the name in braces
	named      bool // one of import { A, B } from "…"
}

var reImport = regexp.MustCompile(`(?m)(?:^|;)[ \t]*(import\s+([A-Z][\w$]*)\s+from\s*["']([^"']+)["'])`)

// importsOf is the default imports of the file's <script setup>.
func importsOf(text string) []tplImport {
	from, to, ok := setupRange(text)
	if !ok {
		return nil
	}
	var out []tplImport
	for _, m := range reImport.FindAllStringSubmatchIndex(text[from:to], -1) {
		out = append(out, tplImport{name: text[from+m[4] : from+m[5]], spec: goSpec(text[from+m[6] : from+m[7]]), at: from + m[2], to: from + m[3]})
	}
	for _, m := range reNamedImport.FindAllStringSubmatchIndex(text[from:to], -1) {
		spec := goSpec(text[from+m[4] : from+m[5]])
		names := reBracedName.FindAllStringIndex(text[from+m[2]:from+m[3]], -1)
		folder := localSpec(spec) && path.Ext(spec) == ""
		if folder {
			for _, n := range names {
				if c := text[from+m[2]+n[0]]; c < 'A' || c > 'Z' {
					folder = false // a script's: import { a } from "./util"
				}
			}
		}
		if !folder && !namedGoImport(spec) {
			continue // a script's: import { ref } from "vue"
		}
		for _, n := range names {
			at := from + m[2] + n[0]
			name, one := text[at:from+m[2]+n[1]], spec
			if folder {
				one = strings.TrimSuffix(spec, "/") + "/" + strings.ReplaceAll(kebab(name), "-", "_")
			}
			out = append(out, tplImport{name: name, spec: one, at: at, to: from + m[2] + n[1], named: true})
		}
	}
	return out
}

var (
	reNamedImport = regexp.MustCompile(`(?m)(?:^|;)[ \t]*import\s*\{([^}]*)\}\s*from\s*["']([^"']+)["']`)
	reBracedName  = regexp.MustCompile(`[A-Za-z_$][\w$]*`)
)

// localSpec is a path in the app: ./x, ../x or @/x.
func localSpec(spec string) bool {
	return strings.HasPrefix(spec, "./") || strings.HasPrefix(spec, "../") || strings.HasPrefix(spec, "@/")
}

// namedGoImport is whether import { … } from spec names a Go package's
// components, as the Vite plugin reads it: a path of at least
// host/owner/repo, which npm's chart.js/auto isn't.
func namedGoImport(spec string) bool {
	return goPackage(spec) && strings.Count(goSpec(spec), "/") >= 2
}

// uiPath is the library's kit of components, which templates import as
// live/ui.
const uiPath = modPath + "/ui"

// movedKit is the kit's package before it moved into the library; the
// engine reads an import of it as one of ui for a release.
const movedKit = "github.com/liveforge/liveui/components"

// goSpec is the Go package an import's path names: live/ui (live/ is
// short for the library's module, as the engine reads it) and the moved
// kit are the library's ui package; any other path is itself.
func goSpec(spec string) string {
	if rest, ok := strings.CutPrefix(spec, "live/"); ok && rest != "" {
		return modPath + "/" + rest
	}
	if spec == movedKit {
		return uiPath
	}
	return spec
}

// shortSpec is how a template writes the Go package path: live/ui for
// the library's packages, any other as it is.
func shortSpec(path string) string {
	if rest, ok := strings.CutPrefix(path, modPath+"/"); ok {
		return "live/" + rest
	}
	return path
}

// goPackage reports whether spec is a Go package, such as a component
// kit's: github.com/acme/kit/charts.
func goPackage(spec string) bool {
	first, rest, ok := strings.Cut(goSpec(spec), "/")
	return ok && rest != "" && strings.Contains(first, ".") && !strings.HasPrefix(first, ".")
}

func isIslandSpec(spec string) bool {
	switch path.Ext(spec) {
	case ".vue", ".jsx", ".tsx":
		return true
	}
	return false
}

// isComponentName is a tag spelled like a component: <CartItem>, not
// <DIV>.
func isComponentName(name string) bool {
	return name != "" && name[0] >= 'A' && name[0] <= 'Z' && strings.ToUpper(name) != name
}

// importSpec is how the template at file imports the component template
// at tpl: "./components/card".
func importSpec(file, tpl string) string {
	r, err := filepath.Rel(filepath.Dir(file), strings.TrimSuffix(tpl, ".html"))
	if err != nil {
		return ""
	}
	r = filepath.ToSlash(r)
	if !strings.HasPrefix(r, "../") {
		r = "./" + r
	}
	return r
}

// importLine is the import of the component with tag, from the file at
// uri, or "" when its template is not found.
func (s *lsp) importLine(uri, tag string) string {
	tpl, ok := templateFiles(s.root)[tag]
	if !ok {
		return ""
	}
	file := uriPath(uri)
	spec := importSpec(file, tpl)
	// Up and over: from the app's root instead, as it reads the same
	// from any folder.
	if strings.HasPrefix(spec, "../") && atRoot(s.root, file) == s.root {
		if r, err := filepath.Rel(s.root, strings.TrimSuffix(tpl, ".html")); err == nil && !strings.HasPrefix(r, "..") {
			spec = "@/" + filepath.ToSlash(r)
		}
	}
	return fmt.Sprintf("import %s from %q", pascal(tag), spec)
}

// inUI reports whether liveview's own kit has a component of this name.
func (s *lsp) inUI(name string) bool {
	if s.ui == nil {
		s.ui = map[string]bool{}
		dir := s.pkgDir(modPath + "/ui")
		entries, _ := os.ReadDir(dir)
		for _, e := range entries {
			if n := e.Name(); dir != "" && strings.HasSuffix(n, ".go") && !strings.HasSuffix(n, "_test.go") {
				for _, c := range fileComponents(filepath.Join(dir, n)) {
					s.ui[c.Name] = true
				}
			}
		}
	}
	return s.ui[name]
}

// importEdit adds line to the file's <script setup>, or adds one.
func importEdit(text, line string) map[string]any {
	if from, _, ok := setupRange(text); ok {
		p := offsetPos(text, from)
		return map[string]any{"range": rng{p, p}, "newText": "\n  " + line}
	}
	p := offsetPos(text, 0)
	return map[string]any{"range": rng{p, p}, "newText": "<script setup>\n  " + line + "\n</script>\n\n"}
}

// builtin are the tags the engine provides, used without an import.
var builtin = map[string]bool{"Suspense": true}

// diagnoseImports reports <x-…> tags, component tags no import names,
// and imports no tag uses.
func (s *lsp) diagnoseImports(uri, text string) []diag {
	var out []diag
	imps := importsOf(text)
	byName := map[string]tplImport{}
	for _, im := range imps {
		byName[im.name] = im
	}
	own := s.fileComponent(uri)
	used := map[string]bool{}
	for _, t := range scanTags(text) {
		if strings.HasPrefix(t.name, "x-") {
			tag := t.component()
			if tag == "" {
				continue
			}
			msg := fmt.Sprintf("<%s>: components are imported; write <%s>", t.name, pascal(tag))
			if l := s.importLine(uri, tag); l != "" {
				msg += " and add " + l + " to <script setup>"
			}
			out = append(out, diag{t.nameAt, t.nameTo, msg})
			continue
		}
		used[t.name] = true
		if _, ok := byName[t.name]; ok || own != nil && own.Name == t.name || !isComponentName(t.name) || builtin[t.name] {
			continue
		}
		msg := fmt.Sprintf("<%s> is not imported", t.name)
		if l := s.importLine(uri, kebab(t.name)); l != "" {
			msg += "; add " + l + " to <script setup>"
		} else if s.inUI(t.name) {
			msg += fmt.Sprintf("; add import { %s } from \"live/ui\" to <script setup>", t.name)
		}
		out = append(out, diag{t.nameAt, t.nameTo, msg})
	}
	hs := s.importedHelpers(uri, text)
	for _, im := range imps {
		if im.named && isHelperName(hs, im.name) {
			continue // diagnoseHelperImports'
		}
		if !used[im.name] && (isIslandSpec(im.spec) || goPackage(im.spec) || strings.HasPrefix(im.spec, ".") && (path.Ext(im.spec) == "" || path.Ext(im.spec) == ".html")) {
			msg := fmt.Sprintf("import %s from %q is unused; write <%s>, or remove the import", im.name, im.spec, im.name)
			if im.named {
				msg = fmt.Sprintf("%s is imported from %q but unused; write <%s>, or take it out of the braces", im.name, im.spec, im.name)
			}
			out = append(out, diag{im.at, im.to, msg})
		}
	}
	return out
}
