package devtool

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const productModel = `package models

import "time"

type Product struct {
	ID         int64     ` + "`json:\"id\"`" + `
	Name       string    ` + "`json:\"name\"`" + `
	Price      int64     ` + "`json:\"price\"`" + `
	Weight     float64   ` + "`json:\"weight\"`" + `
	Active     bool      ` + "`json:\"active\"`" + `
	CategoryID int64     ` + "`json:\"category_id\"`" + `
	SoldAt     time.Time ` + "`json:\"sold_at\"`" + `
	Secret     string    ` + "`json:\"-\"`" + `
	CreatedAt  time.Time ` + "`json:\"created_at\"`" + `
}
`

func TestGenerateAModelsPage(t *testing.T) {
	root, write, read := newApp(t)
	write("models/product.go", productModel)
	write("tests/tests.go", "package tests\n")
	write("routes/web.go", "package routes\n")
	t.Chdir(root)
	if err := Generate([]string{"page", "Products", "handlers/pages/products", "--model=Product"}); err != nil {
		t.Fatal(err)
	}
	page, tpl := read("handlers/pages/products/products.go"), read("handlers/pages/products/products.html")
	form, formTpl, test := read("handlers/pages/products/product_form.go"), read("handlers/pages/products/product_form.html"), read("tests/feature/products_test.go")
	for in, wants := range map[string][]string{
		page:    {"package products", `live.Watch[models.Product]`, `case "name", "price", "weight", "active":`},
		tpl:     {`ref({ name: "", price: null, weight: null, active: false })`, `<slot:column key="price" label="Price" sortable numeric`, `confirm="Delete {{ row.Name }}?"`, `form="product"`},
		form:    {"Price  *int64", "Weight *float64", "Active bool", `"weight": *f.Weight`, "rule.Field(&f.Name, rule.Required, rule.Max(255))"},
		formTpl: {"import { Checkbox, Input }", `<Checkbox v-model="Active" label="Active" />`, `type="number" step="any"`},
		test:    {`"name": {"First"}, "price": {"5"}, "weight": {"5"}`, `"app/tests"`},
	} {
		for _, want := range wants {
			if !strings.Contains(in, want) {
				t.Errorf("no %q in:\n%s", want, in)
			}
		}
	}
	for _, not := range []string{"CategoryID", "SoldAt", "Secret", "CreatedAt"} {
		if strings.Contains(form, not) {
			t.Errorf("the form has %s", not)
		}
	}
	if err := Generate([]string{"page", "Products", "handlers/pages/products", "--model=Product"}); err == nil || !strings.Contains(err.Error(), "exists; nothing written") {
		t.Errorf("wrote over a page: %v", err)
	}
	if err := Generate([]string{"page", "Things", "handlers/pages/things", "--model=Thing"}); err == nil || !strings.Contains(err.Error(), "no struct Thing") {
		t.Errorf("a model that isn't there: %v", err)
	}
}

func TestInstallAddsTheKitsStyles(t *testing.T) {
	root, write, read := newApp(t)
	s := &setup{root: root, module: "app", version: "v0.18.11", e: newEdits(root, false), w: &strings.Builder{}}
	if err := s.styles(); err != nil {
		t.Fatal(err)
	}
	want := "@import 'tailwindcss';\n@import 'laravel-go-liveview/ui/css/theme.css';\n@import 'laravel-go-liveview/ui/css';\n"
	if got := read("resources/css/app.css"); got != want {
		t.Errorf("%s", got)
	}
	s.styles()
	if got := read("resources/css/app.css"); got != want {
		t.Errorf("added twice: %s", got)
	}
	write("resources/css/app.css", "@import \"tailwindcss\";\n@theme inline { --color-primary: red; }\n")
	(&setup{root: root, e: newEdits(root, false), w: &strings.Builder{}}).styles()
	if got := read("resources/css/app.css"); strings.Contains(got, "theme.css") || !strings.Contains(got, "ui/css';") {
		t.Errorf("an app with its own colours: %s", got)
	}
}

func TestVetFindsRulesThatPanic(t *testing.T) {
	root := vetApp(t, "<p>x</p>")
	os.WriteFile(filepath.Join(root, "site", "form.go"), []byte(`package site

type Form struct {
	Name string
	Code string `+"`json:\"code\"`"+`
	Kind string
}

func (f *Form) Rules() validation.Rules {
	return validation.For(f,
		rule.Field(&f.Name, rule.Required, model.Unique[models.Order]().Ignore(1)),
		rule.Field(&f.Code, model.Unique[models.Order]()),
		rule.Field(&f.Kind, model.Unique[models.Order]("kind")))
}
`), 0o644)
	found := vetRules(root, root)
	if len(found) != 1 || found[0].Line != 11 || !strings.Contains(found[0].Message, `write model.Unique[models.Order]("name")`) {
		t.Errorf("%+v", found)
	}
}

func TestConfirmInTheEditor(t *testing.T) {
	const text = `<button @click="Delete(1)" confirm="Sure?" >x</button><p confirm="x" >y</p><Card @click="Delete(1)" >`
	labels := func(items []map[string]any) (out []string) {
		for _, i := range items {
			out = append(out, i["label"].(string))
		}
		return out
	}
	if got := labels(plainConfirmItems(text, strings.Index(text, ` >x`)+1)); strings.Join(got, " ") != "confirm-label confirm-tone" {
		t.Errorf("after confirm: %v", got)
	}
	if got := plainConfirmItems(text, strings.Index(text, ` >y`)+1); got != nil {
		t.Errorf("on a tag that does nothing: %v", got)
	}
	if doc, _, _ := confirmAt(text, strings.Index(text, "confirm")+2); !strings.Contains(doc, "Asks this question") {
		t.Errorf("hover: %q", doc)
	}
	tags := scanTags(text)
	if got := labels(confirmItems(tags[0])); strings.Join(got, " ") != "confirm" {
		t.Errorf("on a component: %v", got)
	}
}
