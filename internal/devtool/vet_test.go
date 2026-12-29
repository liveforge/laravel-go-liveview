package devtool

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// vetApp is a module with one page and one component.
func vetApp(t *testing.T, page string) string {
	t.Helper()
	root := t.TempDir()
	for name, src := range map[string]string{
		"go.mod": "module example.com/app\n\ngo 1.27\n",
		"site/orders.go": `package site

import (
	"context"

	live "github.com/liveforge/laravel-go-liveview"
)

type Order struct{ ID int; Name string }

type Orders struct {
	live.LiveComponent
	Rows []Order
}

func (o *Orders) Delete(ctx context.Context, id int) error { return nil }

type Card struct {
	live.Component
	Title    string "live:\",required\""
	Children live.Node
}
`,
		"site/card.html":   "<section><h2>{{ Title }}</h2>{{ Children }}</section>",
		"site/orders.html": page,
	} {
		p := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

func TestVetReportsEveryMistake(t *testing.T) {
	root := vetApp(t, `<script setup>
  import Card from "./card"
</script>
<Card title="Orders" titel="x">
  <p :if="Rows">open
  <p :if="len(Row) == 0">None</p>
  <li :for="_, o := range Rows">{{ o.Nam }} <button @click="Delet(o.ID)">x</button><button @click="Delete(o.ID, len(Rows))">y</button></li>
</Card>
<Badge />
`)
	var out strings.Builder
	err := vetTemplates(root, false, &out)
	if err == nil || !strings.Contains(err.Error(), "template mistake") {
		t.Fatalf("want an error, got %v", err)
	}
	got := out.String()
	for _, want := range []string{
		"orders.html:4:22: Card has no prop \"titel\"", "did you mean title?",
		"orders.html:5:4: <p>: no </p>",
		"orders.html:6:", "did you mean Rows?",
		"orders.html:7:", "did you mean Name?", "did you mean Delete?", "Delete takes 1 arguments, the template passes 2",
		"orders.html:9:", "Badge",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("no %q in:\n%s", want, got)
		}
	}

	out.Reset()
	if err := vetTemplates(root, true, &out); err == nil {
		t.Error("with -json a mistake is an error too")
	}
	for _, line := range strings.Split(strings.TrimSpace(out.String()), "\n") {
		var f finding
		if err := json.Unmarshal([]byte(line), &f); err != nil || f.File == "" || f.Line == 0 || f.Column == 0 || f.Severity == "" || f.Message == "" {
			t.Errorf("%v in %s", err, line)
		}
	}
}

func TestVetPassesACorrectTemplate(t *testing.T) {
	root := vetApp(t, `<script setup>
  import Card from "./card"
</script>
<Card title="Orders">
  <p :if="len(Rows) == 0">None</p>
  <ul :else><li :for="_, o := range Rows">{{ o.Name }} <button @click="Delete(o.ID)">x</button></li></ul>
</Card>
<script>
  const list = document.querySelector<HTMLSelectElement>("select")
</script>
`)
	var out strings.Builder
	if err := vetTemplates(root, false, &out); err != nil || out.Len() != 0 {
		t.Fatalf("%v\n%s", err, out.String())
	}
}

// One request looks at the module's files once, however many times it
// asks for the components; the next one sees what changed.
func TestLSPHoldsTheModuleDuringARequest(t *testing.T) {
	root := vetApp(t, "<p>x</p>")
	s := &lsp{root: root, docs: map[string]string{}}
	release := s.hold()
	if s.components()["card"] == nil {
		t.Fatal("no Card")
	}
	os.WriteFile(filepath.Join(root, "site", "badge.go"), []byte("package site\n\nimport live \"github.com/liveforge/laravel-go-liveview\"\n\ntype Badge struct{ live.Component }\n"), 0o644)
	os.WriteFile(filepath.Join(root, "site", "badge.html"), []byte("<b></b>"), 0o644)
	if s.components()["badge"] != nil {
		t.Error("it looked again during the request")
	}
	release()
	if s.components()["badge"] == nil {
		t.Error("the next request doesn't see the new component")
	}
}

func TestSkillIsAddedOnceToAnAppWithSkills(t *testing.T) {
	root := t.TempDir()
	e := newEdits(root, false)
	if added, err := addSkill(e, root); added || err != nil {
		t.Fatalf("an app without skills got one: %v", err)
	}
	os.MkdirAll(filepath.Join(root, ".agents/skills/database-and-models"), 0o755)
	os.WriteFile(filepath.Join(root, "AGENTS.md"), []byte("# App\n\n- `routes/` x\n\n## Skills\n\n- `database-and-models` x\n\nMore.\n"), 0o644)
	if added, err := addSkill(newEdits(root, false), root); !added || err != nil {
		t.Fatalf("%v %v", added, err)
	}
	agents, _ := os.ReadFile(filepath.Join(root, "AGENTS.md"))
	if !strings.Contains(string(agents), "- `database-and-models` x\n"+skillLine+"\n\nMore.") {
		t.Errorf("AGENTS.md: %s", agents)
	}
	p := filepath.Join(root, filepath.FromSlash(skillFile))
	os.WriteFile(p, []byte("ours"), 0o644)
	if added, _ := addSkill(newEdits(root, false), root); added {
		t.Error("the app's own version was replaced")
	}
}
