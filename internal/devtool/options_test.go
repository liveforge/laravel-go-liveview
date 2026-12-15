package devtool

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestOptionsIn(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "a.go"), []byte(`package a

// InputType is the kind of value an Input takes.
type InputType string

const (
	Text  InputType = "text"
	Email InputType = "email" // checked for an @ by the browser
	Date  InputType = "date"
)

func (InputType) Values() []InputType { return []InputType{Text, Email, Date} }

type Status int

const (
	Draft Status = iota + 1 // not sent yet
	Sent
	Held Status = 9
)

func (Status) Values() []Status { return []Status{Draft, Sent, Held} }

type Size string

func (Size) Values() []Size { return []Size{"sm", "md"} }

type Free string

const A, B Free = "a", "b"
`), 0o644)
	got := optionsIn(dir)
	show := func(opts []optionInfo) string {
		var b []string
		for _, o := range opts {
			b = append(b, fmt.Sprintf("%s=%s(%s)", o.Name, o.Value, o.Doc))
		}
		return strings.Join(b, " ")
	}
	for typ, want := range map[string]string{
		"InputType": "Text=text() Email=email(checked for an @ by the browser) Date=date()",
		"Status":    "Draft=1(not sent yet) Sent=2() Held=9()",
		"Size":      "=sm() =md()",
	} {
		if s := show(got[typ]); s != want {
			t.Errorf("%s: %s, want %s", typ, s, want)
		}
	}
	if _, ok := got["Free"]; ok {
		t.Error("Free has no Values method")
	}
}

func TestLSPCompletesAndChecksOptions(t *testing.T) {
	root := t.TempDir()
	write := func(name, src string) {
		p := filepath.Join(root, name)
		os.MkdirAll(filepath.Dir(p), 0o755)
		os.WriteFile(p, []byte(src), 0o644)
	}
	write("go.mod", "module app\n\ngo 1.26\n\nrequire example.com/kit v0.0.0\n\nreplace example.com/kit => ./kit\n")
	write("kit/go.mod", "module example.com/kit\n\ngo 1.26\n")
	write("kit/components/input.go", `package components

import live "github.com/liveforge/laravel-go-liveview"

// InputType is the kind of value an Input takes.
type InputType string

const (
	Text  InputType = "text"
	Email InputType = "email" // checked for an @ by the browser
	Date  InputType = "date"
)

func (InputType) Values() []InputType { return []InputType{Text, Email, Date} }

// Input is a field.
type Input struct {
	live.Component
	Type InputType `+"`default:\"text\"`"+`
	Name string
}
`)
	write("handlers/components/badge/badge.go", `package badge

import live "github.com/liveforge/laravel-go-liveview"

type Tone string

func (Tone) Values() []Tone { return []Tone{"neutral", "success", "danger"} }

// Badge is a status.
type Badge struct {
	live.Component
	Tone Tone
}
`)
	c := start(t, root)
	uri := pathURI(filepath.Join(root, "handlers", "pages", "home", "home.html"))
	text := "<main>\n<script setup>\n  import Input from \"example.com/kit/components\"\n  import Badge from \"@/handlers/components/badge\"\n</script>\n" +
		"<Input type=\"\" name=\"email\" />\n" +
		"<Input type=\"emial\" />\n" +
		"<Badge tone=\"succes\" />\n" +
		"<Input :type=\"Kind\" type2=\"x\" />\n</main>"
	var notes []map[string]any
	c.notify("textDocument/didOpen", map[string]any{"textDocument": map[string]any{"uri": uri, "languageId": "html", "version": 1, "text": text}})

	// Inside type="" of the kit's Input: its values, with their comments.
	res := string(c.call("textDocument/completion", map[string]any{"textDocument": map[string]any{"uri": uri}, "position": position{5, 13}}, &notes))
	for _, want := range []string{`"label":"text"`, `"label":"email"`, `"documentation":"checked for an @ by the browser"`, `"detail":"Text InputType (default)"`} {
		if !strings.Contains(res, want) {
			t.Errorf("completion lacks %s: %s", want, res)
		}
	}
	diags := fmt.Sprint(notes)
	for _, want := range []string{
		`"emial" isn't an InputType: it is text, email or date (did you mean email?)`,
		`"succes" isn't a Tone: it is neutral, success or danger (did you mean success?)`,
		`"" isn't an InputType`, // as the app's load refuses it
	} {
		if !strings.Contains(diags, want) {
			t.Errorf("diagnostics lack %s: %s", want, diags)
		}
	}
	if strings.Contains(diags, "Kind") {
		t.Errorf("a bound value was checked: %s", diags)
	}

	// Hover on type lists the values.
	res = string(c.call("textDocument/hover", map[string]any{"textDocument": map[string]any{"uri": uri}, "position": position{5, 9}}, nil))
	if !strings.Contains(res, "One of:") || !strings.Contains(res, "`email` — checked for an @ by the browser") {
		t.Errorf("hover: %s", res)
	}
	c.call("shutdown", nil, nil)
	c.notify("exit", nil)
}
