package live_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// register is a package's generated registration file.
func register(pkg string, types ...string) string {
	s := "package " + pkg + "\n\nimport (\n\t\"embed\"\n\n\t_live \"github.com/liveforge/laravel-go-liveview\"\n)\n\n//go:embed *.html\nvar _liveFiles embed.FS\n\nvar _ = _live.Files(_liveFiles)\n"
	for _, t := range types {
		s += "var _ = _live.Register[" + t + "]()\n"
	}
	return s
}

// A kit is another module: the app imports its components by Go package,
// and both may have a component of the same name.
func TestComponentKitModule(t *testing.T) {
	if testing.Short() {
		t.Skip("builds a two-module app")
	}
	root := t.TempDir()
	liveRoot, _ := filepath.Abs(".")
	sum, _ := os.ReadFile(filepath.Join(liveRoot, "go.sum"))
	files := map[string]string{
		"kit/go.mod":                     "module example.com/kit\n\ngo 1.26\n\nrequire github.com/liveforge/laravel-go-liveview v0.0.0\n\nreplace github.com/liveforge/laravel-go-liveview => " + liveRoot + "\n",
		"kit/go.sum":                     string(sum),
		"kit/dialog/dialog.go":           "package dialog\n\nimport live \"github.com/liveforge/laravel-go-liveview\"\n\ntype Dialog struct {\n\tlive.Component\n\tTitle    string\n\tChildren live.Node\n}\n\ntype Confirm struct{ live.Component }\n",
		"kit/dialog/dialog.html":         `<section class="kit-dialog"><h2>{{ Title }}</h2>{{ Children }}</section>`,
		"kit/dialog/confirm.html":        `<b>confirm</b>`,
		"kit/dialog/zz_live_register.go": register("dialog", "Confirm", "Dialog"),

		"app/go.mod":                         "module example.com/app\n\ngo 1.26\n\nrequire (\n\tgithub.com/liveforge/laravel-go-liveview v0.0.0\n\texample.com/kit v0.0.0\n)\n\nreplace (\n\tgithub.com/liveforge/laravel-go-liveview => " + liveRoot + "\n\texample.com/kit => ../kit\n)\n",
		"app/go.sum":                         string(sum),
		"app/components/dialog.go":           "package components\n\nimport live \"github.com/liveforge/laravel-go-liveview\"\n\ntype Dialog struct{ live.Component }\n",
		"app/components/dialog.html":         `<p class="app-dialog">mine</p>`,
		"app/components/zz_live_register.go": register("components", "Dialog"),
		"app/pages/home.go":                  "package pages\n\nimport live \"github.com/liveforge/laravel-go-liveview\"\n\ntype Home struct{ live.Component }\n\ntype Wrong struct{ live.Component }\n",
		"app/pages/home.html": `<main>
<script setup>
import Dialog from "@/components/dialog"
import KitDialog from "example.com/kit/dialog"
</script>
<Dialog /><KitDialog title="Hi">body</KitDialog>
</main>`,
		"app/pages/wrong.html":          "<main>\n<script setup>\nimport Modal from \"example.com/kit/dialog\"\n</script>\n<Modal />\n</main>",
		"app/pages/zz_live_register.go": register("pages", "Home", "Wrong"),
		"app/main.go": `package main

import (
	"fmt"
	"io"
	"net/http/httptest"

	live "github.com/liveforge/laravel-go-liveview"
	_ "example.com/app/components"
	_ "example.com/kit/dialog"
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
		cmd.Dir = filepath.Join(root, "app")
		cmd.Env = append(os.Environ(), "GOWORK=off", "GOFLAGS=-mod=mod")
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("go run: %v\n%s", err, out)
		}
		return string(out)
	}

	// Wrong imports a name the package doesn't have: the error lists them.
	if out := run(); !strings.Contains(out, `import Modal from "example.com/kit/dialog": that package's components are Confirm, Dialog`) {
		t.Fatalf("a wrong name:\n%s", out)
	}
	os.WriteFile(filepath.Join(root, "app/pages/wrong.html"), []byte("<main>\n<script setup>\nimport Confirm from \"example.com/kit/dialog\"\n</script>\n<Confirm />\n</main>"), 0o644)
	out := run()
	if !strings.HasPrefix(out, "200 ") || !strings.Contains(out, `<p class="app-dialog">mine</p>`) || !strings.Contains(out, `<section class="kit-dialog"><h2>Hi</h2>body</section>`) {
		t.Fatalf("the app's and the kit's Dialog:\n%s", out)
	}

	// One import brings several of a package's components.
	os.WriteFile(filepath.Join(root, "app/pages/home.html"), []byte(`<main>
<script setup>
import Dialog from "@/components/dialog"
import { KitDialog, Confirm } from "example.com/kit/dialog"
</script>
<Dialog /><KitDialog title="Hi">body</KitDialog><Confirm />
</main>`), 0o644)
	if out := run(); !strings.HasPrefix(out, "200 ") || !strings.Contains(out, `<section class="kit-dialog"><h2>Hi</h2>body</section>`) || !strings.Contains(out, `<b>confirm</b>`) {
		t.Fatalf("named imports:\n%s", out)
	}
	os.WriteFile(filepath.Join(root, "app/pages/wrong.html"), []byte("<main>\n<script setup>\nimport { Confirm, Modal } from \"example.com/kit/dialog\"\n</script>\n<Confirm /><Modal />\n</main>"), 0o644)
	if out := run(); !strings.Contains(out, `import Modal from "example.com/kit/dialog": that package's components are Confirm, Dialog`) {
		t.Fatalf("a wrong name in braces:\n%s", out)
	}
}
