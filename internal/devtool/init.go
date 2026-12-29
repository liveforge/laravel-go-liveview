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
// prints to add. install runs npm install when package.json changed or
// node_modules doesn't link to the npm package's copy yet.
func initApp(root string, install bool, w io.Writer) error {
	fmt.Fprintln(w, "live:init")
	e := newEdits(root, false)
	pkgChanged, _, err := initSteps(e, root, w, true)
	if err != nil {
		return err
	}
	if install && (pkgChanged || npmSpecOf(root) == npmSpec && !npmLinked(root)) {
		fmt.Fprintln(w, "live:init: npm install")
		if err := step(root, nil, "npm", "install"); err != nil {
			return err
		}
	}
	fmt.Fprintln(w, "live:init: done. Start the app with laravel live:dev.")
	return nil
}

// initSteps makes live:init's changes through e, reporting each step to
// w: done (✓) or left to do by hand (→, counted in todo). pkgChanged says
// package.json gained the npm package, which then wants npm install.
// checks adds what live:init only checks: the Go registration and the
// layout (live install makes those itself).
func initSteps(e *edits, root string, w io.Writer, checks bool) (pkgChanged bool, todo int, err error) {
	done := func(format string, args ...any) { e.report(w, true, format, args...) }
	have := func(format string, args ...any) { e.report(w, false, format, args...) }
	left := func(format string, args ...any) { todo++; fmt.Fprintf(w, "  → "+format+"\n", args...) }

	// The npm package comes from the Go module: copied into .live/npm,
	// package.json linking to it. A dry run only says so.
	synced := e.dry
	if !e.dry {
		if v, changed, err := syncNPM(root); err != nil {
			left("copy the npm package from the Go module: %v", err)
		} else {
			synced = true
			if changed {
				done("%s: laravel-go-liveview %s, from the Go module", npmDest, v)
			}
		}
	}
	if synced {
		pkgChanged, err = initPackageJSON(e, root)
	}
	switch {
	case err != nil:
		return false, todo, err
	case pkgChanged:
		done("package.json: laravel-go-liveview from %s", npmDest)
	case synced:
		have("package.json has laravel-go-liveview")
	}

	ext := "js"
	if exists(filepath.Join(root, "tsconfig.json")) {
		ext = "ts"
	}
	entry := "resources/js/live." + ext
	if !e.exists(filepath.Join(root, entry)) {
		body := "// The live pages' entry: their layout loads it with {{vite \"" + entry + "\"}}.\n// The Vite plugin adds the islands the pages import.\n"
		if err := e.write(filepath.Join(root, entry), []byte(body)); err != nil {
			return pkgChanged, todo, err
		}
		done("%s: created", entry)
	} else {
		have("%s exists", entry)
	}

	if msgs, err := initVite(e, root, entry); err != nil {
		return pkgChanged, todo, err
	} else {
		for _, m := range msgs {
			switch m[0] {
			case '!':
				left("%s", m[1:])
			case '=':
				have("%s", m[1:])
			default:
				done("%s", m)
			}
		}
	}

	dirs := templateDirs(root)
	if msgs, err := initAir(e, root, dirs); err != nil {
		return pkgChanged, todo, err
	} else {
		for _, m := range msgs {
			if m[0] == '=' {
				have("%s", m[1:])
			} else {
				done("%s", m)
			}
		}
	}

	if added, err := ensureLines(e, filepath.Join(root, ".gitignore"), "/.live", "/public/live-islands.json"); err != nil {
		return pkgChanged, todo, err
	} else if len(added) > 0 {
		done(".gitignore: %s", strings.Join(added, ", "))
	} else {
		have(".gitignore ignores .live and public/live-islands.json")
	}

	if !e.check {
		if added, err := addSkill(e, root); err != nil {
			return pkgChanged, todo, err
		} else if added {
			done("%s: how a coding agent works on live pages", skillFile)
		}
	}

	if !checks {
		return pkgChanged, todo, nil
	}
	// Go code and layouts: checked, not edited.
	if !anyFileContains(root, ".go", "livelaravel.New(") {
		left("register the package in bootstrap/app.go:\n      var Live = livelaravel.New(livelaravel.Config{Templates: resources.Views, Vite: true})\n      laravel.Options{Packages: []laravel.Package{Live}}")
	} else if !anyFileContains(root, ".go", "Vite: true") {
		left("set Vite: true in livelaravel.Config, so Vite builds the components' scripts and islands")
	} else {
		have("livelaravel is registered with Vite")
	}
	if !anyFileContains(root, ".html", entry) {
		left("load the entry in the live layout's <head>: {{vite \"resources/css/app.css\" \"%s\"}}", entry)
	} else {
		have("a layout loads %s", entry)
	}
	return pkgChanged, todo, nil
}

// initPackageJSON points package.json at the npm package's copy in
// .live/npm: it adds it to devDependencies, or moves an install from
// GitHub (github:liveforge/laravel-go-liveview#v…) to it. Another local
// link (file:../liveview, a checkout) is the app's, and stays.
func initPackageJSON(e *edits, root string) (bool, error) {
	p := filepath.Join(root, "package.json")
	b, err := e.read(p)
	if err != nil {
		return false, fmt.Errorf("live:init: package.json: %w (an Inertia app has one)", err)
	}
	if m := reNPMDep.FindSubmatchIndex(b); m != nil {
		spec := string(b[m[4]:m[5]])
		if spec == npmSpec || strings.HasPrefix(spec, "file:") || strings.HasPrefix(spec, "link:") {
			return false, nil
		}
		out := string(b[:m[4]]) + npmSpec + string(b[m[5]:])
		return true, e.write(p, []byte(out))
	}
	var pkg map[string]json.RawMessage
	if err := json.Unmarshal(b, &pkg); err != nil {
		return false, fmt.Errorf("live:init: package.json: %w", err)
	}
	dep := `"` + npmName + `": "` + npmSpec + `"`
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
	return true, e.write(p, []byte(s))
}

// initVite adds the plugin, its import and the entry to vite.config.
// A message starting with ! is a step left to do by hand.
func initVite(e *edits, root, entry string) ([]string, error) {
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
	b, err := e.read(p)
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
		msgs = append(msgs, "="+name+" has the live() plugin")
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
	return msgs, e.write(p, []byte(s))
}

// initAir keeps air from rebuilding for live templates, which dev reads
// from disk on each render, and from waiting long for the old process.
func initAir(e *edits, root string, dirs []string) ([]string, error) {
	p := filepath.Join(root, ".air.toml")
	b, err := e.read(p)
	if os.IsNotExist(err) {
		return []string{"=no .air.toml: nothing to tune"}, nil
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
		msgs = append(msgs, "=.air.toml skips live templates")
	}
	if m := regexp.MustCompile(`(?m)^kill_delay\s*=\s*"([^"]*)"`).FindStringSubmatchIndex(s); m != nil {
		if d, err := time.ParseDuration(s[m[2]:m[3]]); err == nil && d > time.Second {
			s = s[:m[2]] + "500ms" + s[m[3]:]
			msgs = append(msgs, ".air.toml: kill_delay 500ms")
		}
	}
	return msgs, e.write(p, []byte(s))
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
func ensureLines(e *edits, p string, lines ...string) ([]string, error) {
	b, err := e.read(p)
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
	return added, e.write(p, []byte(s))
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
