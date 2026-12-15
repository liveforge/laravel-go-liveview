package devtool

import "testing"

func TestFormatTemplate(t *testing.T) {
	in := "<script setup>\nimport Card from \"./card\"\n    const n = {\na: 1,\n}\n</script>\n\n\n\n<div class=\"orders\">   \n<Card\ntitle=\"x\"\n:open=\".Open\">\n{{range .Rows}}\n<p>{{.Name}}</p>\n<img src=\"a.png\">\n<input\nname=\"q\">\n{{else}}\n<p>none</p>\n{{end}}\n</Card>\n<pre>\n  keep   this\n</pre>\n<x-badge n=\"1\" />\n<style scoped>\n.a {\ncolor: red;\n}\n</style>\n</div>\n\n"
	want := "<script setup>\n  import Card from \"./card\"\n  const n = {\n    a: 1,\n  }\n</script>\n\n<div class=\"orders\">\n  <Card\n    title=\"x\"\n    :open=\".Open\">\n    {{range .Rows}}\n      <p>{{.Name}}</p>\n      <img src=\"a.png\">\n      <input\n        name=\"q\">\n    {{else}}\n      <p>none</p>\n    {{end}}\n  </Card>\n  <pre>\n  keep   this\n</pre>\n  <x-badge n=\"1\" />\n  <style scoped>\n    .a {\n      color: red;\n    }\n  </style>\n</div>\n"
	got := FormatTemplate(in)
	if got != want {
		t.Fatalf("got:\n%s\nwant:\n%s", got, want)
	}
	if again := FormatTemplate(got); again != got {
		t.Fatalf("not idempotent:\n%s", again)
	}
}

// A Go-syntax loop indents and closes as {{range}} does.
func TestFormatTemplateGoLoop(t *testing.T) {
	in := "<ul>\n{{ for _, r := range Rows }}\n<li>{{ r }}</li>\n{{ end }}\n</ul>\n"
	want := "<ul>\n  {{ for _, r := range Rows }}\n    <li>{{ r }}</li>\n  {{ end }}\n</ul>\n"
	if got := FormatTemplate(in); got != want {
		t.Fatalf("got:\n%s\nwant:\n%s", got, want)
	}
}
