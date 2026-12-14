package devtool

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestSends(t *testing.T) {
	root := t.TempDir()
	write(t, root, map[string]string{
		"go.mod": "module example.com/app\n",
		"a.go": `package app

import (
	"context"

	lv "github.com/paulmanoni/laravel-go-liveview"
	"example.com/app/orders"
)

type Points struct{ Values []float64 }
type Ticked struct{}
type Saved struct{}

func send(ctx context.Context, p Points, s *Saved) {
	lv.Send(ctx, Points{})
	lv.Send(ctx, &orders.Placed{})
	lv.Send(ctx, p)
	lv.Send(ctx, s)
	t := Ticked{}
	lv.Send(ctx, t)
	var c orders.Cancelled
	lv.Send(ctx, &c)
}
`,
		"b_test.go": "package app\n\nimport lv \"github.com/paulmanoni/laravel-go-liveview\"\n\nfunc x() { lv.Send(nil, Other{}) }\n",
	})
	si := sends(root)
	if got := strings.Join(si.sorted(), ","); got != "Cancelled,Placed,Points,Saved,Ticked" || !si.complete {
		t.Fatalf("got %s complete=%v", got, si.complete)
	}
	if s := si.names["Points"]; filepath.Base(s.File) != "a.go" || s.Line != 15 {
		t.Errorf("site %+v", s)
	}
	write(t, root, map[string]string{"c.go": "package app\n\nimport live \"github.com/paulmanoni/laravel-go-liveview\"\n\nfunc y(ctx any, m any) { live.Send(nil, m); live.Send(nil, make()) }\n"})
	if si := sends(root); si.complete {
		t.Error("an interface value left the list complete")
	}
}

// The registration file lists the sends, so a template's on("Name") is
// checked when it loads.
func TestOverlaySends(t *testing.T) {
	root := t.TempDir()
	liveRoot, _ := filepath.Abs("../..")
	sum, _ := os.ReadFile(filepath.Join(liveRoot, "go.sum"))
	write(t, root, map[string]string{
		"go.mod": "module example.com/app\n\ngo 1.26\n\nrequire github.com/paulmanoni/laravel-go-liveview v0.0.0\n\nreplace github.com/paulmanoni/laravel-go-liveview => " + liveRoot + "\n",
		"go.sum": string(sum),
		"main.go": `package main

import (
	"context"
	"fmt"

	live "github.com/paulmanoni/laravel-go-liveview"
)

type Points struct{ Values []float64 }

type Chart struct{ live.Component }

type Board struct{ live.LiveComponent }

func (b *Board) Refresh(ctx context.Context) error { return live.Send(ctx, Points{}) }

func main() {
	e, err := live.New(live.Config{})
	fmt.Println("err:", err, e != nil)
}
`,
		"board.html": "<script setup>import Chart from \"./chart\"</script><main><Chart /></main>",
		"chart.html": "<canvas></canvas>\n<script setup>\non(\"Pointz\", (m) => draw(m));\n</script>",
	})
	for _, v := range []string{"GOCACHE", "GOMODCACHE"} {
		out, _ := exec.Command("go", "env", v).Output()
		t.Setenv(v, strings.TrimSpace(string(out)))
	}
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	o := newOverlay(root)
	if _, err := o.refresh(); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("go", "run", "-overlay="+o.file(), ".")
	cmd.Dir = root
	cmd.Env = append(os.Environ(), "GOWORK=off", "GOFLAGS=-mod=mod")
	out, _ := cmd.CombinedOutput()
	if !strings.Contains(string(out), `chart.html:3: on("Pointz"): no live.Send in the module sends a Pointz (did you mean Points?)`) {
		t.Fatalf("go run:\n%s", out)
	}
	write(t, root, map[string]string{"chart.html": "<canvas></canvas>\n<script setup>on(\"Points\", (m) => draw(m))</script>"})
	cmd = exec.Command("go", "run", "-overlay="+o.file(), ".")
	cmd.Dir = root
	cmd.Env = append(os.Environ(), "GOWORK=off", "GOFLAGS=-mod=mod")
	if out, _ := cmd.CombinedOutput(); !strings.Contains(string(out), "err: <nil>") {
		t.Fatalf("go run:\n%s", out)
	}
}

const sentGo = `package live

import (
	"context"

	live "github.com/paulmanoni/laravel-go-liveview"
)

type Base struct{ At int64 }

// ChartPoints is a chart's new points.
type ChartPoints struct {
	Base
	Points []float64 ` + "`json:\"points\"`" + `
	Rows   []Row     ` + "`json:\"rows,omitempty\"`" + `
	Secret string    ` + "`json:\"-\"`" + `
}

func (p *Picker) Refresh(ctx context.Context) error { return live.Send(ctx, ChartPoints{}) }
`

func TestSendsInTheEditor(t *testing.T) {
	root, dir := setupModule(t)
	os.WriteFile(filepath.Join(dir, "sent.go"), []byte(sentGo), 0o644)
	c := start(t, root)
	uri := pathURI(filepath.Join(dir, "sparkline.html"))
	text := "<canvas></canvas>\n<script setup>\n  on(\"ChartPoints\", (m) => m);\n  on(\"ChartPonts\", (m) => m);\n  Live.on(\"Other\", f);\n</script>\n"
	var notes []map[string]any
	c.notify("textDocument/didOpen", map[string]any{"textDocument": map[string]any{"uri": uri, "languageId": "html", "version": 1, "text": text}})
	c.call("textDocument/hover", map[string]any{"textDocument": map[string]any{"uri": uri}, "position": position{2, 3}}, &notes)
	d := fmt.Sprint(notes)
	if !strings.Contains(d, `on(\"ChartPonts\"): no live.Send in the module sends a ChartPonts (did you mean ChartPoints?)`) && !strings.Contains(d, `on("ChartPonts"): no live.Send in the module sends a ChartPonts (did you mean ChartPoints?)`) {
		t.Errorf("diagnostics: %s", d)
	}
	if strings.Contains(d, `on("ChartPoints")`) || strings.Contains(d, "Other") {
		t.Errorf("flagged a sent name or Live.on: %s", d)
	}
	c.call("shutdown", nil, nil)
	c.notify("exit", nil)
}

func TestSendsTypes(t *testing.T) {
	root, dir := setupModule(t)
	os.WriteFile(filepath.Join(dir, "sent.go"), []byte(sentGo), 0o644)
	if _, err := writeTypes(root); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(filepath.Join(root, ".live", "types", "sends.d.ts"))
	got := string(b)
	for _, want := range []string{
		"/** Sent at resources/views/sent.go:19 */\n  ChartPoints: ChartPoints;",
		"export interface ChartPoints {\n  At: number;\n  points: number[];\n  rows?: Row[];\n}",
		"export interface Row {\n  N: number;\n}",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("sends.d.ts lacks %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "Secret") || strings.Contains(got, "[name: string]") {
		t.Errorf("sends.d.ts:\n%s", got)
	}
	env, _ := os.ReadFile(filepath.Join(root, ".live", "types", "env.d.ts"))
	if !strings.Contains(string(env), "on<K extends keyof Sends & string>(name: K, fn: (data: Sends[K]) => void): void;") {
		t.Errorf("env.d.ts:\n%s", env)
	}
}
