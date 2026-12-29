// Package devtool is the live command: it runs the go command, or
// laravel dev, with components registered through a build overlay. Both
// cmd/live and the laravel package's live:dev command run it.
package devtool

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"slices"
	"strings"
)

// Usage is the command line Run accepts.
const Usage = "live help | dev | new page|component|layout Name [dir] [--island=vue] | fmt [paths] | lsp | types | build | run | test | vet | install | list | overlay | register | clean | upgrade [version] [liveui@version] | init | install [--dry-run] [--version v] | doctor | sync | add <component>... [--dry-run] [--force] [--list] | version [go args]"

const helpText = `live runs the go command with your live pages and components registered.

Check
  live vet [-json] [packages]  every mistake in the templates, then go vet
  live test [packages]         go test
  live doctor                  the setup: versions, npm package, layout

Work
  live dev                     run the app, and rebuild when a file changes
  live new page Orders [dir]   a page's struct, template and test
  live new component Card [dir] [--island=vue]
  live new layout Admin [dir] [--live]
  live add dialog              copy a ui kit component into the app (--list, --dry-run)
  live fmt [paths]             format the templates
  live types                   TypeScript types for component scripts
  live lsp                     the language server for editors

Build and set up
  live build | run | list      the go command
  live install [--dry-run]     set liveview up in a go.laravel.com app
  live upgrade [version]       move everything to one version
  live sync                    copy the npm package, before npm ci
  live register                write the registrations, for plain go build
  live overlay | clean         the build overlay's path; remove it
  live version

Docs: https://liveforge.github.io/laravel-go-liveview/
`

// ErrUsage is returned for an unknown command.
var ErrUsage = errors.New("usage: " + Usage)

// Run runs one live command (dev, build, overlay, ...) in the Go module
// of the working directory.
func Run(cmd string, args []string) error {
	if cmd == "help" || cmd == "-h" || cmd == "--help" {
		fmt.Print(helpText)
		return nil
	}
	if cmd == "lsp" {
		return ServeLSP(os.Stdin, os.Stdout)
	}
	if cmd == "new" {
		return Generate(args)
	}
	if cmd == "version" {
		v := ownVersion()
		if v == "" {
			v = "(devel)"
		}
		fmt.Println("live " + v)
		return nil
	}
	root, err := moduleRoot()
	if err != nil {
		return err
	}
	ov := newOverlay(root)
	switch cmd {
	case "fmt":
		return Fmt(root, args)
	case "types":
		n, err := writeTypes(root)
		if err != nil {
			return err
		}
		fmt.Printf("live: wrote .live/types for %d components\n", n)
		return nil
	case "overlay":
		if _, err := ov.refresh(); err != nil {
			return err
		}
		fmt.Println(ov.file())
		return nil
	case "register":
		// The registration files go into the packages, to commit: plain
		// go build and go test then register the components, without
		// the overlay. Later runs keep them there and current.
		ov.inTree = true
		if _, err := ov.refresh(); err != nil {
			return err
		}
		fmt.Println("live: wrote zz_live_register*.go into the packages; commit them, and plain go build and go test register the components")
		return nil
	case "clean":
		return os.RemoveAll(ov.dir)
	case "dev":
		return dev(ov, args)
	case "upgrade":
		return upgrade(ov, args)
	case "install":
		if installArgs(args) {
			return install(root, args, os.Stdout)
		}
		return goCommand(ov, root, cmd, args)
	case "doctor":
		return doctor(root, os.Stdout)
	case "sync":
		return syncCommand(root, os.Stdout)
	case "add":
		return add(root, args, os.Stdout)
	case "init":
		out, err := quiet(root, directEnv(), "go", "list", "-m", "-f", "{{.Version}}", modPath)
		if err != nil || strings.TrimSpace(out) == "" {
			return fmt.Errorf("live:init: the module doesn't require %s yet: go get %s/laravel first", modPath, modPath)
		}
		return initApp(root, true, os.Stdout)
	case "build", "run", "test", "vet", "list":
		return goCommand(ov, root, cmd, args)
	}
	return ErrUsage
}

// goCommand runs a go command with the components registered through the
// overlay.
func goCommand(ov *overlay, root, cmd string, args []string) error {
	if _, err := ov.refresh(); err != nil {
		return err
	}
	if cmd == "vet" {
		// Both run, so one look shows what is wrong in Go and templates.
		i := slices.IndexFunc(args, func(a string) bool { return a == "-json" || a == "--json" })
		if i >= 0 {
			args = slices.Delete(slices.Clone(args), i, i+1)
		}
		out := io.Writer(os.Stderr)
		if i >= 0 {
			out = os.Stdout
		}
		bad := vetTemplates(root, i >= 0, out)
		if len(args) == 0 {
			args = []string{"./..."}
		}
		if err := goTool(ov, cmd, args); err != nil {
			return err
		}
		return bad
	}
	if cmd == "build" && !SkipAssets {
		ensureNPM(root, os.Stderr)
		if err := buildAssets(root); err != nil {
			return err
		}
	}
	return goTool(ov, cmd, args)
}

// goTool is the go command with the overlay.
func goTool(ov *overlay, cmd string, args []string) error {
	c := exec.Command("go", append([]string{cmd, "-overlay=" + ov.file()}, args...)...)
	c.Stdin, c.Stdout, c.Stderr = os.Stdin, os.Stdout, os.Stderr
	return c.Run()
}

// installArgs says live install means the installer, not go install:
// no arguments, or only the installer's own.
func installArgs(args []string) bool {
	for i := 0; i < len(args); i++ {
		switch a := args[i]; {
		case a == "--dry-run" || a == "-n" || strings.HasPrefix(a, "--version="):
		case a == "--version":
			i++
		default:
			return false
		}
	}
	return true
}

func moduleRoot() (string, error) {
	out, err := exec.Command("go", "env", "GOMOD").Output()
	if err != nil {
		return "", fmt.Errorf("go env GOMOD: %w", err)
	}
	mod := strings.TrimSpace(string(out))
	if mod == "" || mod == os.DevNull {
		return "", fmt.Errorf("not inside a Go module")
	}
	return strings.TrimSuffix(mod, string(os.PathSeparator)+"go.mod"), nil
}
