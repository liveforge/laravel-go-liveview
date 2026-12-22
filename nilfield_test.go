package live

import (
	"errors"
	"strings"
	"testing"
	"text/template"
)

type nilRecord struct {
	ID    int64
	Name  string
	Owner *nilRecord
}

type recordLevel int

type TextProp struct {
	Component
	Value string
	Kind  textKind
}

type textKind string

func (textKind) Values() []textKind { return []textKind{"1", "2"} }

var _ = Register[TextProp]()

type recordPage struct {
	Obj       *nilRecord
	Applicant struct{ Address *nilRecord }
	Rows      []*nilRecord
	Level     int
	ID        int64
	Size      uint8
	Rank      recordLevel
	Score     float32
	On        bool
	List      []int
}

func (*recordPage) Template() string { return "record" }

func recordFiles(page string) map[string]string {
	if strings.Contains(page, "<TextProp") {
		page = `<script setup>import TextProp from "./components/text_prop"</script>` + page
	}
	return map[string]string{"record.html": page, "components/text_prop.html": `<b>{{ Value }}|{{ Kind }}</b>`}
}

// A number or a bool passes to a string prop as its text.
func TestNumberToStringProp(t *testing.T) {
	p := &recordPage{Level: -3, ID: 12345678901, Size: 7, Rank: 2, Score: 1.5, On: true, List: []int{1}}
	for page, want := range map[string]string{
		`<TextProp :value="Level" />`:       `<b>-3|</b>`,
		`<TextProp value="{{ Level }}" />`:  `<b>-3|</b>`,
		`<TextProp value="n{{ Level }}" />`: `<b>n-3|</b>`,
		`<TextProp :value="ID" />`:          `<b>12345678901|</b>`,
		`<TextProp :value="Size" />`:        `<b>7|</b>`,
		`<TextProp :value="Rank" />`:        `<b>2|</b>`,
		`<TextProp :value="Score" />`:       `<b>1.5|</b>`,
		`<TextProp :value="On" />`:          `<b>true|</b>`,
		`<TextProp :kind="Rank" />`:         `<b>|2</b>`,
	} {
		if got := renderPage(t, recordFiles(page), p); !strings.Contains(got, want) {
			t.Errorf("%s: got %s, want %s", page, got, want)
		}
	}
	for page, want := range map[string]string{
		`<TextProp :value="List" />`: `a []int doesn't fit TextProp.Value, a string`,
		`<TextProp :kind="Size" />`:  `<TextProp kind>`, // still one of its Values
	} {
		if err := recordError(t, page, p); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: got %v, want %s", page, err, want)
		}
	}
}

// A field read of a nil pointer says what is nil and how to check it.
func TestNilFieldError(t *testing.T) {
	const typ = "*live.nilRecord"
	for page, want := range map[string]string{
		"\n{{ Obj.ID }}":                                      `live: record.html:2: Obj.ID: Obj is nil (a ` + typ + `). Check it first, as {{ Obj != nil ? Obj.ID : "" }}, or draw this under :if="Obj != nil"`,
		`{{ .Obj.Name }}`:                                     `Obj.Name: Obj is nil`,
		`<i :title="Obj.Name"></i>`:                           `Obj.Name: Obj is nil`,
		`{{ Obj.ID ? "Edit" : "Add" }}`:                       `Obj.ID: Obj is nil`,
		`<TextProp :value="Obj.Name" />`:                      `Obj.Name: Obj is nil`,
		`<i :for="_, r := range Rows">{{ r.Owner.Name }}</i>`: `r.Owner.Name: r.Owner is nil`,
		`{{ Applicant.Address.Owner.Name }}`:                  `Applicant.Address.Owner: Applicant.Address is nil`,
		// No plain chain to name.
		`{{ Rows[0].Owner.Name }}`: `Name is read of a nil ` + typ + `. Check that first`,
	} {
		err := recordError(t, page, &recordPage{Rows: []*nilRecord{{}}})
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s:\n got %v\nwant %s", page, err, want)
			continue
		}
		var ee template.ExecError
		if !errors.As(err, &ee) {
			t.Errorf("%s: the template's error is lost: %#v", page, err)
		}
	}
	// What it says to write works.
	for page, want := range map[string]string{
		`<p>{{ Obj != nil ? Obj.Name : "" }}</p>`:       `<p></p>`,
		`<p><i :if="Obj != nil">{{ Obj.Name }}</i></p>`: `<p></p>`,
	} {
		if got := renderPage(t, recordFiles(page), &recordPage{}); !strings.Contains(got, want) {
			t.Errorf("%s: got %s", page, got)
		}
	}
}

func recordError(t *testing.T, page string, p *recordPage) error {
	t.Helper()
	e, err := engineWith(t, recordFiles(page))
	if err != nil {
		t.Fatalf("%s: %v", page, err)
	}
	_, err = e.render(p)
	return err
}
