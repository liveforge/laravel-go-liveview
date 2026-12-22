// Package devtool is the live command: it runs the go command, or
// laravel dev, with components registered through a build overlay. Both
// cmd/live and the laravel package's live:dev command run it.
package devtool

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
)

// Usage is the command line Run accepts.
const Usage = "live dev | new page|component|layout Name [dir] [--island=vue] | fmt [paths] | lsp | types | build | run | test | vet | install | list | overlay | register | clean | upgrade [version] [liveui@version] | init | install [--dry-run] [--version v] | doctor | sync | add <component>... [--dry-run] [--force] [--list] | version [go args]"

// ErrUsage is returned for an unknown command.
var ErrUsage = errors.New("usage: " + Usage)

// Run runs one live command (dev, build, overlay, ...) in the Go module
// of the working directory.
func Run(cmd string, args []string) error {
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
		if err := vetTemplates(root, os.Stderr); err != nil {
			return err
		}
	}
	if cmd == "build" && !SkipAssets {
		ensureNPM(root, os.Stderr)
		if err := buildAssets(root); err != nil {
			return err
		}
	}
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
