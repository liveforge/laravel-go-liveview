package pagescript

import (
	"strings"
	"testing"
)

func TestParse(t *testing.T) {
	code := `
  const open = ref(false)
  let count = ref(0);
  const editing = ref(null)
  const title = computed(() => editing.value ? "Edit level" : "Add level")
  const total = computed(() => { return count.value * 2 })
  const label = 'a /* not a comment */ b'
  const re = /[/]+/g

  function add() { editing.value = null; open.value = true }
  const edit = (row) => { editing.value = row; open.value = true }
  async function save(form) {
    const err = await Save(editing.value?.ID ?? 0, form, { Name: "x" })
    const n = Rows.length + Math.max(1, 2) + ` + "`${Notice} ${ {a: 1}.a }`" + `
    if (!err) open.value = false
  }
`
	s, err := Parse(code)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, d := range s.Decls {
		got = append(got, string(d.Kind)+":"+d.Name+"="+d.Expr)
	}
	want := []string{
		"ref:open=false", "ref:count=0", "ref:editing=null",
		`computed:title=editing.value ? "Edit level" : "Add level"`,
		"computed:total=", // a block body: not drawn by the server
		"function:add=", "function:edit=", "function:save=",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("decls:\n%s", strings.Join(got, "\n"))
	}
	var uses []string
	for _, u := range s.Uses {
		k := "read"
		if u.Call {
			k = "call"
		}
		uses = append(uses, k+":"+u.Name)
	}
	// Save is called, Rows read; Name is a key, ID a property, Math the
	// browser's. Notice in a template literal isn't seen (it is text).
	if strings.Join(uses, " ") != "call:Save read:Rows" {
		t.Errorf("uses: %v", uses)
	}
	if d := s.Decl("open"); d == nil || d.Line != 2 {
		t.Errorf("open: %+v", d)
	}
}

func TestParseErrors(t *testing.T) {
	for code, want := range map[string]string{
		"const a = ref(1)\nconst a = ref(2)": "a is declared twice",
		"function f() {":                     "an unclosed {",
		"const s = 'x":                       "an unclosed string",
	} {
		if _, err := Parse(code); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: want %q, got %v", code, want, err)
		}
	}
}

func TestIdents(t *testing.T) {
	got := Idents(`open && row.Name == "x y" || { active: busy, 'b': z }.active`)
	if strings.Join(got, " ") != "open row busy z" {
		t.Errorf("idents: %v", got)
	}
}
