package devtool

import (
	"bytes"
	"fmt"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

// Component packages that nothing imports would never register: their
// components are used from templates, not from Go. Each main package of
// the app gets a registration file that imports them all.

const importsFile = "zz_live_register_imports.go"

// modulePath is the module's path, from its go.mod.
func modulePath(root string) string {
	b, err := os.ReadFile(filepath.Join(root, "go.mod"))
	if err != nil {
		return ""
	}
	for _, line := range strings.Split(string(b), "\n") {
		if f := strings.Fields(line); len(f) >= 2 && f[0] == "module" {
			p, err := strconv.Unquote(f[1])
			if err != nil {
				p = f[1]
			}
			return p
		}
	}
	return ""
}

// appPackages walks the module's packages: for each directory, its
// non-test Go files' package name and imports.
func appPackages(root string) map[string]*goPkg {
	out := map[string]*goPkg{}
	filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			n := d.Name()
			if p != root && (strings.HasPrefix(n, ".") || strings.HasPrefix(n, "_") || n == "vendor" || n == "testdata" || n == "node_modules") {
				return filepath.SkipDir
			}
			if p != root {
				if _, err := os.Stat(filepath.Join(p, "go.mod")); err == nil {
					return filepath.SkipDir
				}
			}
			return nil
		}
		if !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_test.go") || strings.HasPrefix(d.Name(), "zz_live_register") {
			return nil
		}
		src, err := os.ReadFile(p)
		if err != nil {
			return nil
		}
		f, err := parser.ParseFile(token.NewFileSet(), p, src, parser.ImportsOnly|parser.SkipObjectResolution)
		if err != nil {
			return nil
		}
		dir := filepath.Dir(p)
		g := out[dir]
		if g == nil {
			g = &goPkg{name: f.Name.Name, imports: map[string]bool{}}
			out[dir] = g
		}
		for _, im := range f.Imports {
			if ip, err := strconv.Unquote(im.Path.Value); err == nil {
				g.imports[ip] = true
			}
		}
		if bytes.Contains(src, []byte(livePath)) {
			if types, regs, _, err := components(p); err == nil && len(types)+len(regs) > 0 {
				g.components = true
			}
		}
		return nil
	})
	return out
}

type goPkg struct {
	name       string
	imports    map[string]bool
	components bool
}

// mainImports is, per main package of the app (one that imports the
// library or a package of the module), the registration file importing
// every component package; empty when there is none to import.
func mainImports(root string) map[string][]byte {
	mod := modulePath(root)
	if mod == "" {
		return nil
	}
	pkgs := appPackages(root)
	var comps []string
	for dir, g := range pkgs {
		if g.components && g.name != "main" {
			rel, err := filepath.Rel(root, dir)
			if err != nil {
				continue
			}
			ip := mod
			if rel != "." {
				ip += "/" + filepath.ToSlash(rel)
			}
			comps = append(comps, ip)
		}
	}
	if len(comps) == 0 {
		return nil
	}
	sort.Strings(comps)
	out := map[string][]byte{}
	for dir, g := range pkgs {
		if g.name != "main" || !g.usesApp(mod) {
			continue
		}
		var b bytes.Buffer
		fmt.Fprintf(&b, "%s\n// It imports the app's component packages, so their components register\n// though only templates use them.\n\npackage main\n\nimport (\n", generatedHeader)
		for _, ip := range comps {
			fmt.Fprintf(&b, "\t_ %q\n", ip)
		}
		b.WriteString(")\n")
		out[filepath.Join(dir, importsFile)] = b.Bytes()
	}
	return out
}

func (g *goPkg) usesApp(mod string) bool {
	for ip := range g.imports {
		if ip == livePath || strings.HasPrefix(ip, livePath+"/") || ip == mod || strings.HasPrefix(ip, mod+"/") {
			return true
		}
	}
	return false
}

// hasInTree reports whether the module holds registration files live
// wrote into its packages: it then keeps them there (live register).
func hasInTree(root string) bool {
	found := false
	filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil || found {
			return filepath.SkipAll
		}
		if d.IsDir() {
			n := d.Name()
			if p != root && (strings.HasPrefix(n, ".") || n == "vendor" || n == "node_modules") {
				return filepath.SkipDir
			}
			return nil
		}
		if strings.HasPrefix(d.Name(), "zz_live_register") && strings.HasSuffix(p, ".go") && ours(p) {
			found = true
			return filepath.SkipAll
		}
		return nil
	})
	return found
}
