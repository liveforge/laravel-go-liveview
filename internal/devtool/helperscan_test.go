package devtool

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// A template's helper imports are registered in its own package, which
// imports the helper package: nothing is written into that package.
func TestOverlayRegistersHelpers(t *testing.T) {
	root := t.TempDir()
	liveRoot, _ := filepath.Abs("../..")
	sum, _ := os.ReadFile(filepath.Join(liveRoot, "go.sum"))
	write(t, root, map[string]string{
		"go.mod":  "module example.com/app\n\ngo 1.26\n\nrequire github.com/liveforge/laravel-go-liveview v0.0.0\n\nreplace github.com/liveforge/laravel-go-liveview => " + liveRoot + "\n",
		"go.sum":  string(sum),
		"main.go": "package main\n\nimport _ \"example.com/app/pages\"\n\nfunc main() {}\n",
		"format/format.go": `package format

type Tone string

const (
	ToneSuccess Tone = "success"
	ToneDanger  Tone = "danger"
)

const MaxRows = 50 // untyped: left out

var Currency = "TZS"

func Commas(n int) string              { return "" }
func Upper(s string) (string, error)   { return s, nil }
func Pair(n int) (int, int)            { return n, n }
func Map[T any](x T) T                 { return x }
func (t Tone) Label() string           { return string(t) }
func unexported() string               { return "" }
`,
		"pages/orders.go":   "package pages\n\nimport live \"github.com/liveforge/laravel-go-liveview\"\n\ntype Orders struct{ live.Component }\n\nfunc Local(s string) string { return s }\n",
		"pages/orders.html": "<script setup>\n  import { Commas, Tone } from \"@/format\"\n  import format from \"@/format\"\n  import { Local } from \"./\"\n</script>\n<p>{{ Commas(1) }} {{ Tone.Success }} {{ format.Upper(\"a\") }} {{ Local(\"b\") }}</p>\n",
	})
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	o := newOverlay(root)
	o.inTree = true
	if _, err := o.refresh(); err != nil {
		t.Fatal(err)
	}
	src, err := os.ReadFile(filepath.Join(root, "pages", "zz_live_register.go"))
	if err != nil {
		t.Fatal(err)
	}
	got := string(src)
	flat := strings.Join(strings.Fields(got), " ")
	for _, want := range []string{
		`_lh0 "example.com/app/format"`,
		`_ = _live.Helpers("example.com/app/format", map[string]any{`,
		`"Commas": _lh0.Commas,`, `"Tone.Success": _lh0.ToneSuccess,`, `"Upper": _lh0.Upper,`, `"Currency": _lh0.Currency,`,
		`_ = _live.Helpers("example.com/app/pages", map[string]any{`, `"Local": Local,`,
	} {
		if !strings.Contains(flat, strings.Join(strings.Fields(want), " ")) {
			t.Errorf("missing %s in\n%s", want, got)
		}
	}
	for _, not := range []string{`"Pair"`, `"Map"`, `"MaxRows"`, `"Label"`, `unexported`} {
		if strings.Contains(got, not) {
			t.Errorf("%s registered:\n%s", not, got)
		}
	}
	if out, _ := exec.Command("gofmt", "-l", filepath.Join(root, "pages")).Output(); len(out) > 0 {
		t.Errorf("the generated file isn't gofmt's:\n%s", got)
	}
	if _, err := os.Stat(filepath.Join(root, "format", "zz_live_register.go")); err == nil {
		t.Error("a file was written into the helper package")
	}
	cmd := exec.Command("go", "build", "-mod=mod", "./...")
	cmd.Dir = root
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, out)
	}
}
