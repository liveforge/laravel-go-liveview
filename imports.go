package live

import (
	"fmt"
	"io/fs"
	"path"
	"regexp"
	"sort"
	"strings"
)

// Component imports. A template uses another component by importing it in
// its <script setup>, the way a Vue single-file component does:
//
//	<script setup>
//	import CartItem from "./cart_item"
//	</script>
//
// The path is the component's template without .html, relative to the
// importing file, or from the app's root with @/: the folder of go.mod
// ("@/handlers/components/card"), or the templates' root
// ("@/components/card" in resources/views). The tag <CartItem> exists only in that file. A page may
// hold a <script setup> of imports only.
//
// A component of a Go package, such as liveview's ui kit or another
// module's, is imported by its package and its name:
//
//	import { Button, Dialog } from "live/ui"
//	import Chart from "github.com/acme/kit/charts"
//
// live/ is short for liveview's own module. When the app has a Dialog of
// its own, another module's is imported with that module's name before
// it: import KitDialog from "github.com/acme/kit/components".

// importedComponent is a component a template imports.
type importedComponent struct {
	name, spec string // CartItem, "./cart_item"
	tag        string // cart-item
	line       int
}

// importResolver tells component imports from other imports.
type importResolver struct {
	fsys  fs.FS
	comps map[string]*componentType
	paths map[string]string // tag → its template file
	files map[string]string // template file → tag
	vite  bool
	app   string // the main module's path in fsys, when templates are co-located
}

// atPath is where @/rest names in fsys: from the app's root (co-located
// templates are mounted under the module's path), else the templates'.
func (r *importResolver) atPath(rest string) string {
	rest = path.Clean(rest)
	if r.app != "" {
		p := path.Join(r.app, rest)
		for _, q := range []string{p, p + ".html"} {
			if _, ok := r.files[q]; ok {
				return p
			}
			if _, err := fs.Stat(r.fsys, q); err == nil {
				return p
			}
		}
	}
	return rest
}

// libModule is liveview's own module. A template names its packages by
// the short form live/…: import { Button } from "live/ui" is its ui
// package, as "@/" names the app's root.
const libModule = "github.com/liveforge/laravel-go-liveview"

// movedPackages are component packages that moved into liveview. A
// template that still names one gets the new package, unless the old
// package registered components of its own (an app still on it).
var movedPackages = map[string]string{
	"github.com/liveforge/liveui/components": libModule + "/ui",
}

// goSpec is the Go package spec names: live/ui as liveview's ui, a moved
// package as where it went, any other spec as it is.
func (r *importResolver) goSpec(spec string) string {
	if rest, ok := strings.CutPrefix(spec, "live/"); ok && rest != "" {
		return libModule + "/" + rest
	}
	if to, ok := movedPackages[spec]; ok && len(r.componentsOf(spec)) == 0 {
		return to
	}
	return spec
}

var importFrom = regexp.MustCompile(`(\bfrom\s*)(["'])([^"'\n]+)(["'])`)

// goSpecs writes each import's path in setup as goSpec reads it, so
// live/ui and a moved package resolve as their full paths.
func (r *importResolver) goSpecs(setup string) string {
	return importFrom.ReplaceAllStringFunc(setup, func(m string) string {
		s := importFrom.FindStringSubmatch(m)
		if to := r.goSpec(s[3]); to != s[3] {
			return s[1] + s[2] + to + s[4]
		}
		return m
	})
}

// namesTemplate reports whether a component template elsewhere has p's
// name: an @/ path that misses it is a wrong path, not Vite's alias.
func (r *importResolver) namesTemplate(p string) bool {
	base := path.Base(p)
	for f := range r.files {
		if path.Base(f) == base {
			return true
		}
	}
	return false
}

// spec is how file imports the template or script to (without .html):
// ./ beside it, @/ from the app's root when it is elsewhere in a
// co-located app, ../ otherwise.
func (r *importResolver) spec(file, to string) string {
	rel := relPath(path.Dir(file), to)
	if r.app != "" && strings.HasPrefix(rel, "../") {
		if rest, ok := strings.CutPrefix(to, r.app+"/"); ok {
			return "@/" + rest
		}
	}
	return rel
}

var (
	defaultImport = regexp.MustCompile(`(?m)(?:^|;)[ \t]*import\s+([A-Z][\w$]*)\s+from\s*["']([^"']+)["']`)
	// namedImport brings several of a Go package's components:
	// import { Row, Col } from "live/ui".
	// spaceImport brings a whole package or folder under a name:
	// import ui from "live/ui".
	spaceImport = regexp.MustCompile(`(?m)(?:^|;)[ \t]*import\s+([a-z_][\w$]*)\s+from\s*["']([^"']+)["']`)
	namedImport = regexp.MustCompile(`(?m)(?:^|;)[ \t]*import\s*\{([^}]*)\}\s*from\s*["']([^"']+)["']`)
)

// resolve says whether spec, imported by file, is a component, and which.
func (r *importResolver) resolve(file, spec string, ln int) (string, bool, error) {
	var p string
	switch {
	case strings.HasPrefix(spec, "@/"):
		p = r.atPath(spec[2:]) // from the app's root
	case strings.HasPrefix(spec, "./"), strings.HasPrefix(spec, "../"):
		p = path.Join(path.Dir(file), spec)
	default:
		return "", false, nil // a package
	}
	switch path.Ext(p) {
	case "":
		p += ".html"
	case ".html":
	default:
		return "", false, nil // a script or a stylesheet
	}
	if tag, ok := r.files[p]; ok {
		return tag, true, nil
	}
	if _, err := fs.Stat(r.fsys, p); err == nil {
		base := strings.TrimSuffix(path.Base(p), ".html")
		return "", false, fmt.Errorf("%s:%d: import from %q: %s has no component struct: define a struct %s embedding live.Component, and run the app with laravel live:dev or the live command, or add var _ = live.Register[%s]()",
			file, ln, spec, p, pascal(base), pascal(base))
	}
	if r.vite && strings.HasPrefix(spec, "@/") && !r.namesTemplate(p) {
		return "", false, nil // Vite's alias, if not a template
	}
	if path.Ext(spec) == "" && r.vite {
		for _, ext := range []string{".js", ".mjs", ".ts", ".mts", ".jsx", ".tsx"} {
			if _, err := fs.Stat(r.fsys, strings.TrimSuffix(p, ".html")+ext); err == nil {
				return "", false, nil
			}
		}
	}
	var specs []string
	for f := range r.files {
		to := strings.TrimSuffix(f, ".html")
		specs = append(specs, relPath(path.Dir(file), to))
		if sp := r.spec(file, to); strings.HasPrefix(sp, "@/") {
			specs = append(specs, sp)
		}
	}
	sort.Strings(specs)
	hint := didYouMean(spec, specs)
	for f := range r.files {
		if path.Base(f) == path.Base(p) {
			// The component is elsewhere: name its path.
			to := strings.TrimSuffix(f, ".html")
			sp := r.spec(file, to)
			if strings.HasPrefix(spec, "@/") {
				sp = "@/" + strings.TrimPrefix(to, r.app+"/")
			}
			hint = " (did you mean " + sp + "?)"
			break
		}
	}
	return "", false, fmt.Errorf("%s:%d: import from %q: no component %s%s", file, ln, spec, p, hint)
}

// goPackage reports whether spec names a Go package: a path whose first
// element is a domain, github.com/acme/kit/charts.
func goPackage(spec string) bool {
	first, rest, ok := strings.Cut(spec, "/")
	return ok && rest != "" && strings.Contains(first, ".") && !strings.HasPrefix(first, ".")
}

// resolveGo finds the component name names in the Go package spec: its
// own name, or that after its module's (LiveuiDialog). A package with no
// components is a script package, left to Vite.
func (r *importResolver) resolveGo(file, name, spec string, ln int) (string, bool, error) {
	var have []string
	for tag, ct := range r.comps {
		if ct.typ.PkgPath() != spec {
			continue
		}
		if _, placed := r.paths[tag]; !placed {
			continue
		}
		n := ct.typ.Name()
		if name == n || name == pascal(strings.TrimSuffix(kitPrefix(spec), "--"))+n {
			return tag, true, nil
		}
		have = append(have, n)
	}
	if len(have) == 0 {
		return "", false, nil
	}
	sort.Strings(have)
	return "", false, fmt.Errorf("%s:%d: import %s from %q: that package's components are %s", file, ln, name, spec, strings.Join(have, ", "))
}

// takeImports moves setup's component and island imports out of its code.
// A setup left with no code is no setup.
func (cs *componentScript) takeImports(r *importResolver, page bool) error {
	body := r.goSpecs(cs.setup)
	var cut [][2]int
	for _, m := range defaultImport.FindAllStringSubmatchIndex(body, -1) {
		name, spec := body[m[2]:m[3]], body[m[4]:m[5]]
		ln := cs.setupLine + strings.Count(body[:m[0]], "\n")
		if _, ok := islandKinds[path.Ext(spec)]; ok {
			p := path.Join(path.Dir(cs.file), spec)
			if strings.HasPrefix(spec, "@/") {
				p = r.atPath(spec[2:])
			}
			cs.islands = append(cs.islands, importedIsland{name: name, spec: spec, path: p, line: ln})
			cut = append(cut, [2]int{m[0], m[1]})
			continue
		}
		tag, ok, err := r.resolve(cs.file, spec, ln)
		if err == nil && !ok && goPackage(spec) {
			tag, ok, err = r.resolveGo(cs.file, name, spec, ln)
		}
		if err != nil {
			return err
		}
		if !ok {
			if goModulePath(spec) {
				if _, set := helperPackage(spec, ""); set.has(name) {
					return fmt.Errorf("%s:%d: import %s from %q: %s is a helper; import it in braces, import { %s } from %q", cs.file, ln, name, spec, name, name, spec)
				}
				return fmt.Errorf("%s:%d: import %s from %q: that package has no components or helpers the app registered; run laravel live:dev or live register, and import the package in Go so it registers", cs.file, ln, name, spec)
			}
			continue
		}
		if err := cs.addImport(r, name, spec, tag, ln); err != nil {
			return err
		}
		cut = append(cut, [2]int{m[0], m[1]})
	}
	for _, m := range namedImport.FindAllStringSubmatchIndex(body, -1) {
		spec := body[m[4]:m[5]]
		ln := cs.setupLine + strings.Count(body[:m[0]], "\n")
		if dir, local, templates := r.folder(cs.file, spec); local {
			took, err := cs.takeFolder(r, body[m[2]:m[3]], spec, dir, templates, ln)
			if err != nil {
				return err
			}
			if took {
				cut = append(cut, [2]int{m[0], m[1]})
			}
			continue
		}
		if !goPackage(spec) {
			continue // a script's: import { ref } from "vue"
		}
		hpkg, set := helperPackage(spec, "")
		type named struct{ name, tag string }
		var names []named
		kit := true
		for _, n := range strings.Split(body[m[2]:m[3]], ",") {
			n = strings.TrimSpace(n)
			if n == "" {
				continue
			}
			if !reGoName.MatchString(n) {
				return fmt.Errorf("%s:%d: import { %s } from %q: name each component or helper as it is, like import { Row, Col } from %q", cs.file, ln, n, spec, spec)
			}
			if set.has(n) && !r.hasComponent(spec, n) {
				names = append(names, named{n, ""})
				continue
			}
			tag, ok, err := r.resolveGo(cs.file, n, spec, ln)
			if err != nil {
				if set != nil {
					return fmt.Errorf("%s:%d: import { %s } from %q: that package's components are %s, and its helpers %s", cs.file, ln, n, spec, strings.Join(r.componentsOf(spec), ", "), strings.Join(set.names(), ", "))
				}
				return err
			}
			if !ok && set != nil {
				return fmt.Errorf("%s:%d: import { %s } from %q: that package's helpers are %s", cs.file, ln, n, spec, strings.Join(set.names(), ", "))
			}
			if !ok {
				if goModulePath(spec) {
					return fmt.Errorf("%s:%d: import { %s } from %q: that package has no components or helpers the app registered; run laravel live:dev or live register, and import the package in Go so it registers", cs.file, ln, n, spec)
				}
				kit = false // npm's, left to Vite
				break
			}
			names = append(names, named{n, tag})
		}
		if !kit || len(names) == 0 {
			continue
		}
		for _, n := range names {
			if n.tag == "" {
				cs.addHelpers(hpkg, set, n.name, n.name, spec, ln)
				continue
			}
			if err := cs.addImport(r, n.name, spec, n.tag, ln); err != nil {
				return err
			}
		}
		cut = append(cut, [2]int{m[0], m[1]})
	}
	for _, m := range spaceImport.FindAllStringSubmatchIndex(body, -1) {
		name, spec := body[m[2]:m[3]], body[m[4]:m[5]]
		ln := cs.setupLine + strings.Count(body[:m[0]], "\n")
		dir, folder, templates := r.folder(cs.file, spec)
		if !folder && !goPackage(spec) {
			continue // a script's: import axios from "axios"
		}
		hpkg, set := helperPackage(spec, "")
		if folder {
			hpkg, set = helperPackage("", r.folderPackage(dir))
		}
		comps := templates && r.folderHasComponents(dir) || !folder && len(r.componentsOf(spec)) > 0
		if !comps && set == nil {
			if templates || goModulePath(spec) {
				return fmt.Errorf("%s:%d: import %s from %q: that %s has no components or helpers the app registered; run laravel live:dev or live register", cs.file, ln, name, spec, map[bool]string{true: "folder", false: "package"}[folder])
			}
			continue // npm's, left to Vite
		}
		for _, sp := range cs.spaces {
			if sp.name == name {
				return fmt.Errorf("%s:%d: %s is imported twice", cs.file, ln, name)
			}
		}
		if set != nil {
			cs.addHelpers(hpkg, set, "", name, spec, ln)
		}
		cs.spaces = append(cs.spaces, importedSpace{name: name, spec: spec, dir: map[bool]string{true: dir}[templates], line: ln})
		cut = append(cut, [2]int{m[0], m[1]})
	}
	sort.Slice(cut, func(i, j int) bool { return cut[i][0] < cut[j][0] })
	for i := len(cut) - 1; i >= 0; i-- {
		c := cut[i]
		body = body[:c[0]] + strings.Repeat("\n", strings.Count(body[c[0]:c[1]], "\n")) + body[c[1]:]
	}
	cs.setup = body
	if strings.Trim(stripJSComments(cs.setup), " \t\r\n;") == "" {
		cs.hasSetup, cs.setup = false, ""
	} else if page {
		// A page's code is its browser script (pagescripts.go), read when
		// its template compiles.
		cs.pageCode, cs.hasSetup, cs.setup = cs.setup, false, ""
	}
	return nil
}

var reGoName = regexp.MustCompile(`^[A-Z][\w$]*$`)

// goModulePath says spec is a Go package path as no npm package spells
// one: host/owner/repo at least.
func goModulePath(spec string) bool { return goPackage(spec) && strings.Count(spec, "/") >= 2 }

// componentsOf are the components of the Go package pkg, sorted.
func (r *importResolver) componentsOf(pkg string) []string {
	var out []string
	for tag, ct := range r.comps {
		if _, placed := r.paths[tag]; placed && ct.typ.PkgPath() == pkg {
			out = append(out, ct.typ.Name())
		}
	}
	sort.Strings(out)
	return out
}

func (r *importResolver) hasComponent(pkg, name string) bool {
	for _, n := range r.componentsOf(pkg) {
		if n == name {
			return true
		}
	}
	return false
}

// folderComponents are the components whose templates are in dir, sorted.
func (r *importResolver) folderComponents(dir string) []string {
	var out []string
	ents, _ := fs.ReadDir(r.fsys, dir)
	for _, e := range ents {
		if t, ok := r.files[path.Join(dir, e.Name())]; ok {
			out = append(out, r.comps[t].typ.Name())
		}
	}
	sort.Strings(out)
	return out
}

func (r *importResolver) folderHasComponents(dir string) bool {
	return len(r.folderComponents(dir)) > 0
}

// folderPackage is a folder's place in the app, for finding its Go
// package's helpers by the end of its import path: handlers/shared.
func (r *importResolver) folderPackage(dir string) string {
	if r.app != "" {
		if rest, ok := strings.CutPrefix(dir, r.app+"/"); ok {
			return rest
		}
	}
	return dir
}

// folder is the place in the app spec names, when it is one of the
// app's (./x, ../x or @/x), and whether templates are there.
func (r *importResolver) folder(file, spec string) (dir string, local, templates bool) {
	switch {
	case strings.HasPrefix(spec, "@/"):
		dir = r.atPath(spec[2:])
	case strings.HasPrefix(spec, "./"), strings.HasPrefix(spec, "../"):
		dir = path.Join(path.Dir(file), spec)
	default:
		return "", false, false
	}
	st, err := fs.Stat(r.fsys, dir)
	return dir, true, err == nil && st.IsDir()
}

// takeFolder takes import { A, B } from a folder of templates: each name
// is the folder's template of that name, A from a.html. Names that aren't
// all components' (import { a } from "./js") leave it to the script.
func (cs *componentScript) takeFolder(r *importResolver, list, spec, dir string, templates bool, ln int) (bool, error) {
	var names []string
	for _, n := range strings.Split(list, ",") {
		if n = strings.TrimSpace(n); n == "" {
			continue
		}
		if !reGoName.MatchString(n) {
			return false, nil
		}
		names = append(names, n)
	}
	if len(names) == 0 {
		return false, nil
	}
	hpkg, set := helperPackage("", r.folderPackage(dir))
	if !templates && set == nil {
		return false, nil // a script's: import { Chart } from "./chart"
	}
	for _, n := range names {
		one := strings.TrimSuffix(spec, "/") + "/" + strings.ReplaceAll(kebab(n), "-", "_")
		if set.has(n) {
			if _, err := fs.Stat(r.fsys, path.Join(dir, path.Base(one)+".html")); err != nil {
				cs.addHelpers(hpkg, set, n, n, spec, ln)
				continue
			}
		}
		tag, ok, err := r.resolve(cs.file, one, ln)
		if err != nil {
			if set != nil {
				return false, fmt.Errorf("%s:%d: import { %s } from %q: that folder's components are %s, and its helpers %s", cs.file, ln, n, spec, strings.Join(r.folderComponents(dir), ", "), strings.Join(set.names(), ", "))
			}
			have := r.folderComponents(dir)
			if len(have) == 0 {
				return false, fmt.Errorf("%s:%d: import { %s } from %q: that folder has no components", cs.file, ln, n, spec)
			}
			return false, fmt.Errorf("%s:%d: import { %s } from %q: that folder's components are %s", cs.file, ln, n, spec, strings.Join(have, ", "))
		}
		if !ok {
			return false, nil
		}
		if err := cs.addImport(r, n, one, tag, ln); err != nil {
			return false, err
		}
	}
	return true, nil
}

// addImport adds the component tag, imported as name from spec.
func (cs *componentScript) addImport(r *importResolver, name, spec, tag string, ln int) error {
	typ := r.comps[tag].typ
	if want := typ.Name(); name != want && name != pascal(path.Base(typ.PkgPath()))+want && name != pascal(strings.TrimSuffix(kitPrefix(typ.PkgPath()), "--"))+want {
		return fmt.Errorf("%s:%d: import %s from %q: that is the %s component; import it as %s", cs.file, ln, name, spec, want, want)
	}
	for _, c := range cs.comps {
		if c.name == name {
			return fmt.Errorf("%s:%d: %s is imported twice", cs.file, ln, name)
		}
	}
	cs.comps = append(cs.comps, importedComponent{name: name, spec: spec, tag: tag, line: ln})
	return nil
}

// useImports checks a template's tags against its imports and spells the
// imported tags as the compiler reads them: <CartItem> is <x-cart-item>,
// <StarRating> is <island:star-rating>. self is the component's own tag,
// usable without an import; "" for a page. It returns each internal tag's
// name in this file, for error messages.
func (cs *componentScript) useImports(text, self string, r *importResolver, page bool) (string, map[string]string, error) {
	if err := checkXTags(cs.file, text, r); err != nil {
		return "", nil, err
	}
	if cs.hasSetup && cs.setupSrc == "" {
		if err := cs.takeImports(r, page); err != nil {
			return "", nil, err
		}
	}
	type use struct{ name, tag string }
	var uses []use
	for _, c := range cs.comps {
		if !usesTag(text, c.name) {
			return "", nil, fmt.Errorf("%s:%d: import %s from %q is unused; write <%s>, or remove the import", cs.file, c.line, c.name, c.spec, c.name)
		}
		uses = append(uses, use{c.name, "x-" + c.tag})
	}
	for _, h := range cs.helperNames {
		if !regexp.MustCompile(`(^|[^\w.$])` + regexp.QuoteMeta(h.name) + `\b`).MatchString(text) {
			return "", nil, fmt.Errorf("%s:%d: import %s from %q is unused; use %s, or take it out of the braces", cs.file, h.line, h.name, h.spec, h.name)
		}
	}
	for _, sp := range cs.spaces {
		if !strings.Contains(text, sp.name+".") {
			return "", nil, fmt.Errorf("%s:%d: import %s from %q is unused; write <%s.Name> or %s.Name, or remove the import", cs.file, sp.line, sp.name, sp.spec, sp.name, sp.name)
		}
		seen := map[string]bool{}
		for _, m := range regexp.MustCompile(`<`+regexp.QuoteMeta(sp.name)+`\.([A-Za-z_$][\w$]*)[\s/>]`).FindAllStringSubmatch(text, -1) {
			n := m[1]
			if seen[n] {
				continue
			}
			seen[n] = true
			var tag string
			if sp.dir != "" {
				tag = r.files[path.Join(sp.dir, strings.ReplaceAll(kebab(n), "-", "_")+".html")]
			} else if t, ok, _ := r.resolveGo(cs.file, n, sp.spec, sp.line); ok {
				tag = t
			}
			if tag == "" || r.comps[tag].typ.Name() != n {
				have := r.componentsOf(sp.spec)
				if sp.dir != "" {
					have = r.folderComponents(sp.dir)
				}
				return "", nil, fmt.Errorf("%s: <%s.%s>: %q has no component %s; its components are %s", cs.file, sp.name, n, sp.spec, n, strings.Join(have, ", "))
			}
			uses = append(uses, use{sp.name + "." + n, "x-" + tag})
		}
	}
	for _, is := range cs.islands {
		if !usesTag(text, is.name) {
			return "", nil, fmt.Errorf("%s:%d: import %s from %q is unused; write <%s>, or remove the import", cs.file, is.line, is.name, is.spec, is.name)
		}
		uses = append(uses, use{is.name, "island:" + islandTag(is.path)})
	}
	if self != "" {
		own := r.comps[self].typ.Name()
		taken := false
		for _, u := range uses {
			taken = taken || u.name == own
		}
		if !taken && usesTag(text, own) {
			uses = append(uses, use{own, "x-" + self}) // recursion
		}
	}
	names := map[string]string{}
	for _, u := range uses {
		re := regexp.MustCompile(`(</?)` + regexp.QuoteMeta(u.name) + `([\s/>])`)
		text = re.ReplaceAllString(text, "${1}"+u.tag+"${2}")
		names[u.tag] = u.name
	}
	return text, names, nil
}

func usesTag(text, name string) bool {
	return regexp.MustCompile(`<` + regexp.QuoteMeta(name) + `[\s/>]`).MatchString(text)
}

// checkXTags reports an <x-card> tag: components are imported.
func checkXTags(file, src string, r *importResolver) error {
	for i := 0; i < len(src); i++ {
		switch {
		case strings.HasPrefix(src[i:], "{{"):
			if k := actionClose(src[i:]); k >= 0 {
				i += k + 1
			}
			continue
		case strings.HasPrefix(src[i:], "<!--"):
			if k := strings.Index(src[i:], "-->"); k >= 0 {
				i += k + 2
			}
			continue
		case !strings.HasPrefix(src[i:], "<x-") && !strings.HasPrefix(src[i:], "</x-"):
			continue
		}
		at := i + 3
		if src[i+1] == '/' {
			at++
		}
		j := at
		for j < len(src) && (isLetter(src[j]) || src[j] >= '0' && src[j] <= '9' || src[j] == '-' || src[j] == '_') {
			j++
		}
		if j < len(src) && src[j] == ':' {
			continue // <x-slot:footer>
		}
		tag := strings.ReplaceAll(src[at:j], "_", "-")
		if ct, ok := r.comps[tag]; ok {
			name := ct.typ.Name()
			hint := ""
			if p, ok := r.paths[tag]; ok {
				hint = fmt.Sprintf(" and add import %s from %q to <script setup>", name, r.spec(file, strings.TrimSuffix(p, ".html")))
			}
			return fmt.Errorf("%s:%d: <x-%s>: components are imported; write <%s>%s", file, line(src, i), src[at:j], name, hint)
		}
		return fmt.Errorf("%s:%d: <x-%s>: components are imported; write <Name> and add import Name from \"./name\" to <script setup>", file, line(src, i), src[at:j])
	}
	return nil
}

var internalTag = regexp.MustCompile(`(</?)x-([a-z0-9][a-z0-9-]*)`)

// spellTags writes the internal <x-cart-item> of a message as the file
// spells it, <CartItem>.
func spellTags(msg string, names map[string]string) string {
	var b strings.Builder
	last := 0
	for _, m := range internalTag.FindAllStringSubmatchIndex(msg, -1) {
		if m[1] < len(msg) && msg[m[1]] == ':' {
			continue // x-slot:footer
		}
		tag := msg[m[4]:m[5]]
		name, ok := names["x-"+tag]
		if !ok {
			name = pascal(tag)
		}
		b.WriteString(msg[last:m[0]])
		b.WriteString(msg[m[2]:m[3]] + name)
		last = m[1]
	}
	b.WriteString(msg[last:])
	return b.String()
}
