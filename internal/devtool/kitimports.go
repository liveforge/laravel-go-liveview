package devtool

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

// kitPkg is a package of components in a module go.mod requires (the
// library's ui, or another kit), as a template imports it.
type kitPkg struct {
	path  string // github.com/liveforge/laravel-go-liveview/ui
	dir   string
	comps []*compInfo
}

// kitPackages are the library's ui package and the component packages
// of the modules go.mod requires directly that build on the library.
func (s *lsp) kitPackages() []kitPkg {
	s.components()
	if s.pkgs != nil {
		return s.pkgs
	}
	s.pkgs = []kitPkg{}
	mods := directRequires(s.root)
	if len(mods) == 0 {
		return s.pkgs
	}
	cmd := exec.Command("go", append([]string{"list", "-m", "-f", "{{.Path}} {{.Dir}}"}, mods...)...)
	cmd.Dir = s.root
	out, _ := cmd.Output()
	for _, l := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		mod, dir, ok := strings.Cut(l, " ")
		if ok && mod == modPath && dir != "" {
			// Only its ui: its examples and tests hold components too.
			s.pkgs = append(s.pkgs, modulePackages(uiPath, filepath.Join(dir, "ui"))...)
			continue
		}
		if !ok || dir == "" || mod == modPath || strings.HasPrefix(mod, modPath+"/") || !strings.Contains(string(readOr(filepath.Join(dir, "go.mod"))), modPath) {
			continue
		}
		s.pkgs = append(s.pkgs, modulePackages(mod, dir)...)
	}
	sort.Slice(s.pkgs, func(i, j int) bool { return s.pkgs[i].path < s.pkgs[j].path })
	return s.pkgs
}

// modulePackages are a module's packages that hold components, leaving
// out internal ones, test data and nested modules (its examples).
func modulePackages(mod, dir string) []kitPkg {
	var out []kitPkg
	filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err != nil || !d.IsDir() {
			return nil
		}
		if p != dir {
			if n := d.Name(); strings.HasPrefix(n, ".") || n == "internal" || n == "testdata" || n == "node_modules" || isFile(filepath.Join(p, "go.mod")) {
				return filepath.SkipDir
			}
		}
		ents, _ := os.ReadDir(p)
		var comps []*compInfo
		for _, e := range ents {
			if n := e.Name(); strings.HasSuffix(n, ".go") && !strings.HasSuffix(n, "_test.go") {
				comps = append(comps, fileComponents(filepath.Join(p, n))...)
			}
		}
		if len(comps) > 0 {
			rel, _ := filepath.Rel(dir, p)
			path := mod
			if rel != "." {
				path += "/" + filepath.ToSlash(rel)
			}
			sort.Slice(comps, func(i, j int) bool { return comps[i].Name < comps[j].Name })
			out = append(out, kitPkg{path: path, dir: p, comps: comps})
		}
		return nil
	})
	return out
}

func isFile(p string) bool {
	st, err := os.Stat(p)
	return err == nil && !st.IsDir()
}

// directRequires are the modules go.mod requires, leaving out indirect ones.
func directRequires(root string) []string {
	var out []string
	block := false
	for _, l := range strings.Split(string(readOr(filepath.Join(root, "go.mod"))), "\n") {
		l = strings.TrimSpace(l)
		switch {
		case l == "require (":
			block = true
			continue
		case block && l == ")":
			block = false
			continue
		case strings.HasPrefix(l, "require "):
			l = strings.TrimPrefix(l, "require ")
		case !block:
			continue
		}
		if f := strings.Fields(l); len(f) >= 2 && !strings.Contains(l, "// indirect") {
			out = append(out, f[0])
		}
	}
	return out
}

// packageItems complete an import's path with the kits' component
// packages, each listing its components.
func (s *lsp) packageItems(text string, from, off int, typed string) []map[string]any {
	var items []map[string]any
	for _, p := range s.kitPackages() {
		path := shortSpec(p.path)
		if !strings.HasPrefix(path, typed) && !strings.HasPrefix(p.path, typed) {
			continue
		}
		names := make([]string, len(p.comps))
		for i, c := range p.comps {
			names[i] = c.Name
		}
		items = append(items, map[string]any{"label": path, "kind": 9, "sortText": "3" + path,
			"detail":   strings.Join(names, ", "),
			"textEdit": map[string]any{"range": rng{offsetPos(text, from), offsetPos(text, off)}, "newText": path}})
	}
	return items
}

var (
	reImportName = regexp.MustCompile(`(?:^|[;\n])[ \t]*import[ \t]+([A-Za-z_$][\w$]*)?$`)
	reImportRest = regexp.MustCompile(`^[\w$]*[ \t]+from[ \t]*["']([^"'\n]*)["']`)
)

// importNameCompletion completes the name after import: every component
// the app and its kits hold, each written with the path that imports it.
// Where the line already names its path, only that path's components,
// and only the name.
func (s *lsp) importNameCompletion(uri, text string, from, off int) ([]map[string]any, bool) {
	if items, ok := s.bracedNameCompletion(uri, text, from, off); ok {
		return items, true
	}
	m := reImportName.FindStringSubmatchIndex(text[from:off])
	if m == nil {
		return nil, false
	}
	start := off
	if m[2] >= 0 {
		start = from + m[2]
	}
	end := off
	for end < len(text) && isIdentByte(text[end]) {
		end++
	}
	given := ""
	if r := reImportRest.FindStringSubmatch(text[off:min(len(text), off+300)]); r != nil {
		given = goSpec(r[1])
	}
	taken := map[string]bool{}
	for _, im := range importsOf(text) {
		taken[im.name] = true
	}
	r := rng{offsetPos(text, start), offsetPos(text, end)}
	items := []map[string]any{}
	add := func(c *compInfo, path, sort string) {
		if taken[c.Name] || given != "" && given != goSpec(path) {
			return
		}
		insert := c.Name
		if given == "" {
			insert += ` from "` + shortSpec(path) + `"`
		}
		items = append(items, map[string]any{"label": c.Name, "kind": 7, "detail": shortSpec(path), "sortText": sort + c.Name,
			"documentation": c.Doc, "textEdit": map[string]any{"range": r, "newText": insert}})
	}
	for _, c := range s.components() {
		if path := s.ownPath(c); path != "" && !strings.HasSuffix(uriPath(uri), filepath.FromSlash(strings.TrimPrefix(path, "@/"))+".html") {
			add(c, path, "0")
		}
	}
	for _, p := range s.kitPackages() {
		for _, c := range p.comps {
			add(c, p.path, "1")
		}
	}
	return items, true
}

// ownPath is the @/ path that imports one of the app's components: its
// template beside its Go file.
func (s *lsp) ownPath(c *compInfo) string {
	if c.File == "" {
		return ""
	}
	tpl := filepath.Join(filepath.Dir(c.File), strings.ReplaceAll(kebab(c.Name), "-", "_")+".html")
	if !isFile(tpl) {
		return ""
	}
	rel, err := filepath.Rel(s.root, strings.TrimSuffix(tpl, ".html"))
	if err != nil || strings.HasPrefix(rel, "..") {
		return ""
	}
	return "@/" + filepath.ToSlash(rel)
}

// kitTemplate is the template of the component name imports from the Go
// package spec: Row from …/components is …/components/row.html, and
// LiveuiDialog is the kit's Dialog.
func (s *lsp) kitTemplate(name, spec string) string {
	dir := s.pkgDir(spec)
	if dir == "" {
		return ""
	}
	names := []string{name}
	if a := kitAlias(spec); len(name) > len(a) && strings.EqualFold(name[:len(a)], a) {
		names = append(names, name[len(a):])
	}
	for _, n := range names {
		if p := filepath.Join(dir, strings.ReplaceAll(kebab(n), "-", "_")+".html"); isFile(p) {
			return p
		}
	}
	return ""
}

var (
	reBracesOpen = regexp.MustCompile(`(?:^|[;\n])[ \t]*import\s*\{[^}]*?([A-Za-z_$][\w$]*)?$`)
	reBracesRest = regexp.MustCompile(`^[\w$]*[^}]*\}\s*from\s*["']([^"'\n]*)["']`)
)

// bracedNameCompletion completes a name in import { … }: the components
// of the package the line names, or, before its path is written, every
// kit's. Only the name goes in; one named already is left out.
func (s *lsp) bracedNameCompletion(uri, text string, from, off int) ([]map[string]any, bool) {
	m := reBracesOpen.FindStringSubmatchIndex(text[from:off])
	if m == nil {
		return nil, false
	}
	start := off
	if m[2] >= 0 {
		start = from + m[2]
	}
	end := off
	for end < len(text) && isIdentByte(text[end]) {
		end++
	}
	given := ""
	if r := reBracesRest.FindStringSubmatch(text[off:min(len(text), off+300)]); r != nil {
		given = goSpec(r[1])
	}
	taken := map[string]bool{}
	for _, im := range importsOf(text) {
		taken[im.name] = true
	}
	r := rng{offsetPos(text, start), offsetPos(text, end)}
	items := []map[string]any{}
	if given != "" {
		_, dir := helperTarget(s.root, modulePath(s.root), uriPath(uri), given)
		seen := map[string]bool{}
		for name, h := range packageHelperInfo(dir) {
			name, _, _ = strings.Cut(name, ".") // Tone, for Tone.Success
			if taken[name] || seen[name] {
				continue
			}
			seen[name] = true
			kind := 3
			if h.value {
				kind = 21
			}
			if name != h.goName {
				kind, h.sig = 13, "type "+name
			}
			items = append(items, map[string]any{"label": name, "kind": kind, "detail": h.sig, "sortText": "~" + name,
				"documentation": h.doc, "textEdit": map[string]any{"range": r, "newText": name}})
		}
	}
	if localSpec(given) {
		for _, c := range s.folderComponents(uri, given) {
			if !taken[c.Name] {
				items = append(items, map[string]any{"label": c.Name, "kind": 7, "detail": given, "sortText": c.Name,
					"documentation": c.Doc, "textEdit": map[string]any{"range": r, "newText": c.Name}})
			}
		}
		return items, true
	}
	for _, p := range s.kitPackages() {
		if given != "" && p.path != given {
			continue
		}
		for _, c := range p.comps {
			if taken[c.Name] {
				continue
			}
			items = append(items, map[string]any{"label": c.Name, "kind": 7, "detail": shortSpec(p.path), "sortText": c.Name,
				"documentation": c.Doc, "textEdit": map[string]any{"range": r, "newText": c.Name}})
		}
	}
	return items, true
}

// folderComponents are the components whose templates are in the folder
// spec names from the template at uri, leaving that template out.
func (s *lsp) folderComponents(uri, spec string) []*compInfo {
	file := uriPath(uri)
	var dir string
	if strings.HasPrefix(spec, "@/") {
		dir = atTarget(s.root, file, spec[2:])
	} else {
		dir = filepath.Join(filepath.Dir(file), filepath.FromSlash(spec))
	}
	ents, _ := os.ReadDir(dir)
	var out []*compInfo
	for _, e := range ents {
		n := e.Name()
		if !strings.HasSuffix(n, ".html") || filepath.Join(dir, n) == file {
			continue
		}
		if c := s.components()[strings.ReplaceAll(strings.TrimSuffix(n, ".html"), "_", "-")]; c != nil {
			out = append(out, c)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}
