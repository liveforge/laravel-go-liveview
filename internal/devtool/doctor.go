package devtool

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// doctor checks the app's liveview setup without changing it: that the
// Go modules, the npm package and the live command are one version, that
// npm installed the package, and that live install has nothing left to
// add. Each problem comes with the command that fixes it.
func doctor(root string, w io.Writer) error {
	fmt.Fprintln(w, "live doctor")
	problems := 0
	ok := func(format string, args ...any) { fmt.Fprintf(w, "  ✓ "+format+"\n", args...) }
	bad := func(format string, args ...any) {
		problems++
		fmt.Fprintf(w, "  ✗ "+format+"\n", args...)
	}
	finish := func() error {
		if problems == 0 {
			fmt.Fprintln(w, "live doctor: all good")
			return nil
		}
		return fmt.Errorf("doctor: %d problem(s)", problems)
	}

	if old := oldModules(root); len(old) > 0 {
		for i := range old {
			old[i], _, _ = strings.Cut(old[i], " ")
		}
		bad("go.mod requires %s, which moved to github.com/liveforge → go run %s/cmd/live@latest upgrade", strings.Join(old, ", "), modPath)
		return finish()
	}
	v := requiredVersions(root)
	want := v.lib
	switch {
	case v.lib == "":
		bad("go.mod doesn't require %s → live install", modPath)
		return finish()
	case libLess(v.lib, oneModule) && v.laravel == "":
		bad("go.mod requires %s %s but not %s/laravel → laravel live:upgrade %s", modPath, v.lib, modPath, v.lib)
	case libLess(v.lib, oneModule) && v.laravel != v.lib:
		bad("go.mod requires %s %s but %s/laravel %s → laravel live:upgrade %s", modPath, v.lib, modPath, v.laravel, v.lib)
	case libLess(v.lib, oneModule):
		ok("go.mod: %s and %s/laravel %s", modPath, modPath, want)
	case needsFold(root):
		var still []string
		for _, m := range foldedModules {
			if required(root, m) != "" {
				still = append(still, m)
			}
		}
		bad("go.mod requires %s, which %s %s has as packages of its one module → laravel live:upgrade", strings.Join(still, ", "), modPath, v.lib)
	default:
		ok("go.mod: %s %s", modPath, want)
	}

	switch spec := npmSpecOf(root); {
	case spec == "":
		bad("package.json lacks laravel-go-liveview → live install")
	case spec == npmSpec:
		b, _ := os.ReadFile(filepath.Join(root, filepath.FromSlash(npmDest), npmSource))
		switch from, dir, _ := strings.Cut(string(b), "\n"); {
		case from == want:
			ok("package.json: laravel-go-liveview from the Go module (%s, %s)", npmDest, want)
		case from == "(replaced)":
			ok("package.json: laravel-go-liveview from the Go module's replace (%s)", strings.TrimSpace(dir))
		default:
			bad("%s holds laravel-go-liveview %s, go.mod %s → laravel live:sync", npmDest, map[bool]string{true: "nothing", false: from}[from == ""], want)
		}
	case strings.HasPrefix(spec, "file:") || strings.HasPrefix(spec, "link:"):
		ok("package.json: laravel-go-liveview linked to %s", strings.TrimPrefix(strings.TrimPrefix(spec, "file:"), "link:"))
	default:
		bad("package.json installs laravel-go-liveview from %s, not from the Go module → laravel live:upgrade", spec)
	}
	if exists(filepath.Join(root, "node_modules", "laravel-go-liveview")) {
		ok("node_modules has laravel-go-liveview")
	} else {
		bad("node_modules lacks laravel-go-liveview → npm install")
	}

	switch cli := cliVersion(); {
	case cli == "":
		bad("the live command isn't on PATH → go install %s/cmd/live@%s", modPath, want)
	case cli != want:
		bad("the live command is %s, go.mod has %s → laravel live:upgrade %s", cli, want, want)
	default:
		ok("the live command is %s", cli)
	}

	// Component kits: the Go module and the npm package at one version,
	// and what live add copied.
	for _, k := range kitsOf(root) {
		kv := required(root, k)
		if kv != "" {
			d := npmKitDir(root, k)
			name := ""
			if d != "" {
				name = kitNPM(d).name
			}
			switch ref, has := npmRef(root, name); {
			case name == "":
				ok("%s %s (go.mod; no npm package installed, so no scripts or styles from it)", k, kv)
			case !has:
				ok("%s %s", k, kv)
			case ref != gitRef(kv):
				bad("package.json: %s at %s, go.mod has %s at %s → laravel live:upgrade %s@%s", name, ref, k, kv, kitTagName(k), kv)
			default:
				ok("%s %s, and %s at %s", k, kv, name, ref)
			}
		}
		for _, c := range copiedPackages(root) {
			if c.mod != k || internalPkg(c.rel) {
				continue
			}
			rel, _ := filepath.Rel(root, c.dir)
			if kv != "" && kitChanged(root, k, c.rel, c.version, kv) {
				fmt.Fprintf(w, "  • %s: copied from %s %s at %s; the kit has changed it by %s (live add %s --force --dry-run shows how)\n", rel, k, c.rel, c.version, kv, c.rel)
			} else {
				fmt.Fprintf(w, "  • %s: copied from %s %s at %s\n", rel, k, c.rel, c.version)
			}
		}
	}

	// The setup, by a dry run of live install's steps.
	var out bytes.Buffer
	s := &setup{root: root, module: modulePath(root), version: want, e: newEdits(root, true), w: &out}
	s.e.check = true
	if err := s.run(); err != nil {
		return err
	}
	if !s.e.changed() && s.todo == 0 {
		ok("setup: the package, a layout with the live entry, Vite, .air.toml and .gitignore")
		return finish()
	}
	var files []string
	for _, p := range s.e.order {
		rel, _ := filepath.Rel(root, p)
		files = append(files, rel)
	}
	if len(files) > 0 {
		bad("setup: live install would change %s → live install (--dry-run shows how)", strings.Join(files, ", "))
	}
	for _, l := range strings.Split(out.String(), "\n") {
		if strings.HasPrefix(l, "  → ") {
			bad("%s", strings.TrimPrefix(l, "  → "))
		}
	}
	return finish()
}

// npmRef is the git ref package.json installs the package name at.
func npmRef(root, name string) (ref string, has bool) {
	b, err := os.ReadFile(filepath.Join(root, "package.json"))
	if err != nil {
		return "", false
	}
	var pkg struct{ Dependencies, DevDependencies map[string]string }
	if json.Unmarshal(b, &pkg) != nil {
		return "", false
	}
	spec, has := pkg.DevDependencies[name]
	if !has {
		spec, has = pkg.Dependencies[name]
	}
	if i := strings.LastIndexByte(spec, '#'); i >= 0 {
		return spec[i+1:], has
	}
	return spec, has
}
