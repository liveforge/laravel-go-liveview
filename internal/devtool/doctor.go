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

	v := requiredVersions(root)
	want := v.lib
	switch {
	case v.lib == "":
		bad("go.mod doesn't require %s → live install", modPath)
		return finish()
	case v.laravel == "":
		bad("go.mod requires %s %s but not %s/laravel → laravel live:upgrade %s", modPath, v.lib, modPath, v.lib)
	case v.laravel != v.lib:
		bad("go.mod requires %s %s but %s/laravel %s → laravel live:upgrade %s", modPath, v.lib, modPath, v.laravel, v.lib)
	default:
		ok("go.mod: %s and %s/laravel %s", modPath, modPath, want)
	}

	switch ref, has := npmRef(root); {
	case !has:
		bad("package.json lacks laravel-go-liveview → live install")
	case ref != gitRef(want):
		bad("package.json: laravel-go-liveview at %s, go.mod at %s → laravel live:upgrade %s", ref, want, want)
	default:
		ok("package.json: laravel-go-liveview at %s", ref)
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

	// The setup, by a dry run of live install's steps.
	var out bytes.Buffer
	s := &setup{root: root, module: modulePath(root), version: want, e: newEdits(root, true), w: &out}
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

// npmRef is the git ref package.json installs laravel-go-liveview at.
func npmRef(root string) (ref string, has bool) {
	b, err := os.ReadFile(filepath.Join(root, "package.json"))
	if err != nil {
		return "", false
	}
	var pkg struct{ Dependencies, DevDependencies map[string]string }
	if json.Unmarshal(b, &pkg) != nil {
		return "", false
	}
	spec, has := pkg.DevDependencies["laravel-go-liveview"]
	if !has {
		spec, has = pkg.Dependencies["laravel-go-liveview"]
	}
	if i := strings.LastIndexByte(spec, '#'); i >= 0 {
		return spec[i+1:], has
	}
	return spec, has
}
