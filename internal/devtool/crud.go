package devtool

import (
	"bytes"
	"errors"
	"fmt"
	"go/ast"
	"go/format"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"text/template"
)

// laravel make:live Products handlers/pages/products --model=Product
// writes the page of a model's rows: a table that searches, sorts and
// pages, a form in a dialog to add and edit one, a delete that asks, and
// a feature test. It reads the model's fields; what it can't give an input
// it says.

// crudField is a field of the model the form edits.
type crudField struct {
	Name, Column, Label string
	Type                string // the model's
	Form                string // the form's: a number is a pointer, to start empty
	Input               string // "text", "number" or "checkbox"
	Rules, Value        string
	Sample, Other       string // what the test types
	Shown               string // how the table shows Sample
}

type crudData struct {
	genData
	Module, Model, Import string
	Noun, Nouns, FormID   string
	Fields                []crudField
	First                 crudField // the text the table searches and the test looks for
	Blank, Values, Create string
}

func generateCRUD(root, dir, name, modelName string) error {
	if !goName.MatchString(modelName) {
		return fmt.Errorf("--model=%s: name a model's Go type, like Product", modelName)
	}
	fields, left, err := modelFields(root, modelName)
	if err != nil {
		return err
	}
	snake := strings.ReplaceAll(kebab(name), "-", "_")
	formName := modelName + "Form"
	d := crudData{
		genData: genData{Package: packageOf(dir), Name: name, Snake: snake, Kebab: kebab(name), Title: words(name), Var: "p"},
		Module:  modulePath(root), Model: modelName, FormID: kebab(modelName),
		Noun: strings.ToLower(words(modelName)), Nouns: strings.ToLower(words(name)), Fields: fields,
	}
	for _, f := range fields {
		if d.First.Name == "" && f.Input == "text" {
			d.First = f
		}
	}
	if d.First.Name == "" {
		return fmt.Errorf("--model=%s: the page needs a text field to list and search by, and models.%s has none", modelName, modelName)
	}
	abs, _ := filepath.Abs(dir)
	rel, err := filepath.Rel(root, abs)
	if err != nil || strings.HasPrefix(rel, "..") {
		return fmt.Errorf("%s is outside the app", dir)
	}
	d.Import = d.Module + "/" + filepath.ToSlash(rel)
	var blank, values, create []string
	for _, f := range fields {
		zero := map[string]string{"text": `""`, "number": "null", "checkbox": "false"}[f.Input]
		blank = append(blank, f.Column+": "+zero)
		values = append(values, fmt.Sprintf("%q: %s", f.Column, f.Value))
		create = append(create, f.Name+": "+f.Value)
	}
	d.Blank, d.Values, d.Create = strings.Join(blank, ", "), strings.Join(values, ", "), strings.Join(create, ", ")

	form := strings.ReplaceAll(kebab(formName), "-", "_")
	files := map[string]string{
		filepath.Join(dir, snake+".go"):   crudPageGo,
		filepath.Join(dir, snake+".html"): crudPageHTML,
		filepath.Join(dir, form+".go"):    crudFormGo,
		filepath.Join(dir, form+".html"):  crudFormHTML,
	}
	order := []string{filepath.Join(dir, snake+".go"), filepath.Join(dir, snake+".html"), filepath.Join(dir, form+".go"), filepath.Join(dir, form+".html")}
	if exists(filepath.Join(root, "tests", "tests.go")) {
		p := filepath.Join(root, "tests", "feature", snake+"_test.go")
		files[p], order = crudTest, append(order, p)
	}
	out := map[string][]byte{}
	for p, text := range files {
		if exists(p) {
			return fmt.Errorf("%s exists; nothing written", p)
		}
		var b bytes.Buffer
		if err := template.Must(template.New("").Delims("[[", "]]").Parse(text)).Execute(&b, d); err != nil {
			return err
		}
		out[p] = b.Bytes()
		if strings.HasSuffix(p, ".go") {
			if out[p], err = format.Source(b.Bytes()); err != nil {
				return fmt.Errorf("%s: %w", p, err)
			}
		}
	}
	for _, p := range order {
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(p, out[p], 0o644); err != nil {
			return err
		}
		shown := p
		if r, err := filepath.Rel(root, p); err == nil && filepath.IsAbs(p) {
			shown = r
		}
		fmt.Println("live: wrote", shown)
	}
	if len(left) > 0 {
		fmt.Printf("live: left out of the form: %s. Add an input for each it needs.\n", strings.Join(left, ", "))
	}
	routeHint(root, d.Import, d.Package, name)
	fmt.Println("live: anyone who can open the page can change its rows: put the route in the group with your auth middleware.")
	return nil
}

// routeHint prints the route a new page needs, in an app with web routes.
func routeHint(root, imp, pkg, name string) {
	if !exists(filepath.Join(root, "routes", "web.go")) {
		return
	}
	k := kebab(name)
	fmt.Printf("live: route it in routes/web.go, importing %q and livelaravel %q:\n\n\troute.Get(\"/%s\", livelaravel.Page(&%s.%s{})).Name(%q)\n\n", imp, modPath+"/laravel", k, pkg, name, k)
}

// modelFields are the fields of models/<name> a form can edit, and the
// names of those it can't.
func modelFields(root, name string) (fields []crudField, left []string, err error) {
	dir := filepath.Join(root, "models")
	files, _ := filepath.Glob(filepath.Join(dir, "*.go"))
	var st *ast.StructType
	for _, p := range files {
		f, err := parser.ParseFile(token.NewFileSet(), p, nil, 0)
		if err != nil {
			continue
		}
		ast.Inspect(f, func(n ast.Node) bool {
			if t, ok := n.(*ast.TypeSpec); ok && t.Name.Name == name {
				st, _ = t.Type.(*ast.StructType)
			}
			return st == nil
		})
	}
	if st == nil {
		return nil, nil, fmt.Errorf("--model=%s: models has no struct %s; write the model and its migration first", name, name)
	}
	for _, f := range st.Fields.List {
		tag := reflect.StructTag("")
		if f.Tag != nil {
			s, _ := strconv.Unquote(f.Tag.Value)
			tag = reflect.StructTag(s)
		}
		typ := exprString(f.Type)
		for _, id := range f.Names {
			n := id.Name
			switch {
			case !id.IsExported(), n == "ID", n == "CreatedAt", n == "UpdatedAt", n == "DeletedAt",
				tag.Get("model") != "", tag.Get("db") == "-":
				continue
			}
			column := strings.ReplaceAll(kebab(n), "-", "_")
			if db, _, _ := strings.Cut(tag.Get("db"), ","); db != "" {
				column = db
			}
			json, _, _ := strings.Cut(tag.Get("json"), ",")
			c := crudField{Name: n, Column: column, Label: words(n), Type: typ, Value: "f." + n}
			switch {
			case json != column, strings.HasSuffix(n, "ID"):
				left = append(left, n) // hidden from the browser, or a choice of rows
				continue
			case typ == "string":
				c.Form, c.Input, c.Rules, c.Sample, c.Other = "string", "text", "rule.Required, rule.Max(255)", "First", "Second"
				c.Shown = c.Sample
			case typ == "int" || typ == "int64" || typ == "int32" || typ == "float64":
				c.Form, c.Input, c.Rules, c.Value = "*"+typ, "number", "rule.Required, rule.Min(0)", "*f."+n
				c.Sample, c.Other, c.Shown = "5", "7", "5"
			case typ == "bool":
				c.Form, c.Input, c.Sample = "bool", "checkbox", ""
			default:
				left = append(left, n)
				continue
			}
			fields = append(fields, c)
		}
	}
	if len(fields) == 0 {
		return nil, nil, errors.New("--model=" + name + ": the model has no field a form can edit")
	}
	return fields, left, nil
}

func exprString(e ast.Expr) string {
	switch e := e.(type) {
	case *ast.Ident:
		return e.Name
	case *ast.StarExpr:
		return "*" + exprString(e.X)
	case *ast.SelectorExpr:
		return exprString(e.X) + "." + e.Sel.Name
	}
	return "?"
}

const crudPageGo = `package [[.Package]]

import (
	live "github.com/liveforge/laravel-go-liveview"
	"github.com/liveforge/laravel-go-liveview/ui"
	"go.laravel.com/model"
	"go.laravel.com/pagination"
	"go.laravel.com/web"

	"[[.Module]]/models"
)

// [[.Name]] lists the [[.Nouns]], with a form to add and edit one. Watch
// loads Rows again when anyone changes a [[.Noun]] the page shows.
type [[.Name]] struct {
	live.LiveComponent
	live.Watch[models.[[.Model]]]
}

func (*[[.Name]]) Title() string { return "[[.Title]]" }

// Rows is the page of rows the address asks for.
func (*[[.Name]]) Rows(r *web.Request) (ui.Rows[models.[[.Model]]], error) {
	q := ui.QueryOf(r.URL.Query())
	rows := model.Query[models.[[.Model]]]()
	if q.Search != "" {
		rows = rows.WhereLike("[[.First.Column]]", "%"+q.Search+"%", false)
	}
	switch q.Sort {
	case [[range $i, $f := .Fields]][[if $i]], [[end]]"[[$f.Column]]"[[end]]:
	default:
		q.Sort = "[[.First.Column]]"
	}
	if q.Desc {
		rows = rows.OrderByDesc(q.Sort)
	} else {
		rows = rows.OrderBy(q.Sort)
	}
	page, err := rows.Paginate(r, pagination.Page{Number: q.Page, Size: q.PerPage})
	if err != nil {
		return ui.Rows[models.[[.Model]]]{}, err
	}
	return ui.Rows[models.[[.Model]]]{Items: page.Items(), Total: page.Total(), Query: q}, nil
}

func (*[[.Name]]) Delete(r *web.Request, id int64) *web.Response {
	if _, err := model.Destroy[models.[[.Model]]](r, id); err != nil {
		return web.Fail(err)
	}
	return web.Back().With("status", "[[.Model]] deleted.")
}
`

const crudPageHTML = `<script setup>
  import [[.Model]]Form from "./[[.FormFile]]"
  import { Button, DataTable, Dialog } from "live/ui"

  const open = ref(false)
  const [[.Ref]] = ref({ [[.Blank]] })

  function add() {
    [[.Ref]].value = { [[.Blank]] }
    open.value = true
  }
  function edit(row) {
    [[.Ref]].value = row
    open.value = true
  }
</script>

<main class="mx-auto flex max-w-4xl flex-col gap-6 p-8">
  <header class="flex items-center justify-between gap-4">
    <h1 class="text-xl font-semibold">[[.Title]]</h1>
    <Button @click="add">Add [[.Noun]]</Button>
  </header>

  <DataTable :rows="Rows" noun="[[.Noun]]" empty-title="No [[.Nouns]] yet">
[[- range .Fields]]
    <slot:column key="[[.Column]]" label="[[.Label]]" sortable[[if eq .Input "number"]] numeric[[end]] v-slot="{ row }">[[if eq .Input "checkbox"]]{{ row.[[.Name]] ? "Yes" : "No" }}[[else]]{{ row.[[.Name]] }}[[end]]</slot:column>
[[- end]]
    <slot:column label="Actions" class="w-px" v-slot="{ row }">
      <div class="flex gap-2">
        <Button variant="outline" size="sm" @click="edit(row)">Edit</Button>
        <Button variant="ghost" size="sm" @click="Delete(row.ID)" confirm="Delete {{ row.[[.First.Name]] }}?" confirm-label="Delete" confirm-tone="danger">Delete</Button>
      </div>
    </slot:column>
  </DataTable>

  <Dialog :open="open" close-on-save>
    <slot:title>{{ [[.Ref]].id ? "Edit" : "Add" }} [[.Noun]]</slot:title>
    <[[.Model]]Form v-bind="[[.Ref]]" />
    <slot:footer>
      <Button variant="outline" data-close>Cancel</Button>
      <Button type="submit" form="[[.FormID]]">Save</Button>
    </slot:footer>
  </Dialog>
</main>
`

const crudFormGo = `package [[.Package]]

import (
	live "github.com/liveforge/laravel-go-liveview"
	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/validation"
	"go.laravel.com/validation/rule"
	"go.laravel.com/web"

	"[[.Module]]/models"
)

// [[.Model]]Form adds a [[.Noun]], or changes the one with its ID.
type [[.Model]]Form struct {
	live.Component
	ID int64
[[- range .Fields]]
	[[.Name]] [[.Form]]
[[- end]]
}

func (f *[[.Model]]Form) Rules() validation.Rules {
	return validation.For(f,
[[- range .Fields]][[if .Rules]]
		rule.Field(&f.[[.Name]], [[.Rules]]),
[[- end]][[end]]
	)
}

// Save runs once the rules pass. The ID comes from the browser: check
// here, or in Authorize, who may change that row.
func (f *[[.Model]]Form) Save(r *web.Request) *web.Response {
	if err := f.store(r); err != nil {
		return web.Fail(err)
	}
	return web.Back().With("status", "[[.Model]] saved.")
}

func (f *[[.Model]]Form) store(r *web.Request) error {
	if f.ID == 0 {
		return model.Create(r, &models.[[.Model]]{[[.Create]]})
	}
	row, err := model.Find[models.[[.Model]]](r, f.ID)
	if err != nil {
		return err
	}
	return model.Update(r, &row, db.Values{[[.Values]]})
}
`

const crudFormHTML = `<script setup>
  import { [[if .HasCheckbox]]Checkbox, [[end]]Input } from "live/ui"
</script>

<form id="[[.FormID]]" @submit="Save" novalidate class="flex flex-col gap-4">
[[- range .Fields]]
[[- if eq .Input "checkbox"]]
  <Checkbox v-model="[[.Name]]" label="[[.Label]]" />
[[- else]]
  <Input v-model="[[.Name]]" label="[[.Label]]"[[if eq .Input "number"]] type="number"[[if eq .Type "float64"]] step="any"[[end]][[end]] required />
[[- end]]
[[- end]]
</form>
`

const crudTest = `package feature

import (
	"net/url"
	"testing"

	"github.com/liveforge/laravel-go-liveview/laravel/livetest"

	"[[.Module]]/tests"
)

func Test[[.Name]](t *testing.T) {
	app := tests.New(t)
	page := livetest.Visit(t, app.Client, "/[[.Kebab]]")
	other := livetest.Visit(t, app.Client, "/[[.Kebab]]") // a second tab

	page.SetRef("open", true)
	page.SubmitForm("#[[.FormID]]", url.Values{"[[.First.Column]]": {""}}).AssertInvalid("[[.First.Column]]")
	page.SubmitForm("#[[.FormID]]", url.Values{[[range .Fields]][[if .Sample]]"[[.Column]]": {"[[.Sample]]"}, [[end]][[end]]}).AssertValid()
	page.AssertSee("[[.First.Sample]]")
	other.Receive().AssertSee("[[.First.Sample]]")

	page.Call("Delete", 1).AssertSee("No [[.Nouns]] yet")
}
`

// FormFile and Ref are the form's template, for its import, and the page
// script's name for the record.
func (d crudData) FormFile() string {
	return strings.ReplaceAll(kebab(d.Model+"Form"), "-", "_")
}

func (d crudData) Ref() string { return strings.ToLower(d.Model[:1]) + d.Model[1:] }

func (d crudData) HasCheckbox() bool {
	for _, f := range d.Fields {
		if f.Input == "checkbox" {
			return true
		}
	}
	return false
}
