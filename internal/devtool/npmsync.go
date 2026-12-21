package devtool

import (
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// The npm package (the browser client, the Vite plugin, the ui kit's
// scripts and styles) ships inside the Go module. The live commands copy
// it from the module go.mod resolves into the app, and package.json links
// to the copy, so go get alone moves both: there is no npm version to
// keep in step.
const (
	npmDest = ".live/npm/laravel-go-liveview"
	npmSpec = "file:./" + npmDest
	npmName = "laravel-go-liveview"
)

// npmSource is the copy's origin, written beside it: the module version
// and folder it came from.
const npmSource = ".live-source"

// libraryModule is the version and folder of the library go.mod resolves:
// the module cache's, or a replace's folder ("(replaced)"). Tests set it.
var libraryModule = goLibraryModule

func goLibraryModule(root string) (version, dir string, err error) {
	read := func() (string, string, error) {
		out, err := quiet(root, nil, "go", "list", "-m", "-json", modPath)
		if err != nil {
			return "", "", err
		}
		var m struct {
			Version, Dir string
			Replace      *struct{ Version, Dir string }
		}
		if err := json.Unmarshal([]byte(out), &m); err != nil {
			return "", "", fmt.Errorf("live: go list -m %s: %w", modPath, err)
		}
		if m.Replace != nil && m.Replace.Dir != "" {
			return "(replaced)", m.Replace.Dir, nil
		}
		return m.Version, m.Dir, nil
	}
	version, dir, err = read()
	if err == nil && dir == "" {
		// Required, not downloaded yet.
		if _, err = quiet(root, directEnv(), "go", "mod", "download", modPath); err == nil {
			version, dir, err = read()
		}
	}
	if err == nil && dir == "" {
		err = fmt.Errorf("live: go has no folder for %s; run go mod download", modPath)
	}
	return version, dir, err
}

// syncNPM copies the library's npm package from its Go module into
// .live/npm. A copy of the same version is left alone; one from a
// replace's folder is copied again each time, since its files change.
// It reports the version copied and whether anything was written.
func syncNPM(root string) (version string, changed bool, err error) {
	if modulePath(root) == modPath {
		return "", false, nil // liveview itself
	}
	version, dir, err := libraryModule(root)
	if err != nil {
		return "", false, err
	}
	dest := filepath.Join(root, filepath.FromSlash(npmDest))
	stamp := version + "\n" + dir + "\n"
	if version != "(replaced)" {
		if b, err := os.ReadFile(filepath.Join(dest, npmSource)); err == nil && string(b) == stamp {
			return version, false, nil
		}
	}
	files, err := npmFiles(dir)
	if err != nil {
		return "", false, err
	}
	tmp := dest + ".tmp"
	os.RemoveAll(tmp)
	for _, rel := range files {
		b, err := os.ReadFile(filepath.Join(dir, rel))
		if err != nil {
			return "", false, err
		}
		p := filepath.Join(tmp, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			return "", false, err
		}
		if err := os.WriteFile(p, b, 0o644); err != nil { // the module cache's are read-only
			return "", false, err
		}
	}
	if err := os.WriteFile(filepath.Join(tmp, npmSource), []byte(stamp), 0o644); err != nil {
		return "", false, err
	}
	if version == "(replaced)" && sameTree(tmp, dest) {
		os.RemoveAll(tmp)
		return version, false, nil
	}
	if err := os.RemoveAll(dest); err != nil {
		return "", false, err
	}
	return version, true, os.Rename(tmp, dest)
}

// npmFiles are the npm package's files in the module at dir: its
// package.json and what its "files" lists (folders, and globs such as
// ui/*.js), relative to dir.
func npmFiles(dir string) ([]string, error) {
	b, err := os.ReadFile(filepath.Join(dir, "package.json"))
	if err != nil {
		return nil, fmt.Errorf("live: %s has no npm package: %w", modPath, err)
	}
	var pkg struct{ Files []string }
	if err := json.Unmarshal(b, &pkg); err != nil {
		return nil, fmt.Errorf("live: %s's package.json: %w", modPath, err)
	}
	seen := map[string]bool{"package.json": true}
	out := []string{"package.json"}
	add := func(rel string) {
		rel = filepath.ToSlash(rel)
		if !seen[rel] {
			seen[rel] = true
			out = append(out, rel)
		}
	}
	for _, f := range pkg.Files {
		matches, _ := filepath.Glob(filepath.Join(dir, filepath.FromSlash(strings.TrimSuffix(f, "/"))))
		for _, m := range matches {
			st, err := os.Stat(m)
			if err != nil {
				continue
			}
			if !st.IsDir() {
				rel, _ := filepath.Rel(dir, m)
				add(rel)
				continue
			}
			filepath.WalkDir(m, func(p string, d fs.DirEntry, err error) error {
				if err == nil && !d.IsDir() {
					rel, _ := filepath.Rel(dir, p)
					add(rel)
				}
				return nil
			})
		}
	}
	return out, nil
}

// sameTree reports whether folders a and b hold the same files.
func sameTree(a, b string) bool {
	list := func(root string) map[string]string {
		m := map[string]string{}
		filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
			if err == nil && !d.IsDir() {
				rel, _ := filepath.Rel(root, p)
				data, _ := os.ReadFile(p)
				m[rel] = string(data)
			}
			return nil
		})
		return m
	}
	x, y := list(a), list(b)
	if len(x) != len(y) {
		return false
	}
	for k, v := range x {
		if y[k] != v {
			return false
		}
	}
	return true
}

var reNPMDep = regexp.MustCompile(`("` + npmName + `"\s*:\s*)"([^"]*)"`)

// npmSpecOf is how package.json installs the npm package, "" when it
// doesn't list it.
func npmSpecOf(root string) string {
	b, _ := os.ReadFile(filepath.Join(root, "package.json"))
	if m := reNPMDep.FindSubmatch(b); m != nil {
		return string(m[2])
	}
	return ""
}

// npmLinked reports whether node_modules has the package where
// package.json points: the copy in .live/npm.
func npmLinked(root string) bool {
	got, err := filepath.EvalSymlinks(filepath.Join(root, "node_modules", npmName))
	if err != nil {
		return false
	}
	want, err := filepath.EvalSymlinks(filepath.Join(root, filepath.FromSlash(npmDest)))
	return err == nil && got == want
}

// syncCommand is live sync: the npm package copied from the Go module
// and package.json pointing at it, for a build that runs npm ci before
// any live command (CI, a Dockerfile).
func syncCommand(root string, w io.Writer) error {
	version, changed, err := syncNPM(root)
	if err != nil {
		return err
	}
	e := newEdits(root, false)
	pkgChanged, err := initPackageJSON(e, root)
	if err != nil {
		return err
	}
	switch {
	case changed:
		fmt.Fprintf(w, "live: %s %s copied to %s\n", npmName, version, npmDest)
	default:
		fmt.Fprintf(w, "live: %s %s is in %s\n", npmName, version, npmDest)
	}
	if pkgChanged {
		fmt.Fprintf(w, "live: package.json installs it from %s; run npm install\n", npmDest)
	}
	return nil
}

// ensureNPM syncs the npm package and, when node_modules doesn't link to
// the copy yet, runs npm install. A failure is reported, not returned:
// the Go side still runs.
func ensureNPM(root string, w io.Writer) {
	if !exists(filepath.Join(root, "package.json")) {
		return
	}
	if spec := npmSpecOf(root); spec != "" && spec != npmSpec {
		return // the app links it elsewhere (a checkout); leave it
	}
	if _, _, err := syncNPM(root); err != nil {
		fmt.Fprintln(w, "live:", err)
		return
	}
	pkgChanged, err := initPackageJSON(newEdits(root, false), root)
	if err != nil {
		fmt.Fprintln(w, "live:", err)
		return
	}
	if pkgChanged || !npmLinked(root) {
		if err := step(root, nil, "npm", "install"); err != nil {
			fmt.Fprintln(w, "live:", err)
		}
	}
}
