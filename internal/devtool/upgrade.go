package devtool

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
)

// modPath is the library's module; its laravel package is a module of
// its own under it.
const modPath = "github.com/paulmanoni/laravel-go-liveview"

// upgrade moves the project to version of the library (latest when
// empty): the Go modules it requires, the npm package when package.json
// lists it, and the live command the editor runs. The overlay is
// removed, so the next run writes it with the new generator, and
// live:init adds the setup the new version needs.
func upgrade(ov *overlay, args []string) error {
	version := "latest"
	switch len(args) {
	case 0:
	case 1:
		version = strings.TrimPrefix(args[0], "@")
	default:
		return fmt.Errorf("usage: live:upgrade [version]")
	}
	root := ov.root
	env := directEnv()

	gomod, err := os.ReadFile(filepath.Join(root, "go.mod"))
	if err != nil {
		return err
	}
	mods := []string{modPath + "@" + version}
	if strings.Contains(string(gomod), modPath+"/laravel ") {
		mods = append(mods, modPath+"/laravel@"+version)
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

	if pkg, err := os.ReadFile(filepath.Join(root, "package.json")); err == nil && strings.Contains(string(pkg), `"laravel-go-liveview"`) {
		if err := step(root, nil, "npm", "install", "github:paulmanoni/laravel-go-liveview#"+gitRef(got)); err != nil {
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
	fmt.Printf("live: upgraded to %s. Restart laravel live:dev, and reload your editor for the new live lsp.\n", got)
	return nil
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

// directEnv adds the library to GONOPROXY, so go fetches a tag just
// pushed from its repository rather than waiting for the proxy. Not
// GOPRIVATE: that would also skip the checksum database, which checks
// that a version is the one everyone else got.
func directEnv() []string {
	// go env reports GONOPROXY with its default, GOPRIVATE, filled in, so
	// setting it keeps the user's private modules off the proxy too.
	cur := os.Getenv("GONOPROXY")
	if cur == "" {
		if out, err := exec.Command("go", "env", "GONOPROXY").Output(); err == nil {
			cur = strings.TrimSpace(string(out))
		}
	}
	for _, p := range strings.Split(cur, ",") {
		if p = strings.TrimSpace(p); p != "" {
			if ok, _ := filepath.Match(p, modPath); ok || p == modPath || strings.HasPrefix(modPath, strings.TrimSuffix(p, "/*")+"/") {
				return nil
			}
		}
	}
	if cur != "" {
		cur += ","
	}
	return []string{"GONOPROXY=" + cur + modPath}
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
