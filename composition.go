package live

import (
	"fmt"
	"html"
	"reflect"
	"strings"
)

// A document selection belongs to one page in one template set. Never
// modify the global registration when two pages import the same layout.
type documentSelection struct {
	layout *componentType
	title  *string
}

// pageTitle is the document's title: the layout tag's own, else title,
// the page's as its render captured it.
func (d documentSelection) pageTitle(title string) string {
	if d.title != nil {
		return *d.title
	}
	return title
}

// Peel off only a document at the root. The compiler rejects any other
// document calls, including ones inside the extracted page content.
func unwrapDocument(file, src string, comps map[string]*componentFile) (string, documentSelection, error) {
	var d documentSelection
	start := len(src) - len(strings.TrimLeft(src, " \t\n\r"))
	if !strings.HasPrefix(src[start:], "<x-") {
		return src, d, nil
	}
	tag, err := readTag(src, start)
	if err != nil {
		return src, d, nil
	}
	cf := comps[strings.TrimPrefix(tag.name, "x-")]
	if cf == nil || !cf.document {
		return src, d, nil
	}
	d.layout = cf.ct
	close, after, err := findClose(src, tag.end, tag.name)
	if tag.selfClosing || err != nil || strings.TrimSpace(src[after:]) != "" {
		return "", d, fmt.Errorf("live: %s:%d: document layout <%s> must be the only page root with children", file, line(src, start), cf.ct.typ.Name())
	}
	for _, a := range tag.attrs {
		if a.name != "title" || !a.hasValue || d.title != nil || strings.Contains(a.value, "{{") {
			return "", d, fmt.Errorf("live: %s:%d: <%s> accepts one literal title prop", file, line(src, start), cf.ct.typ.Name())
		}
		title := html.UnescapeString(a.value)
		d.title = &title
	}
	return strings.Repeat("\n", strings.Count(src[:tag.end], "\n")) + src[tag.end:close], d, nil
}

func documentFields(ct *componentType) (map[string]bool, error) {
	implicit := map[string]bool{}
	for name, want := range map[string]reflect.Type{"Title": reflect.TypeFor[string](), "Children": reflect.TypeFor[Node]()} {
		f, ok := ct.typ.FieldByName(name)
		if !ok {
			implicit[name] = true
			continue
		}
		if f.Type != want {
			return nil, fmt.Errorf("live: document layout %s.%s must have type %s", ct.typ.Name(), name, want)
		}
	}
	return implicit, nil
}

func documentValue(root, dot any, name string) (any, error) {
	if reflect.ValueOf(root) != reflect.ValueOf(dot) {
		return fieldOf(reflect.ValueOf(dot), name)
	}
	f, err := frameOf(root)
	if err != nil {
		return nil, err
	}
	if name == "Children" {
		return f.r.document.Content, nil
	}
	return f.r.document.Title, nil
}
