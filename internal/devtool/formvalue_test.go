package devtool

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// formApp is an app with a form component of a record, whose template is lines.
func formApp(t *testing.T, lines []string) (root, file string) {
	t.Helper()
	root = t.TempDir()
	dir := filepath.Join(root, "components")
	os.MkdirAll(dir, 0o755)
	os.WriteFile(filepath.Join(root, "go.mod"), []byte("module app\n"), 0o644)
	os.WriteFile(filepath.Join(dir, "level_form.go"), []byte(`package components

import live "github.com/liveforge/laravel-go-liveview"

type LevelForm struct {
	live.Component
	ID    int64
	Name  string // what it is called
	Level int64
}

func (f *LevelForm) Rules() any  { return nil }
func (f *LevelForm) Save() error { return nil }

type FieldBox struct {
	live.Component
	Name  string
	Value string
}

var _, _ = live.Register[LevelForm](), live.Register[FieldBox]()
`), 0o644)
	os.WriteFile(filepath.Join(dir, "field_box.html"), []byte(`<input attrs name="{{ Name }}" value="{{ Value }}">`), 0o644)
	file = filepath.Join(dir, "level_form.html")
	os.WriteFile(file, []byte(strings.Join(lines, "\n")), 0o644)
	return root, file
}

func TestLSPVModel(t *testing.T) {
	lines := []string{
		`<script setup>import FieldBox from "./field_box"</script>`,
		`<form @submit="Save">`,
		`<FieldBox v-model="Name" />`,
		`<FieldBox v-model="Levle" />`,
		`<input name="level">`,
		`<FieldBox  />`,
		`<input v-model="Name" >`,
		`<textarea ></textarea>`,
		`</form>`,
		`<input >`,
	}
	root, file := formApp(t, lines)
	c := start(t, root)
	uri := pathURI(file)
	var notes []map[string]any
	c.notify("textDocument/didOpen", map[string]any{"textDocument": map[string]any{"uri": uri, "languageId": "html", "version": 1, "text": strings.Join(lines, "\n")}})
	at := func(line int, s string, more int) map[string]any {
		return map[string]any{"textDocument": map[string]any{"uri": uri}, "position": position{line, strings.Index(lines[line], s) + more}}
	}
	if res := string(c.call("textDocument/completion", at(2, `Name"`, 1), &notes)); !strings.Contains(res, `"label":"Level"`) || !strings.Contains(res, `"label":"Name"`) || strings.Contains(res, `"label":"Rules"`) {
		t.Errorf("completion of v-model's field: %s", res)
	}
	said := fmt.Sprint(notes)
	if !strings.Contains(said, "v-model: LevelForm has no field Levle a form sets (did you mean Level?)") {
		t.Errorf("an unknown field isn't reported: %s", said)
	}
	if !strings.Contains(said, `the input "level" doesn't show LevelForm.Level`) {
		t.Errorf("an input that opens empty isn't reported: %s", said)
	}
	if strings.Contains(said, "field Name a form sets") {
		t.Errorf("a valid v-model is reported: %s", said)
	}
	if res := string(c.call("textDocument/completion", at(5, "<FieldBox ", 10), nil)); !strings.Contains(res, `"label":"v-model"`) {
		t.Errorf("v-model isn't offered: %s", res)
	}
	for line, want := range map[int]bool{6: false, 7: true, 9: false} { // one has it already; one is outside the form
		off := strings.Index(lines[line], " >") + 1
		res := string(c.call("textDocument/completion", map[string]any{"textDocument": map[string]any{"uri": uri}, "position": position{line, off}}, nil))
		if strings.Contains(res, `"label":"v-model"`) != want {
			t.Errorf("v-model offered in %s: want %v: %.300s", lines[line], want, res)
		}
	}
	if res := string(c.call("textDocument/hover", at(2, `Name"`, 1), nil)); !strings.Contains(res, "Name") || !strings.Contains(res, "string") {
		t.Errorf("hover: %s", res)
	}
	if res := string(c.call("textDocument/definition", at(2, `Name"`, 1), nil)); !strings.Contains(res, "level_form.go") || !strings.Contains(res, `"line":7`) {
		t.Errorf("definition: %s", res)
	}
}

func TestVetNamesInputsThatOpenEmpty(t *testing.T) {
	root, _ := formApp(t, []string{
		`<form @submit="Save"><input name="name">`,
		`<input name="level" value="{{old "level" .Level}}"><input v-model="Level"><input name="q">`,
		`<textarea name="name"></textarea><textarea name="name">{{old "name" .Name}}</textarea><input type="password" name="name">`,
		`</form><input name="level">`,
	})
	var out strings.Builder
	if err := vetTemplates(root, false, &out); err != nil {
		t.Fatal(err)
	}
	got := out.String()
	if strings.Count(got, "opens it empty") != 2 || !strings.Contains(got, `level_form.html:1:23: hint: the input "name" doesn't show LevelForm.Name, so an edit opens it empty and a save clears it; write v-model="Name" in place of its name`) || !strings.Contains(got, "level_form.html:3:") {
		t.Error(got)
	}
}
