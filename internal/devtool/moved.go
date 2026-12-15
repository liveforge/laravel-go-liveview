package devtool

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// The library and liveui moved from github.com/paulmanoni to the liveforge
// organization. Go doesn't follow the redirect, so an app's imports move
// with them.
var movedPaths = [][2]string{
	{"github.com/paulmanoni/laravel-go-liveview", modPath},
	{"github.com/paulmanoni/liveui", "github.com/liveforge/liveui"},
	{"github:paulmanoni/laravel-go-liveview", "github:liveforge/laravel-go-liveview"},
	{"github:paulmanoni/liveui", "github:liveforge/liveui"},
}

// oldModules are the modules a moved app's go.mod still requires.
func oldModules(root string) []string {
	gomod, err := os.ReadFile(filepath.Join(root, "go.mod"))
	if err != nil {
		return nil
	}
	var out []string
	for _, l := range strings.Split(string(gomod), "\n") {
		f := strings.Fields(strings.TrimPrefix(strings.TrimSpace(l), "require "))
		if len(f) >= 2 && (strings.HasPrefix(f[0], "github.com/paulmanoni/laravel-go-liveview") || strings.HasPrefix(f[0], "github.com/paulmanoni/liveui")) {
			out = append(out, f[0])
		}
	}
	return out
}

// moveImports rewrites the app's source, templates, scripts and
// package.json from the old paths to liveforge's, and drops the old
// modules from go.mod; go get then adds the new ones.
func moveImports(root string, w io.Writer) error {
	old := oldModules(root)
	if len(old) == 0 {
		return nil
	}
	fmt.Fprintln(w, "live: the library and liveui moved to github.com/liveforge; moving the app's imports")
	n := 0
	err := filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			if name := d.Name(); p != root && (strings.HasPrefix(name, ".") || name == "node_modules" || name == "vendor" || name == "storage" || name == "public") {
				return filepath.SkipDir
			}
			return nil
		}
		switch filepath.Ext(p) {
		case ".go", ".html", ".ts", ".js", ".mjs", ".vue", ".json", ".md":
		default:
			return nil
		}
		if d.Name() == "package-lock.json" || d.Name() == "go.mod" {
			return nil
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return nil
		}
		s := string(b)
		for _, m := range movedPaths {
			s = strings.ReplaceAll(s, m[0], m[1])
		}
		if s != string(b) {
			n++
			return os.WriteFile(p, []byte(s), d.Type().Perm()|0o644)
		}
		return nil
	})
	if err != nil {
		return err
	}
	args := []string{"mod", "edit"}
	for _, m := range old {
		args = append(args, "-droprequire="+m, "-dropreplace="+m)
	}
	if _, err := quiet(root, nil, "go", args...); err != nil {
		return err
	}
	fmt.Fprintf(w, "  ✓ %d file(s) rewritten; go.mod no longer requires %s\n", n, strings.Join(old, ", "))
	return nil
}
