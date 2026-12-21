package livelaravel_test

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	livelaravel "github.com/liveforge/laravel-go-liveview/laravel"
	"go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/console"
	"go.laravel.com/laraveltest"
	"go.laravel.com/routing"
)

type Board struct{}

// A component that is not registered fails the page with a hint (in
// debug mode the app starts, and the debug page shows it), except under
// live:dev, which starts laravel dev with the overlay instead.
func TestLiveDev(t *testing.T) {
	views := fstest.MapFS{
		"board.html":        {Data: []byte(`<script setup>import Unregistered from "./unregistered"</script><div><Unregistered /></div>`)},
		"unregistered.html": {Data: []byte(`<i></i>`)},
	}
	build := func() (*laravel.App, error) {
		return laravel.New(laravel.Options{
			Config:   laraveltest.Config(),
			Env:      config.NewEnv(nil),
			Packages: []laravel.Package{livelaravel.New(livelaravel.Config{Templates: views})},
			Routes: laravel.Routes{Web: func(*routing.Router, *config.Config) {
				livelaravel.Live("/", &Board{})
			}},
		})
	}
	app, err := build()
	if err != nil {
		t.Fatalf("a debug app starts with a broken template: %v", err)
	}
	res := httptest.NewRecorder()
	app.ServeHTTP(res, httptest.NewRequest("GET", "/", nil))
	app.Close()
	if res.Code != http.StatusInternalServerError || !strings.Contains(res.Body.String(), "laravel live:dev") {
		t.Fatalf("no hint on the page: %d %.300s", res.Code, res.Body.String())
	}

	args := os.Args
	t.Cleanup(func() { os.Args = args })
	os.Args = []string{"app", "live:dev"}
	a, err := build()
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	if res := httptest.NewRecorder(); true {
		a.ServeHTTP(res, httptest.NewRequest("GET", "/", nil))
		if res.Code != 503 {
			t.Fatalf("live:dev served a page: %d", res.Code)
		}
	}

	// A stand-in laravel CLI records the GOFLAGS laravel dev gets.
	bin, out := t.TempDir(), filepath.Join(t.TempDir(), "flags")
	script := "#!/bin/sh\necho \"$1 $GOFLAGS\" > " + out + "\n"
	if err := os.WriteFile(filepath.Join(bin, "laravel"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	inApp(t) // live:dev writes the registration into the module it runs in
	var stdout bytes.Buffer
	if err := a.Call(context.Background(), console.New(nil, &stdout, &stdout), "live:dev"); err != nil {
		t.Fatalf("live:dev: %v\n%s", err, stdout.String())
	}
	got, _ := os.ReadFile(out)
	if !strings.HasPrefix(string(got), "dev -overlay=") || !strings.Contains(string(got), "overlay.json") {
		t.Fatalf("laravel got %q", got)
	}
}

// inApp runs the rest of the test in an app module of its own, so what
// the live commands write lands there, not in liveview's module.
func inApp(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module app\n\ngo 1.27\n\nrequire go.laravel.com v0.3.0\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "main.go"), []byte("package main\n\nfunc main() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Chdir(dir)
}

// live:build runs go build with the overlay, so the binary registers
// every component.
func TestLiveBuild(t *testing.T) {
	args := os.Args
	t.Cleanup(func() { os.Args = args })
	os.Args = []string{"app", "live:build"}
	a, err := laravel.New(laravel.Options{
		Config:   laraveltest.Config(),
		Env:      config.NewEnv(nil),
		Packages: []laravel.Package{livelaravel.New(livelaravel.Config{Templates: fstest.MapFS{"x.html": {Data: []byte(`<script setup>import Unregistered from "./unregistered"</script><Unregistered />`)}, "unregistered.html": {Data: []byte(`<i></i>`)}}})},
	})
	if err != nil {
		t.Fatalf("live:build boots without components: %v", err)
	}
	defer a.Close()

	// A stand-in go records the build's arguments.
	real, err := exec.LookPath("go")
	if err != nil {
		t.Skip("no go command")
	}
	bin, out := t.TempDir(), filepath.Join(t.TempDir(), "args")
	script := "#!/bin/sh\nif [ \"$1\" = env ]; then exec " + real + " \"$@\"; fi\necho \"$@\" > " + out + "\n"
	if err := os.WriteFile(filepath.Join(bin, "go"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	inApp(t)
	var stdout bytes.Buffer
	if err := a.Call(context.Background(), console.New(nil, &stdout, &stdout), "live:build", "-o", "bin/app"); err != nil {
		t.Fatalf("live:build: %v\n%s", err, stdout.String())
	}
	got, _ := os.ReadFile(out)
	if !strings.HasPrefix(string(got), "build -overlay=") || !strings.HasSuffix(strings.TrimSpace(string(got)), "-o bin/app .") {
		t.Fatalf("go got %q", got)
	}
}

// live:upgrade moves every liveview dependency to one version: the Go
// module, the npm package and the live command. The laravel module of
// versions before v0.22.0 is dropped: the adapter is in the one module.
func TestLiveUpgrade(t *testing.T) {
	dir, bin := t.TempDir(), t.TempDir()
	log := filepath.Join(t.TempDir(), "log")
	os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module app\n\nrequire (\n\tgithub.com/liveforge/laravel-go-liveview v0.12.4\n\tgithub.com/liveforge/laravel-go-liveview/laravel v0.12.4\n)\n"), 0o644)
	os.WriteFile(filepath.Join(dir, "package.json"), []byte(`{"dependencies":{"laravel-go-liveview":"github:liveforge/laravel-go-liveview#v0.12.4"}}`), 0o644)
	lib, _ := filepath.Abs("..")
	fake := "#!/bin/sh\ncase \"$1 $2 $3\" in\n\"list -m -json\") echo '{\"Version\":\"v0.13.0\",\"Dir\":\"" + lib + "\"}'; exit;;\nesac\ncase \"$1 $2\" in\n\"env GOMOD\") echo \"$PWD/go.mod\";;\n\"env GONOPROXY\") echo;;\n\"list -m\") echo v0.13.0;;\n*) echo \"$(basename $0) $* GONOPROXY=$GONOPROXY GOPRIVATE=$GOPRIVATE\" >> " + log + ";;\nesac\n"
	for _, name := range []string{"go", "npm"} {
		if err := os.WriteFile(filepath.Join(bin, name), []byte(fake), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("GOPRIVATE", "")
	t.Setenv("GONOPROXY", "")
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	t.Chdir(dir)

	args := os.Args
	t.Cleanup(func() { os.Args = args })
	os.Args = []string{"app", "live:upgrade"}
	a, err := laravel.New(laravel.Options{Config: laraveltest.Config(), Env: config.NewEnv(nil),
		Packages: []laravel.Package{livelaravel.New(livelaravel.Config{Templates: fstest.MapFS{}})}})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	var stdout bytes.Buffer
	if err := a.Call(context.Background(), console.New(nil, &stdout, &stdout), "live:upgrade"); err != nil {
		t.Fatalf("live:upgrade: %v\n%s", err, stdout.String())
	}
	got, _ := os.ReadFile(log)
	want := "go mod edit -droprequire=github.com/liveforge/laravel-go-liveview/laravel -dropreplace=github.com/liveforge/laravel-go-liveview/laravel GONOPROXY= GOPRIVATE=\n" +
		"go get github.com/liveforge/laravel-go-liveview@latest GONOPROXY=github.com/liveforge/laravel-go-liveview GOPRIVATE=\n" +
		"go install github.com/liveforge/laravel-go-liveview/cmd/live@v0.13.0 GONOPROXY=github.com/liveforge/laravel-go-liveview GOPRIVATE=\n" +
		"npm install GONOPROXY= GOPRIVATE=\n"
	if string(got) != want {
		t.Fatalf("ran:\n%s\nwant:\n%s", got, want)
	}
	// The npm package now comes from the Go module, copied into .live/npm.
	pkg, _ := os.ReadFile(filepath.Join(dir, "package.json"))
	if !strings.Contains(string(pkg), `"laravel-go-liveview":"file:./.live/npm/laravel-go-liveview"`) {
		t.Errorf("package.json: %s", pkg)
	}
	if _, err := os.Stat(filepath.Join(dir, ".live/npm/laravel-go-liveview/client/vite.js")); err != nil {
		t.Errorf("no copy: %v", err)
	}
}

// live:upgrade takes the version as its one argument.
func TestLiveUpgradeArgument(t *testing.T) {
	args := os.Args
	t.Cleanup(func() { os.Args = args })
	os.Args = []string{"app", "live:upgrade"}
	a, err := laravel.New(laravel.Options{
		Config:   laraveltest.Config(),
		Env:      config.NewEnv(nil),
		Packages: []laravel.Package{livelaravel.New(livelaravel.Config{Templates: fstest.MapFS{"x.html": {Data: []byte(`<i></i>`)}}})},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	var out bytes.Buffer
	err = a.Call(context.Background(), console.New(nil, &out, &out), "live:upgrade", "v0.13.2", "extra")
	if err == nil || !strings.Contains(err.Error(), "unexpected argument `extra`") {
		t.Fatalf("want the version taken and a second argument refused, got %v", err)
	}
}
