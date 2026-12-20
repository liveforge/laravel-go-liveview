package live_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// The ui kit is a package of liveview's own module: an app requires the
// one module, and templates import the kit as "live/ui", by its full
// path, or by liveui's old path for a release.
func TestTheUIPackage(t *testing.T) {
	if testing.Short() {
		t.Skip("builds an app")
	}
	root := t.TempDir()
	liveRoot, _ := filepath.Abs(".")
	sum, _ := os.ReadFile(filepath.Join(liveRoot, "go.sum"))
	page := func(imports, body string) string {
		return "<main>\n<script setup>\n" + imports + "\n</script>\n" + body + "\n</main>"
	}
	files := map[string]string{
		"go.mod":                         "module example.com/app\n\ngo 1.27\n\nrequire github.com/liveforge/laravel-go-liveview v0.0.0\n\nreplace github.com/liveforge/laravel-go-liveview => " + liveRoot + "\n",
		"go.sum":                         string(sum),
		"components/button.go":           "package components\n\nimport live \"github.com/liveforge/laravel-go-liveview\"\n\ntype Button struct{ live.Component }\n",
		"components/button.html":         `<p class="app-button">mine</p>`,
		"components/zz_live_register.go": register("components", "Button"),
		"pages/home.go":                  "package pages\n\nimport live \"github.com/liveforge/laravel-go-liveview\"\n\ntype Home struct{ live.Component }\n",
		"pages/home.html": page(`import {
    Badge,
    LiveButton,
  } from "live/ui"
  import Button from "@/components/button"`, `<Button /><LiveButton>Save</LiveButton><Badge>New</Badge>`),
		"pages/zz_live_register.go": register("pages", "Home"),
		"main.go": `package main

import (
	"fmt"
	"io"
	"net/http/httptest"

	live "github.com/liveforge/laravel-go-liveview"
	_ "github.com/liveforge/laravel-go-liveview/ui"
	_ "example.com/app/components"
	"example.com/app/pages"
)

func main() {
	e, err := live.New(live.Config{})
	if err != nil {
		fmt.Println("err:", err)
		return
	}
	rec := httptest.NewRecorder()
	e.Page(func() any { return &pages.Home{} }).ServeHTTP(rec, httptest.NewRequest("GET", "/", nil))
	b, _ := io.ReadAll(rec.Result().Body)
	fmt.Println(rec.Code, string(b))
}
`,
	}
	for name, src := range files {
		p := filepath.Join(root, name)
		os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	run := func() string {
		cmd := exec.Command("go", "run", ".")
		cmd.Dir = root
		cmd.Env = append(os.Environ(), "GOWORK=off", "GOFLAGS=-mod=mod")
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("go run: %v\n%s", err, out)
		}
		return string(out)
	}
	kit := func(out string) bool {
		return strings.HasPrefix(out, "200 ") && strings.Contains(out, `class="lu-button`) && strings.Contains(out, "Save") && strings.Contains(out, "lu-badge")
	}

	// live/ui, in braces over several lines; LiveButton is the kit's
	// Button beside the app's own.
	if out := run(); !kit(out) || !strings.Contains(out, `<p class="app-button">mine</p>`) {
		t.Fatalf("live/ui:\n%s", out)
	}
	// The full path, and liveui's old one, name the same package.
	for _, spec := range []string{"github.com/liveforge/laravel-go-liveview/ui", "github.com/liveforge/liveui/components"} {
		os.WriteFile(filepath.Join(root, "pages/home.html"), []byte(page(`import { Badge, Button } from "`+spec+`"`, `<Button>Save</Button><Badge>New</Badge>`)), 0o644)
		if out := run(); !kit(out) {
			t.Fatalf("%s:\n%s", spec, out)
		}
	}
	// A name the package lacks lists its components by the full path.
	os.WriteFile(filepath.Join(root, "pages/home.html"), []byte(page(`import { Modal } from "live/ui"`, `<Modal />`)), 0o644)
	if out := run(); !strings.Contains(out, `"github.com/liveforge/laravel-go-liveview/ui": that package's components are`) || !strings.Contains(out, "Button") {
		t.Fatalf("a wrong name:\n%s", out)
	}
}
