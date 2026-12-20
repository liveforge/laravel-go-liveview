package devtool

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

// defaultKit is the component kit live add copies from: the library's
// own, its ui package.
const defaultKit = modPath

// live add copies a kit's components into the app, shadcn-style: the
// copy is the app's own, to change. A component comes with its package
// (Dialog with dialog's ConfirmAction), the packages it needs (the kit's
// internal ones, and those its templates import) and the scripts its
// templates load. The app's imports of what was copied move to the copy.
//
//	live add dialog menu
//	live add --list
//	live add dialog --dry-run
//	live add dialog --force         # replace an earlier copy
//	live add button --from example.com/kit

// kitPackage is one package of a kit.
type kitPackage struct {
	rel   string   // dialog, internal/icon
	comps []string // Dialog, ConfirmAction
	files []string // its .go and .html files, relative to the kit
	needs []string // the kit's packages it imports, in Go or in templates
	js    []string // the scripts its templates load, relative to the kit
}

// kit is a component kit's source at one version.
type kit struct {
	mod, version, dir string
	pkgs              map[string]*kitPackage
}

// downloadKit is where go keeps mod at version: go mod download.
var downloadKit = func(root, mod, version string) (dir, got string, err error) {
	out, err := quiet(root, directEnv(mod), "go", "mod", "download", "-json", mod+"@"+version)
	if err != nil {
		return "", "", err
	}
	var m struct{ Dir, Version string }
	if err := json.Unmarshal([]byte(out), &m); err != nil || m.Dir == "" {
		return "", "", fmt.Errorf("live add: go mod download %s@%s gave no folder", mod, version)
	}
	return m.Dir, m.Version, nil
}

var (
	goImportRe  = regexp.MustCompile(`(?m)^\s*(?:[\w.]+\s+)?"([^"]+)"`)
	tplImportRe = regexp.MustCompile(`(?m)(^|;)([ \t]*import\s+)([A-Z][\w$]*)(\s+from\s*)["']([^"']+)["']`)
	jsImportRe  = regexp.MustCompile(`(?m)(?:^|;)\s*(?:import|export)\s*(?:[^'";]*?\bfrom\s*)?['"](\.{1,2}/[^'"]+)['"]`)
	addHeader   = regexp.MustCompile(`(?m)\A// live:add (\S+) (\S+) (\S+)\n`)
)

// readKit reads a kit's packages: their components, files and needs.
func readKit(mod, version, dir string) (*kit, error) {
	k := &kit{mod: mod, version: version, dir: dir, pkgs: map[string]*kitPackage{}}
	err := filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if n := d.Name(); p != dir && (strings.HasPrefix(n, ".") || n == "node_modules" || n == "testdata") {
				return filepath.SkipDir
			}
			// The library's kit is its ui package; its other packages,
			// examples and tests aren't components to copy.
			if rel, _ := filepath.Rel(dir, p); mod == modPath && rel != "." && rel != "ui" && !strings.HasPrefix(filepath.ToSlash(rel), "ui/") {
				return filepath.SkipDir
			}
			return nil
		}
		name := d.Name()
		if strings.HasSuffix(name, "_test.go") || strings.HasPrefix(name, "zz_live_register") || !(strings.HasSuffix(name, ".go") || strings.HasSuffix(name, ".html")) {
			return nil
		}
		relDir, _ := filepath.Rel(dir, filepath.Dir(p))
		relDir = filepath.ToSlash(relDir)
		if relDir == "." {
			return nil // the module's own package: its doc, no components
		}
		kp := k.pkgs[relDir]
		if kp == nil {
			kp = &kitPackage{rel: relDir}
			k.pkgs[relDir] = kp
		}
		rel, _ := filepath.Rel(dir, p)
		kp.files = append(kp.files, filepath.ToSlash(rel))
		src, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		if strings.HasSuffix(name, ".go") {
			if types, _, _, err := components(p); err == nil {
				for _, t := range types {
					if !strings.HasPrefix(t, "?") && !strings.HasPrefix(t, "-") {
						kp.comps = append(kp.comps, t)
					}
				}
			}
			for _, m := range goImportRe.FindAllStringSubmatch(importBlock(string(src)), -1) {
				if r, ok := strings.CutPrefix(m[1], mod+"/"); ok {
					kp.needs = append(kp.needs, r)
				}
			}
			return nil
		}
		for _, m := range tplImportRe.FindAllStringSubmatch(string(src), -1) {
			if r, ok := strings.CutPrefix(m[5], mod+"/"); ok {
				kp.needs = append(kp.needs, r)
			}
		}
		for _, m := range jsImportRe.FindAllStringSubmatch(string(src), -1) {
			if !strings.HasSuffix(m[1], ".html") {
				kp.js = append(kp.js, scriptsFrom(dir, path.Join(relDir, m[1]))...)
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	for _, kp := range k.pkgs {
		sort.Strings(kp.comps)
		sort.Strings(kp.files)
		kp.needs = uniq(kp.needs)
		kp.js = uniq(kp.js)
	}
	return k, nil
}

// importBlock is a Go file's imports, so goImportRe reads no strings of
// its code.
func importBlock(src string) string {
	i := strings.Index(src, "\nimport")
	if i < 0 {
		return ""
	}
	rest := src[i:]
	if j := strings.Index(rest, "\n)"); strings.HasPrefix(rest, "\nimport (") && j >= 0 {
		return rest[:j]
	}
	if j := strings.Index(rest[1:], "\n"); j >= 0 {
		return rest[:j+1]
	}
	return rest
}

// scriptsFrom is the script spec names (kit-relative, no extension) and
// the scripts it imports in turn.
func scriptsFrom(dir, spec string) []string {
	seen := map[string]bool{}
	var out []string
	var visit func(rel string)
	visit = func(rel string) {
		file := ""
		for _, ext := range []string{"", ".ts", ".js", ".mts", ".mjs"} {
			if st, err := os.Stat(filepath.Join(dir, rel+ext)); err == nil && !st.IsDir() {
				file = rel + ext
				break
			}
		}
		if file == "" || seen[file] {
			return
		}
		seen[file] = true
		out = append(out, file)
		src, _ := os.ReadFile(filepath.Join(dir, file))
		for _, m := range jsImportRe.FindAllStringSubmatch(string(src), -1) {
			visit(path.Join(path.Dir(file), m[1]))
		}
	}
	visit(path.Clean(spec))
	return out
}

func uniq(s []string) []string {
	sort.Strings(s)
	out := s[:0]
	for i, v := range s {
		if i == 0 || v != s[i-1] {
			out = append(out, v)
		}
	}
	return out
}

// find is the package name names: a package (dialog) or a component in
// one (confirm-action, ConfirmAction).
func (k *kit) find(name string) (string, bool) {
	name = strings.Trim(name, "/")
	if _, ok := k.pkgs[name]; ok && !internalPkg(name) {
		return name, true
	}
	want := strings.ReplaceAll(strings.ToLower(name), "_", "-")
	for rel, kp := range k.pkgs {
		if internalPkg(rel) {
			continue
		}
		for _, c := range kp.comps {
			if kebab(c) == want || strings.EqualFold(c, name) {
				return rel, true
			}
		}
	}
	return "", false
}

// kitChanged reports whether the kit's package rel (its Go files,
// templates and the scripts they load) differs between versions from and
// to. A version it can't fetch counts as changed.
func kitChanged(root, mod, rel, from, to string) bool {
	if from == to {
		return false
	}
	files := func(version string) map[string]string {
		dir, got, err := downloadKit(root, mod, version)
		if err != nil {
			return nil
		}
		k, err := readKit(mod, got, dir)
		if err != nil || k.pkgs[rel] == nil {
			return nil
		}
		out := map[string]string{}
		kp := k.pkgs[rel]
		for _, f := range append(append([]string{}, kp.files...), kp.js...) {
			b, _ := os.ReadFile(filepath.Join(dir, filepath.FromSlash(f)))
			out[f] = string(b)
		}
		return out
	}
	a, b := files(from), files(to)
	if a == nil || b == nil || len(a) != len(b) {
		return true
	}
	for f, src := range a {
		if b[f] != src {
			return true
		}
	}
	return false
}

// internalPkg is a kit's own package, copied only as another's need.
func internalPkg(rel string) bool {
	return rel == "internal" || strings.HasPrefix(rel, "internal/") || strings.Contains(rel, "/internal/") || strings.HasSuffix(rel, "/internal")
}

// closure is the packages names need, names first.
func (k *kit) closure(rels []string) []string {
	seen := map[string]bool{}
	var out []string
	var visit func(r string)
	visit = func(r string) {
		if seen[r] || k.pkgs[r] == nil {
			return
		}
		seen[r] = true
		out = append(out, r)
		for _, n := range k.pkgs[r].needs {
			visit(n)
		}
	}
	for _, r := range rels {
		visit(r)
	}
	return out
}

// copied is a package live add copied: the kit mod's package rel at
// version.
type copied struct {
	dir, mod, rel, version string
}

// copiedPackages are the packages of the app that live add wrote, by
// the header of their Go files.
func copiedPackages(root string) []copied {
	var out []copied
	seen := map[string]bool{}
	filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			if n := d.Name(); p != root && (strings.HasPrefix(n, ".") || n == "node_modules" || n == "vendor" || n == "storage") {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(p, ".go") || seen[filepath.Dir(p)] {
			return nil
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return nil
		}
		if m := addHeader.FindSubmatch(b); m != nil {
			seen[filepath.Dir(p)] = true
			out = append(out, copied{dir: filepath.Dir(p), mod: string(m[1]), rel: string(m[2]), version: string(m[3])})
		}
		return nil
	})
	return out
}

// add is live add.
func add(root string, args []string, w io.Writer) error {
	mod, dest, dry, force, list := defaultKit, "handlers/components", false, false, false
	var names []string
	for i := 0; i < len(args); i++ {
		switch a := args[i]; {
		case a == "--dry-run" || a == "-n":
			dry = true
		case a == "--force" || a == "-f":
			force = true
		case a == "--list" || a == "-l":
			list = true
		case (a == "--from" || a == "--dir") && i+1 < len(args):
			if a == "--from" {
				mod = args[i+1]
			} else {
				dest = args[i+1]
			}
			i++
		case strings.HasPrefix(a, "--from="):
			mod = strings.TrimPrefix(a, "--from=")
		case strings.HasPrefix(a, "--dir="):
			dest = strings.TrimPrefix(a, "--dir=")
		case strings.HasPrefix(a, "-"):
			return fmt.Errorf("live add: unknown flag %s (usage: live add <component>... [--dry-run] [--force] [--list] [--from module] [--dir handlers/components])", a)
		default:
			names = append(names, a)
		}
	}
	if !list && len(names) == 0 {
		return fmt.Errorf("live add: name a component or package to copy (live add --list shows them)")
	}
	app := modulePath(root)
	if app == "" {
		return fmt.Errorf("live add: no go.mod in %s", root)
	}
	version := required(root, mod)
	if version == "" {
		version = "latest"
	}
	dir, got, err := downloadKit(root, mod, version)
	if err != nil {
		return err
	}
	k, err := readKit(mod, got, dir)
	if err != nil {
		return err
	}
	if list {
		fmt.Fprintf(w, "%s %s:\n", mod, got)
		var rels []string
		width := 0
		for rel := range k.pkgs {
			if len(k.pkgs[rel].comps) > 0 && !internalPkg(rel) {
				rels = append(rels, rel)
				width = max(width, len(rel))
			}
		}
		sort.Strings(rels)
		for _, rel := range rels {
			fmt.Fprintf(w, "  %-*s  %s\n", width, rel, strings.Join(k.pkgs[rel].comps, ", "))
		}
		return nil
	}

	var want []string
	for _, n := range names {
		rel, ok := k.find(n)
		if !ok {
			return fmt.Errorf("live add: %s %s has no component or package %s (live add --list shows them)", mod, got, n)
		}
		want = append(want, rel)
	}
	if dry {
		fmt.Fprintf(w, "live add --dry-run: nothing is written\n")
	} else {
		fmt.Fprintf(w, "live add\n")
	}
	e := newEdits(root, dry)
	destOf := func(rel string) string { return filepath.Join(root, filepath.FromSlash(dest), filepath.FromSlash(rel)) }
	appPath := func(rel string) string { return path.Join(app, filepath.ToSlash(dest), rel) }

	// What the app has already: its components, and earlier copies.
	have := map[string]copied{}
	for _, c := range copiedPackages(root) {
		have[c.dir] = c
	}
	own := appComponents(root, have) // component name → its folder, outside the copies
	todo := 0
	var copiedNow []string
	for _, rel := range k.closure(want) {
		kp := k.pkgs[rel]
		to := destOf(rel)
		relTo, _ := filepath.Rel(root, to)
		if prev, ok := have[to]; ok && !force {
			if prev.version == got {
				fmt.Fprintf(w, "  ✓ %s: copied from %s already\n", relTo, prev.version)
			} else {
				fmt.Fprintf(w, "  ✓ %s: copied from %s; the kit is at %s (--force replaces it)\n", relTo, prev.version, got)
			}
			copiedNow = append(copiedNow, rel)
			continue
		}
		if _, ok := have[to]; !ok && exists(to) {
			if entries, _ := os.ReadDir(to); len(entries) > 0 {
				return fmt.Errorf("live add: %s exists and isn't a copy of %s/%s; move it, or copy elsewhere with --dir", relTo, mod, rel)
			}
		}
		for _, c := range kp.comps {
			if d, clash := own[c]; clash {
				r, _ := filepath.Rel(root, d)
				return fmt.Errorf("live add: the app has a %s of its own (%s), and %s/%s has one too; rename the app's first", c, r, mod, rel)
			}
		}
		for _, f := range kp.files {
			b, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(f)))
			if err != nil {
				return err
			}
			out := string(b)
			if strings.HasSuffix(f, ".go") {
				out = rewriteGo(out, mod, k, appPath)
				out = fmt.Sprintf("// live:add %s %s %s\n// Copied by live add: it is the app's own now, to change.\n\n", mod, rel, got) + out
			} else {
				out = rewriteTemplate(out, mod, k, dest)
			}
			if err := e.write(filepath.Join(to, path.Base(f)), []byte(out)); err != nil {
				return err
			}
		}
		for _, js := range kp.js {
			b, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(js)))
			if err != nil {
				return err
			}
			if err := e.write(destOf(js), b); err != nil {
				return err
			}
		}
		if len(kp.comps) > 0 {
			fmt.Fprintf(w, "  + %s: %s\n", relTo, strings.Join(kp.comps, ", "))
		} else {
			fmt.Fprintf(w, "  + %s\n", relTo)
		}
		copiedNow = append(copiedNow, rel)
	}

	// The app's imports of what was copied move to the copy.
	moved := map[string]bool{}
	for _, rel := range copiedNow {
		moved[rel] = true
	}
	if err := rewriteApp(root, e, mod, k, moved, dest, appPath, destOf); err != nil {
		return err
	}

	// Styles and npm packages the copies still use.
	if npm := kitNPM(dir); npm.name != "" {
		pkg, _ := os.ReadFile(filepath.Join(root, "package.json"))
		if !strings.Contains(string(pkg), `"`+npm.name+`"`) {
			for _, d := range npm.deps {
				if !strings.Contains(string(pkg), `"`+d+`"`) {
					fmt.Fprintf(w, "  → the copies' scripts import %s: npm install %s\n", d, d)
					todo++
				}
			}
			fmt.Fprintf(w, "  → their styles (the %s classes) are the npm package's: npm install %s, and @import \"%s/css\" in your stylesheet\n", "lu-", npm.spec(got), npm.name)
			todo++
		}
	}

	if e.changed() {
		e.show(w)
	}
	switch {
	case dry:
		fmt.Fprintln(w, "live add --dry-run: run it without --dry-run to copy.")
	case !e.changed():
		fmt.Fprintln(w, "live add: nothing to change.")
	default:
		fmt.Fprintf(w, "live add: copied from %s %s. The copies are yours: change them freely; live upgrade tells you when the kit changes them.\n", mod, got)
	}
	if todo > 0 && !dry {
		fmt.Fprintf(w, "live add: %d step(s) above (→) are yours to do.\n", todo)
	}
	return nil
}

// appComponents are the app's component structs by name, with their
// folders, leaving out live add's copies. Unlike scan it counts types a
// committed registration file registers.
func appComponents(root string, copies map[string]copied) map[string]string {
	own := map[string]string{}
	filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			if n := d.Name(); p != root && (strings.HasPrefix(n, ".") || n == "node_modules" || n == "vendor" || n == "storage" || n == "testdata") {
				return filepath.SkipDir
			}
			if _, isCopy := copies[p]; isCopy {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_test.go") {
			return nil
		}
		if types, _, _, err := components(p); err == nil {
			for _, t := range types {
				if !strings.HasPrefix(t, "?") && !strings.HasPrefix(t, "-") {
					own[t] = filepath.Dir(p)
				}
			}
		}
		return nil
	})
	return own
}

// rewriteGo points a copied file's imports of the kit at the copies.
func rewriteGo(src, mod string, k *kit, appPath func(string) string) string {
	return regexp.MustCompile(`"`+regexp.QuoteMeta(mod)+`/([^"]+)"`).ReplaceAllStringFunc(src, func(s string) string {
		rel := strings.Trim(s, `"`)[len(mod)+1:]
		if k.pkgs[rel] == nil {
			return s
		}
		return `"` + appPath(rel) + `"`
	})
}

var tplNamedRe = regexp.MustCompile(`(?m)(^|;)([ \t]*)import\s*\{([^}]*)\}\s*from\s*["']([^"']+)["']`)

// splitNamed turns import { A, B } from "<kit>/<rel>", for a package take
// says was copied, into an import a line from each copy at dest. A
// kit-prefixed name (LiveuiDialog) is renamed in renames. An import naming
// anything but the package's components is left as it is.
func splitNamed(src, mod string, k *kit, dest string, take func(rel string) bool, renames map[string]string) string {
	return tplNamedRe.ReplaceAllStringFunc(src, func(s string) string {
		m := tplNamedRe.FindStringSubmatch(s)
		rel, ok := strings.CutPrefix(m[4], mod+"/")
		if !ok || k.pkgs[rel] == nil || !take(rel) {
			return s
		}
		var lines []string
		for _, n := range strings.Split(m[3], ",") {
			if n = strings.TrimSpace(n); n == "" {
				continue
			}
			comp := componentNamed(k.pkgs[rel], n, mod)
			if comp == "" {
				return s
			}
			if comp != n && renames != nil {
				renames[n] = comp
			}
			lines = append(lines, m[2]+"import "+comp+` from "@/`+path.Join(filepath.ToSlash(dest), rel, snake(comp))+`"`)
		}
		if len(lines) == 0 {
			return s
		}
		return m[1] + strings.Join(lines, "\n")
	})
}

// rewriteTemplate points a copied template's imports of the kit at the
// copies, from the app's root.
func rewriteTemplate(src, mod string, k *kit, dest string) string {
	src = splitNamed(src, mod, k, dest, func(string) bool { return true }, nil)
	return tplImportRe.ReplaceAllStringFunc(src, func(s string) string {
		m := tplImportRe.FindStringSubmatch(s)
		rel, ok := strings.CutPrefix(m[5], mod+"/")
		if !ok || k.pkgs[rel] == nil {
			return s
		}
		comp := componentNamed(k.pkgs[rel], m[3], mod)
		if comp == "" {
			return s
		}
		return m[1] + m[2] + comp + m[4] + `"@/` + path.Join(filepath.ToSlash(dest), rel, snake(comp)) + `"`
	})
}

// componentNamed is the component an import names in a kit package:
// Dialog, or LiveuiDialog with the kit's name in front.
func componentNamed(kp *kitPackage, name, mod string) string {
	prefix := pascal(kitTagName(mod))
	for _, c := range kp.comps {
		if name == c || name == prefix+c {
			return c
		}
	}
	return ""
}

// kitTagName is a module's name in tags, as the engine spells it.
func kitTagName(mod string) string {
	if mod == modPath {
		return "live"
	}
	parts := strings.Split(mod, "/")
	last := parts[len(parts)-1]
	if len(parts) > 1 && regexp.MustCompile(`^v\d+$`).MatchString(last) {
		last = parts[len(parts)-2]
	}
	return strings.Trim(regexp.MustCompile(`[^a-z0-9]+`).ReplaceAllString(strings.ToLower(last), "-"), "-")
}

func snake(name string) string { return strings.ReplaceAll(kebab(name), "-", "_") }

// rewriteApp moves the app's imports of copied packages to the copies:
// Go imports, and template imports (renaming a LiveuiDialog to Dialog).
func rewriteApp(root string, e *edits, mod string, k *kit, moved map[string]bool, dest string, appPath, destOf func(string) string) error {
	skip := map[string]bool{}
	for rel := range moved {
		skip[destOf(rel)] = true
	}
	goRe := regexp.MustCompile(`"` + regexp.QuoteMeta(mod) + `/([^"]+)"`)
	return filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			if n := d.Name(); p != root && (strings.HasPrefix(n, ".") || n == "node_modules" || n == "vendor" || n == "storage" || n == "public") || skip[p] {
				return filepath.SkipDir
			}
			return nil
		}
		isGo, isHTML := strings.HasSuffix(p, ".go"), strings.HasSuffix(p, ".html")
		if !isGo && !isHTML {
			return nil
		}
		b, err := e.read(p)
		if err != nil {
			return nil
		}
		src := string(b)
		short := false // the template writes the library's packages as live/ui
		if isHTML && mod == modPath && strings.Contains(src, `"live/`) {
			src, short = strings.ReplaceAll(src, `"live/`, `"`+modPath+"/"), true
		}
		if !strings.Contains(src, mod+"/") {
			return nil
		}
		var out string
		if isGo {
			out = goRe.ReplaceAllStringFunc(src, func(s string) string {
				rel := strings.Trim(s, `"`)[len(mod)+1:]
				if !moved[rel] {
					return s
				}
				return `"` + appPath(rel) + `"`
			})
		} else {
			renames := map[string]string{}
			out = splitNamed(src, mod, k, dest, func(rel string) bool { return moved[rel] }, renames)
			out = tplImportRe.ReplaceAllStringFunc(out, func(s string) string {
				m := tplImportRe.FindStringSubmatch(s)
				rel, ok := strings.CutPrefix(m[5], mod+"/")
				if !ok || !moved[rel] {
					return s
				}
				comp := componentNamed(k.pkgs[rel], m[3], mod)
				if comp == "" {
					return s
				}
				if comp != m[3] {
					renames[m[3]] = comp
				}
				return m[1] + m[2] + comp + m[4] + `"@/` + path.Join(filepath.ToSlash(dest), rel, snake(comp)) + `"`
			})
			for from, to := range renames {
				out = regexp.MustCompile(`(</?)`+regexp.QuoteMeta(from)+`([\s/>])`).ReplaceAllString(out, "${1}"+to+"${2}")
			}
			if short {
				out = strings.ReplaceAll(out, `"`+modPath+"/", `"live/`)
				src = string(b)
			}
		}
		if out != src {
			return e.write(p, []byte(out))
		}
		return nil
	})
}

// kitNPMInfo is a kit's npm package: its name, the repository npm
// installs it from, and the packages its scripts import.
type kitNPMInfo struct {
	name, repo string
	deps       []string
}

func (n kitNPMInfo) spec(version string) string {
	if n.repo == "" {
		return n.name
	}
	spec := "github:" + n.repo
	for _, p := range movedPaths {
		spec = strings.Replace(spec, p[0], p[1], 1)
	}
	return spec + "#" + gitRef(version)
}

func kitNPM(dir string) kitNPMInfo {
	b, err := os.ReadFile(filepath.Join(dir, "package.json"))
	if err != nil {
		return kitNPMInfo{}
	}
	var p struct {
		Name         string
		Repository   struct{ URL string }
		Dependencies map[string]string
	}
	if json.Unmarshal(b, &p) != nil {
		return kitNPMInfo{}
	}
	info := kitNPMInfo{name: p.Name}
	if m := regexp.MustCompile(`github\.com[/:]([^/]+/[^/.]+)`).FindStringSubmatch(p.Repository.URL); m != nil {
		info.repo = m[1]
	}
	for d := range p.Dependencies {
		info.deps = append(info.deps, d)
	}
	sort.Strings(info.deps)
	return info
}

// required is the version of mod go.mod requires, "" when none.
func required(root, mod string) string {
	b, _ := os.ReadFile(filepath.Join(root, "go.mod"))
	for _, l := range strings.Split(string(b), "\n") {
		f := strings.Fields(strings.TrimPrefix(strings.TrimSpace(l), "require "))
		if len(f) >= 2 && f[0] == mod {
			return f[1]
		}
	}
	return ""
}
