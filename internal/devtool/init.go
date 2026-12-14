package devtool

import (
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

// initApp sets up a go.laravel.com app with an Inertia frontend for live
// pages: the npm package, the Vite plugin and the live entry, air's
// rebuilds and .gitignore. Each step is skipped when it is already done,
// so it can run again; what it can't edit safely (Go code, a layout) it
// prints to add. version is the npm package's git ref; install runs npm
// install when package.json changed.
func initApp(root, version string, install bool, w io.Writer) error {
	done := func(format string, args ...any) { fmt.Fprintf(w, "  ✓ "+format+"\n", args...) }
	todo := func(format string, args ...any) { fmt.Fprintf(w, "  → "+format+"\n", args...) }

	fmt.Fprintln(w, "live:init")
	pkgChanged, err := initPackageJSON(root, version)
	switch {
	case err != nil:
		return err
	case pkgChanged:
		done("package.json: laravel-go-liveview %s", version)
	default:
		done("package.json has laravel-go-liveview")
	}

	ext := "js"
	if exists(filepath.Join(root, "tsconfig.json")) {
		ext = "ts"
	}
	entry := "resources/js/live." + ext
	if !exists(filepath.Join(root, entry)) {
		if err := os.MkdirAll(filepath.Join(root, "resources", "js"), 0o755); err != nil {
			return err
		}
		body := "// The live pages' entry: their layout loads it with {{vite \"" + entry + "\"}}.\n// The Vite plugin adds the islands the pages import.\n"
		if err := os.WriteFile(filepath.Join(root, entry), []byte(body), 0o644); err != nil {
			return err
		}
		done("%s: created", entry)
	} else {
		done("%s exists", entry)
	}

	if msgs, err := initVite(root, entry); err != nil {
		return err
	} else {
		for _, m := range msgs {
			if strings.HasPrefix(m, "!") {
				todo("%s", m[1:])
			} else {
				done("%s", m)
			}
		}
	}

	dirs := templateDirs(root)
	if msgs, err := initAir(root, dirs); err != nil {
		return err
	} else {
		for _, m := range msgs {
			done("%s", m)
		}
	}

	if added, err := ensureLines(filepath.Join(root, ".gitignore"), "/.live", "/public/live-islands.json"); err != nil {
		return err
	} else if len(added) > 0 {
		done(".gitignore: %s", strings.Join(added, ", "))
	} else {
		done(".gitignore ignores .live and public/live-islands.json")
	}

	// Go code and layouts: checked, not edited.
	if !anyFileContains(root, ".go", "livelaravel.New(") {
		todo("register the package in bootstrap/app.go:\n      var Live = livelaravel.New(livelaravel.Config{Templates: resources.Views, Vite: true})\n      laravel.Options{Packages: []laravel.Package{Live}}")
	} else if !anyFileContains(root, ".go", "Vite: true") {
		todo("set Vite: true in livelaravel.Config, so Vite builds the components' scripts and islands")
	} else {
		done("livelaravel is registered with Vite")
	}
	if !anyFileContains(root, ".html", entry) {
		todo("load the entry in the live layout's <head>: {{vite \"resources/css/app.css\" \"%s\"}}", entry)
	} else {
		done("a layout loads %s", entry)
	}

	if pkgChanged && install {
		fmt.Fprintln(w, "live:init: npm install")
		if err := step(root, nil, "npm", "install"); err != nil {
			return err
		}
	}
	fmt.Fprintln(w, "live:init: done. Start the app with laravel live:dev.")
	return nil
}

// initPackageJSON adds the npm package to devDependencies.
func initPackageJSON(root, version string) (bool, error) {
	p := filepath.Join(root, "package.json")
	b, err := os.ReadFile(p)
	if err != nil {
		return false, fmt.Errorf("live:init: package.json: %w (an Inertia app has one)", err)
	}
	if strings.Contains(string(b), `"laravel-go-liveview"`) {
		return false, nil
	}
	var pkg map[string]json.RawMessage
	if err := json.Unmarshal(b, &pkg); err != nil {
		return false, fmt.Errorf("live:init: package.json: %w", err)
	}
	dep := `"laravel-go-liveview": "github:paulmanoni/laravel-go-liveview#` + version + `"`
	s := string(b)
	// Keep the file as written: add the line to devDependencies, or add
	// the section before the last brace.
	if loc := regexp.MustCompile(`"devDependencies"\s*:\s*\{`).FindStringIndex(s); loc != nil {
		indent := lineIndent(s, loc[0])
		inner := indent + indentUnit(s)
		rest := strings.TrimLeft(s[loc[1]:], " \t\r\n")
		sep := ","
		if strings.HasPrefix(rest, "}") {
			sep = ""
		}
		s = s[:loc[1]] + "\n" + inner + dep + sep + s[loc[1]:]
	} else {
		end := strings.LastIndex(s, "}")
		unit := indentUnit(s)
		body := strings.TrimRight(s[:end], " \t\r\n")
		s = body + ",\n" + unit + `"devDependencies": {` + "\n" + unit + unit + dep + "\n" + unit + "}\n" + s[end:]
	}
	var check map[string]any
	if err := json.Unmarshal([]byte(s), &check); err != nil {
		return false, fmt.Errorf("live:init: package.json: couldn't add the package (%v); add %s to devDependencies", err, dep)
	}
	return true, os.WriteFile(p, []byte(s), 0o644)
}

// initVite adds the plugin, its import and the entry to vite.config.
// A message starting with ! is a step left to do by hand.
func initVite(root, entry string) ([]string, error) {
	var p string
	for _, n := range []string{"vite.config.ts", "vite.config.mts", "vite.config.js", "vite.config.mjs"} {
		if exists(filepath.Join(root, n)) {
			p = filepath.Join(root, n)
			break
		}
	}
	if p == "" {
		return []string{"!no vite.config: add live() from \"laravel-go-liveview/vite\" to its plugins"}, nil
	}
	name := filepath.Base(p)
	b, err := os.ReadFile(p)
	if err != nil {
		return nil, err
	}
	s := string(b)
	q := `'`
	if strings.Count(s, `"`) > strings.Count(s, `'`) {
		q = `"`
	}
	var msgs []string
	if !strings.Contains(s, "laravel-go-liveview/vite") {
		line := "import live from " + q + "laravel-go-liveview/vite" + q + ";\n"
		at := 0
		for _, m := range regexp.MustCompile(`(?m)^import .*\n`).FindAllStringIndex(s, -1) {
			at = m[1]
		}
		s = s[:at] + line + s[at:]
		msgs = append(msgs, name+": import live")
	}
	if !regexp.MustCompile(`\blive\(`).MatchString(s) {
		loc := regexp.MustCompile(`plugins\s*:\s*(?:\w+\(\s*\(\)\s*=>\s*)?\[`).FindStringIndex(s)
		if loc == nil {
			msgs = append(msgs, "!"+name+": add live() to the plugins")
		} else {
			indent := lineIndent(s, loc[0]) + indentUnit(s)
			stem := strings.TrimSuffix(filepath.Base(entry), filepath.Ext(entry))
			call := "live({ entry: /resources[\\\\/]js[\\\\/]" + stem + "\\." + strings.TrimPrefix(filepath.Ext(entry), ".") + "$/ }),"
			s = s[:loc[1]] + "\n" + indent + call + s[loc[1]:]
			msgs = append(msgs, name+": live() plugin")
		}
	} else {
		msgs = append(msgs, name+" has the live() plugin")
	}
	if !strings.Contains(s, entry) {
		loc := regexp.MustCompile(`laravel\(\s*\{[^}]*?input\s*:\s*\[`).FindStringIndex(s)
		if loc == nil {
			msgs = append(msgs, "!"+name+": add "+entry+" to laravel()'s input")
		} else {
			end := strings.IndexByte(s[loc[1]:], ']')
			list := strings.TrimRight(s[loc[1]:loc[1]+end], " \t\r\n,")
			add := q + entry + q
			if strings.TrimSpace(list) != "" {
				add = ", " + add
			}
			s = s[:loc[1]] + list + add + s[loc[1]+end:]
			msgs = append(msgs, name+": "+entry+" in laravel()'s input")
		}
	}
	return msgs, os.WriteFile(p, []byte(s), 0o644)
}

// initAir keeps air from rebuilding for live templates, which dev reads
// from disk on each render, and from waiting long for the old process.
func initAir(root string, dirs []string) ([]string, error) {
	p := filepath.Join(root, ".air.toml")
	b, err := os.ReadFile(p)
	if os.IsNotExist(err) {
		return []string{"no .air.toml: nothing to tune"}, nil
	}
	if err != nil {
		return nil, err
	}
	s := string(b)
	var msgs []string
	var want []string
	for _, d := range dirs {
		want = append(want, regexp.QuoteMeta(d)+`/.*\.html$`)
	}
	quoted := func(re string) string { return `"` + strings.ReplaceAll(re, `\`, `\\`) + `"` }
	var missing []string
	for _, re := range want {
		if !strings.Contains(s, quoted(re)) {
			missing = append(missing, quoted(re))
		}
	}
	if len(missing) > 0 {
		if loc := regexp.MustCompile(`(?m)^exclude_regex\s*=\s*\[`).FindStringIndex(s); loc != nil {
			end := loc[1] + strings.IndexByte(s[loc[1]:], ']')
			list := strings.TrimRight(s[loc[1]:end], " ,")
			sep := ", "
			if strings.TrimSpace(list) == "" {
				sep = ""
			}
			s = s[:loc[1]] + list + sep + strings.Join(missing, ", ") + s[end:]
		} else {
			line := "# Live templates are read from disk on each render in development: a\n# save needs a refresh, not a rebuild.\nexclude_regex = [" + strings.Join(missing, ", ") + "]\n"
			if loc := regexp.MustCompile(`(?m)^\[build\]\s*\n`).FindStringIndex(s); loc != nil {
				s = s[:loc[1]] + line + s[loc[1]:]
			} else {
				s += "\n[build]\n" + line
			}
		}
		msgs = append(msgs, ".air.toml: live templates don't rebuild")
	} else if len(want) > 0 {
		msgs = append(msgs, ".air.toml skips live templates")
	}
	if m := regexp.MustCompile(`(?m)^kill_delay\s*=\s*"([^"]*)"`).FindStringSubmatchIndex(s); m != nil {
		if d, err := time.ParseDuration(s[m[2]:m[3]]); err == nil && d > time.Second {
			s = s[:m[2]] + "500ms" + s[m[3]:]
			msgs = append(msgs, ".air.toml: kill_delay 500ms")
		}
	}
	return msgs, os.WriteFile(p, []byte(s), 0o644)
}

// templateDirs are the top folders holding templates beside Go structs
// (handlers), or handlers for an app that has none yet.
func templateDirs(root string) []string {
	seen := map[string]bool{}
	for _, f := range templateFiles(root) {
		rel, err := filepath.Rel(root, f)
		if err != nil || strings.HasPrefix(rel, "resources") {
			continue
		}
		dir := filepath.Dir(f)
		gos, _ := filepath.Glob(filepath.Join(dir, "*.go"))
		if len(gos) == 0 {
			continue
		}
		top := strings.Split(filepath.ToSlash(rel), "/")[0]
		if top != "" && top != filepath.Base(f) {
			seen[top] = true
		}
	}
	if len(seen) == 0 {
		return []string{"handlers"}
	}
	var out []string
	for d := range seen {
		out = append(out, d)
	}
	sort.Strings(out)
	return out
}

// ensureLines appends the lines a file lacks, creating it if needed.
func ensureLines(p string, lines ...string) ([]string, error) {
	b, err := os.ReadFile(p)
	if err != nil && !os.IsNotExist(err) {
		return nil, err
	}
	have := map[string]bool{}
	for _, l := range strings.Split(string(b), "\n") {
		l = strings.TrimSpace(l)
		have[l], have[strings.TrimSuffix(l, "/")] = true, true
		have["/"+strings.TrimPrefix(l, "/")] = true
	}
	var added []string
	s := string(b)
	for _, l := range lines {
		if have[l] || have[strings.TrimPrefix(l, "/")] {
			continue
		}
		if s != "" && !strings.HasSuffix(s, "\n") {
			s += "\n"
		}
		s += l + "\n"
		added = append(added, l)
	}
	if len(added) == 0 {
		return nil, nil
	}
	return added, os.WriteFile(p, []byte(s), 0o644)
}

func exists(p string) bool { _, err := os.Stat(p); return err == nil }

// anyFileContains reports whether a file of the module with ext holds s.
func anyFileContains(root, ext, s string) bool {
	found := false
	filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil || found {
			return filepath.SkipAll
		}
		if d.IsDir() {
			if n := d.Name(); p != root && (strings.HasPrefix(n, ".") || n == "node_modules" || n == "vendor" || n == "storage" || n == "public") {
				return filepath.SkipDir
			}
			return nil
		}
		if strings.HasSuffix(p, ext) && !strings.HasSuffix(p, "_test.go") {
			if b, err := os.ReadFile(p); err == nil && strings.Contains(string(b), s) {
				found = true
			}
		}
		return nil
	})
	return found
}

// lineIndent is the indentation of the line holding off.
func lineIndent(s string, off int) string {
	start := strings.LastIndexByte(s[:off], '\n') + 1
	end := start
	for end < len(s) && (s[end] == ' ' || s[end] == '\t') {
		end++
	}
	return s[start:end]
}

// indentUnit is the file's indentation step: a tab, or its smallest run
// of leading spaces.
func indentUnit(s string) string {
	best := ""
	for _, l := range strings.Split(s, "\n") {
		if strings.HasPrefix(l, "\t") {
			return "\t"
		}
		n := len(l) - len(strings.TrimLeft(l, " "))
		if n > 0 && n < len(l) && (best == "" || n < len(best)) {
			best = l[:n]
		}
	}
	if best == "" {
		return "  "
	}
	return best
}
