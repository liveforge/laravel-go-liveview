package live

import (
	"reflect"
	"strings"
	"testing"
	"testing/fstest"
)

type fieldType string

const (
	textField  fieldType = "text"
	emailField fieldType = "email"
	dateField  fieldType = "date"
)

func (fieldType) Values() []fieldType { return []fieldType{textField, emailField, dateField} }

type level int

func (level) Values() []level { return []level{1, 2, 3} }

type Field2 struct {
	Component
	Type  fieldType `default:"text"`
	Level level     `default:"1"`
}

var _ = Register[Field2]()

const field2Tpl = `<input type="{{.Type}}" data-level="{{.Level}}">`

func optionPage(t *testing.T, page string) (*Engine, error) {
	t.Helper()
	return New(Config{Templates: fstest.MapFS{
		"components/field2.html": {Data: []byte(field2Tpl)},
		"page.html":              {Data: []byte(`<script setup>import Field2 from "./components/field2"</script>` + page)},
	}})
}

type optionsPage struct{ Kind string }

func (optionsPage) Template() string { return "page" }

func TestOptionSetsTakeTheirValues(t *testing.T) {
	e, err := optionPage(t, `<Field2 type="email" level="3" /><Field2 />`)
	if err != nil {
		t.Fatal(err)
	}
	html, err := e.render(&optionsPage{})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`<input type="email" data-level="3">`, `<input type="text" data-level="1">`} {
		if !strings.Contains(html, want) {
			t.Errorf("missing %s in %s", want, html)
		}
	}
}

func TestAValueTheSetDoesntListFailsAtLoad(t *testing.T) {
	for page, want := range map[string]string{
		`<Field2 type="emial" />`: `page.html:1: <Field2 type="emial">: "emial" isn't a fieldType: it is text, email or date (did you mean email?)`,
		`<Field2 level="7" />`:    `"7" isn't a level: it is 1, 2 or 3`,
	} {
		_, err := optionPage(t, page)
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: got %v, want %s", page, err, want)
		}
	}
}

func TestABoundValueIsCheckedAsItRenders(t *testing.T) {
	e, err := optionPage(t, `<Field2 :type=".Kind" />`)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.render(&optionsPage{Kind: "date"}); err != nil {
		t.Fatal(err)
	}
	_, err = e.render(&optionsPage{Kind: "week"})
	if err == nil || !strings.Contains(err.Error(), `<Field2 type>: "week" isn't a fieldType: it is text, email or date`) {
		t.Errorf("got %v", err)
	}
}

type badDefault struct {
	Component
	Type fieldType `default:"txt"`
}

func TestADefaultTheSetDoesntListFails(t *testing.T) {
	_, err := describe(reflect.TypeFor[badDefault]())
	if err == nil || !strings.Contains(err.Error(), `default "txt": "txt" isn't a fieldType: it is text, email or date (did you mean text?)`) {
		t.Errorf("got %v", err)
	}
}

func TestATypeWithoutValuesIsFreeText(t *testing.T) {
	if optionsOf(reflect.TypeFor[string]()) != nil || optionsOf(reflect.TypeFor[optionsPage]()) != nil {
		t.Error("not option sets")
	}
	if got := optionNames(reflect.TypeFor[fieldType]()); strings.Join(got, ",") != "text,email,date" {
		t.Errorf("names %v", got)
	}
}
