package devtool

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

// modPath is the library's module: the engine, its ui kit, the laravel
// adapter and liveotel (one module from v0.22.0).
const modPath = "github.com/liveforge/laravel-go-liveview"

// upgrade moves the project to version of the library (latest when
// empty): the Go modules it requires, the npm package when package.json
// lists it, and the live command the editor runs. The overlay is
// removed, so the next run writes it with the new generator, and
// live:init adds the setup the new version needs.
//
// Component kits move with it: a kit go.mod requires, one npm installed
// (its live-kit.json) or one live add copied from. A kit goes to its
// newest release that works with the library's version, or to the one
// named as liveui@v0.4.0 (or <module>@<version>). Copies are the app's,
// so they aren't changed: the ones the kit changed since are listed.
func upgrade(ov *overlay, args []string) error {
	version := "latest"
	root := ov.root
	pinned := map[string]string{} // kit module → version asked for
	for _, a := range args {
		if strings.HasPrefix(a, "-") {
			// Not a version: "--help" read as one moved the app before go get failed.
			return fmt.Errorf("usage: live:upgrade [version] [liveui@version] (no %s: it changes nothing until asked)", a)
		}
		name, v, isKit := strings.Cut(a, "@")
		switch {
		case isKit && name != "":
			mod := name
			if !strings.Contains(name, "/") {
				mod = kitModuleNamed(root, name)
				if mod == "" {
					return fmt.Errorf("live:upgrade: no kit named %s (go.mod, node_modules and live add's copies name none)", name)
				}
			}
			pinned[mod] = v
		case version == "latest":
			version = strings.TrimPrefix(a, "@")
		default:
			return fmt.Errorf("usage: live:upgrade [version] [liveui@version]")
		}
	}
	moved, err := moveImports(root, os.Stdout)
	if err != nil {
		return err
	}
	fold := foldsInto(version) && needsFold(root)
	if fold {
		if err := foldModules(root, os.Stdout); err != nil {
			return err
		}
	}
	kits := kitsOf(root)
	if foldsInto(version) {
		var keep []string // liveui is the library's ui now
		for _, k := range kits {
			if k != oldKitModule {
				keep = append(keep, k)
			}
		}
		kits = keep
	}
	for _, m := range moved {
		if m != modPath && !strings.HasPrefix(m, modPath+"/") && !contains(kits, m) {
			kits = append(kits, m)
		}
	}
	for mod := range pinned {
		if !contains(kits, mod) {
			kits = append(kits, mod)
		}
	}
	env := directEnv(kits...)

	gomod, err := os.ReadFile(filepath.Join(root, "go.mod"))
	if err != nil {
		return err
	}
	mods := []string{modPath + "@" + version}
	if !foldsInto(version) && (strings.Contains(string(gomod), modPath+"/laravel ") || contains(moved, modPath+"/laravel")) {
		mods = append(mods, modPath+"/laravel@"+version)
	}
	kitVersion := map[string]string{}
	for _, k := range kits {
		v, ok := pinned[k]
		if !ok {
			var err error
			if v, err = kitRelease(root, env, k, version); err != nil {
				return err
			}
		}
		kitVersion[k] = v
		if required(root, k) != "" || contains(moved, k) || pinned[k] != "" && npmKitDir(root, k) != "" {
			mods = append(mods, k+"@"+v)
		}
	}
	if err := step(root, env, "go", append([]string{"get"}, mods...)...); err != nil {
		return err
	}
	out, err := quiet(root, env, "go", "list", "-m", "-f", "{{.Version}}", modPath)
	if err != nil {
		return err
	}
	got := strings.TrimSpace(out)
	if got == "" {
		return fmt.Errorf("live:upgrade: go list found no version of %s", modPath)
	}

	npm := []string{}
	pkg, _ := os.ReadFile(filepath.Join(root, "package.json"))
	if strings.Contains(string(pkg), `"laravel-go-liveview"`) {
		npm = append(npm, "github:liveforge/laravel-go-liveview#"+gitRef(got))
	}
	var behind []string
	for _, k := range kits {
		kv := kitVersion[k]
		if required(root, k) != "" {
			kv = required(root, k) // as go get resolved it
		} else if kv == "latest" {
			if out, err := quiet(root, env, "go", "list", "-m", "-f", "{{.Version}}", k+"@latest"); err == nil {
				kv = strings.TrimSpace(out)
			}
		}
		kitVersion[k] = kv
		if d := npmKitDir(root, k); d != "" {
			if info := kitNPM(d); info.name != "" && strings.Contains(string(pkg), `"`+info.name+`"`) {
				npm = append(npm, info.spec(kv))
			}
		}
		for _, c := range copiedPackages(root) {
			if c.mod == k && !internalPkg(c.rel) && kitChanged(root, k, c.rel, c.version, kv) {
				rel, _ := filepath.Rel(root, c.dir)
				behind = append(behind, fmt.Sprintf("%s (from %s %s; the kit is at %s)", rel, c.rel, c.version, kv))
			}
		}
	}
	// Copies of the library's own ui package.
	for _, c := range copiedPackages(root) {
		if c.mod == modPath && !internalPkg(c.rel) && kitChanged(root, modPath, c.rel, c.version, got) {
			rel, _ := filepath.Rel(root, c.dir)
			behind = append(behind, fmt.Sprintf("%s (from %s %s; the library is at %s)", rel, c.rel, c.version, got))
		}
	}
	if len(npm) > 0 {
		if err := step(root, nil, "npm", append([]string{"install"}, npm...)...); err != nil {
			return err
		}
	}
	// The editor's language server and the generator of live:dev.
	if err := step(root, env, "go", "install", modPath+"/cmd/live@"+got); err != nil {
		return err
	}
	_ = os.RemoveAll(ov.dir)
	// A new version may need setup an older one didn't: live:init adds
	// only what is missing.
	if err := initApp(root, gitRef(got), true, os.Stdout); err != nil {
		return err
	}
	for _, k := range kits {
		fmt.Printf("live: %s is at %s.\n", k, kitVersion[k])
	}
	if len(behind) > 0 {
		fmt.Println("live: the kit has changed what these copies came from; live add <package> --force --dry-run shows how:")
		for _, b := range behind {
			fmt.Println("  " + b)
		}
	}
	fmt.Printf("live: upgraded to %s. Restart laravel live:dev, and reload your editor for the new live lsp.\n", got)
	return nil
}

// kitsOf are the component kits the app uses besides the library's own
// ui: those go.mod requires whose npm package npm installed, liveui when
// go.mod requires it, and those live add copied from.
func kitsOf(root string) []string {
	var out []string
	for _, k := range npmKits(root) {
		if k.mod != modPath && required(root, k.mod) != "" {
			out = append(out, k.mod)
		}
	}
	if required(root, oldKitModule) != "" && !contains(out, oldKitModule) {
		out = append(out, oldKitModule)
	}
	for _, c := range copiedPackages(root) {
		if c.mod != modPath && !contains(out, c.mod) {
			out = append(out, c.mod)
		}
	}
	return out
}

type npmKit struct{ mod, dir string }

// npmKits are the packages in node_modules with a live-kit.json.
func npmKits(root string) []npmKit {
	var out []npmKit
	nm := filepath.Join(root, "node_modules")
	look := func(dir string) {
		b, err := os.ReadFile(filepath.Join(dir, "live-kit.json"))
		if err != nil {
			return
		}
		var m struct{ Module string }
		if json.Unmarshal(b, &m) == nil && m.Module != "" {
			for _, p := range movedPaths {
				m.Module = strings.Replace(m.Module, p[0], p[1], 1)
			}
			out = append(out, npmKit{m.Module, dir})
		}
	}
	entries, _ := os.ReadDir(nm)
	for _, e := range entries {
		p := filepath.Join(nm, e.Name())
		if strings.HasPrefix(e.Name(), "@") {
			sub, _ := os.ReadDir(p)
			for _, s := range sub {
				look(filepath.Join(p, s.Name()))
			}
		} else {
			look(p)
		}
	}
	return out
}

// npmKitDir is where npm installed mod's npm package, "" when it didn't.
func npmKitDir(root, mod string) string {
	for _, k := range npmKits(root) {
		if k.mod == mod {
			return k.dir
		}
	}
	return ""
}

// kitModuleNamed is the kit module a short name (liveui) names.
func kitModuleNamed(root, name string) string {
	cands := kitsOf(root)
	cands = append(cands, oldKitModule)
	for _, k := range cands {
		if kitTagName(k) == strings.ToLower(name) {
			return k
		}
	}
	return ""
}

// kitRelease is the newest release of kit whose go.mod accepts the
// library at version: latest when version is, or when kit has no tags.
func kitRelease(root string, env []string, kit, version string) (string, error) {
	if version == "latest" {
		return "latest", nil
	}
	out, err := quiet(root, env, "go", "list", "-m", "-versions", kit)
	if err != nil {
		return "", err
	}
	vs := strings.Fields(out)
	if len(vs) <= 1 {
		return "latest", nil // no tags: its newest commit
	}
	vs = vs[1:]
	sort.Slice(vs, func(i, j int) bool { return semverLess(vs[j], vs[i]) })
	for _, v := range vs {
		out, err := quiet(root, env, "go", "mod", "download", "-json", kit+"@"+v)
		if err != nil {
			continue
		}
		var m struct{ GoMod string }
		if json.Unmarshal([]byte(out), &m) != nil || m.GoMod == "" {
			continue
		}
		need := required(filepath.Dir(m.GoMod), modPath)
		if need == "" {
			b, _ := os.ReadFile(m.GoMod)
			need = requireIn(string(b), modPath)
		}
		if need == "" || !semverLess(version, need) {
			return v, nil
		}
	}
	return "", fmt.Errorf("live:upgrade: no release of %s works with %s %s; name one with %s@<version>, or upgrade further", kit, modPath, version, kitTagName(kit))
}

// requireIn is the version a go.mod's text requires of mod.
func requireIn(gomod, mod string) string {
	for _, l := range strings.Split(gomod, "\n") {
		f := strings.Fields(strings.TrimPrefix(strings.TrimSpace(l), "require "))
		if len(f) >= 2 && f[0] == mod {
			return f[1]
		}
	}
	return ""
}

// semverLess orders vMAJOR.MINOR.PATCH versions; a pre-release or
// pseudo-version comes before its release.
func semverLess(a, b string) bool {
	parse := func(v string) ([3]int, string) {
		v = strings.TrimPrefix(strings.TrimSuffix(v, "+incompatible"), "v")
		core, pre, _ := strings.Cut(v, "-")
		var n [3]int
		for i, p := range strings.SplitN(core, ".", 3) {
			fmt.Sscan(p, &n[i])
		}
		return n, pre
	}
	na, pa := parse(a)
	nb, pb := parse(b)
	for i := range na {
		if na[i] != nb[i] {
			return na[i] < nb[i]
		}
	}
	switch {
	case pa == pb:
		return false
	case pa == "":
		return false
	case pb == "":
		return true
	}
	return pa < pb
}

func contains(s []string, v string) bool {
	for _, x := range s {
		if x == v {
			return true
		}
	}
	return false
}

// pseudo is a pseudo-version's commit: v0.0.0-20261213000000-abcdef123456.
var pseudo = regexp.MustCompile(`[.-]\d{14}-([0-9a-f]{12})$`)

// gitRef is the git ref npm installs for a module version: its tag, or
// a pseudo-version's commit.
func gitRef(version string) string {
	if m := pseudo.FindStringSubmatch(version); m != nil {
		return m[1]
	}
	return strings.TrimSuffix(version, "+incompatible")
}

// directEnv adds the library (and mods, such as a component kit) to
// GONOPROXY, so go fetches a tag just pushed from its repository rather
// than waiting for the proxy. Not GOPRIVATE: that would also skip the
// checksum database, which checks that a version is the one everyone
// else got.
func directEnv(mods ...string) []string {
	// go env reports GONOPROXY with its default, GOPRIVATE, filled in, so
	// setting it keeps the user's private modules off the proxy too.
	cur := os.Getenv("GONOPROXY")
	if cur == "" {
		if out, err := exec.Command("go", "env", "GONOPROXY").Output(); err == nil {
			cur = strings.TrimSpace(string(out))
		}
	}
	covered := func(mod string) bool {
		for _, p := range strings.Split(cur, ",") {
			if p = strings.TrimSpace(p); p != "" {
				if ok, _ := filepath.Match(p, mod); ok || p == mod || strings.HasPrefix(mod, strings.TrimSuffix(p, "/*")+"/") {
					return true
				}
			}
		}
		return false
	}
	add := cur
	for _, m := range append([]string{modPath}, mods...) {
		if !covered(m) {
			if add != "" {
				add += ","
			}
			add += m
		}
	}
	if add == cur {
		return nil
	}
	return []string{"GONOPROXY=" + add}
}

// step runs one command in dir, showing it and its output.
func step(dir string, env []string, name string, args ...string) error {
	fmt.Println("live:", name, strings.Join(args, " "))
	c := exec.Command(name, args...)
	c.Dir, c.Stdin, c.Stdout, c.Stderr = dir, os.Stdin, os.Stdout, os.Stderr
	c.Env = append(os.Environ(), env...)
	if err := c.Run(); err != nil {
		return fmt.Errorf("live:upgrade: %s %s: %w", name, strings.Join(args, " "), err)
	}
	return nil
}

func quiet(dir string, env []string, name string, args ...string) (string, error) {
	c := exec.Command(name, args...)
	c.Dir, c.Stderr = dir, os.Stderr
	c.Env = append(os.Environ(), env...)
	out, err := c.Output()
	if err != nil {
		return "", fmt.Errorf("live:upgrade: %s %s: %w", name, strings.Join(args, " "), err)
	}
	return string(out), nil
}
