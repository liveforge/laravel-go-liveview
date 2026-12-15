package tmplcheck

import "testing"

func TestPaddedStrings(t *testing.T) {
	for _, c := range []struct {
		src  string
		want []string
	}{
		{`{{if eq .Layout " grid"}}`, []string{" grid"}},
		{`{{else if eq .Layout "columns" }}`, nil},
		{`{{if and (eq $.Layout " grid") .Wide}}`, []string{" grid"}},
		{`{{ Tone == " destructive" ? " form-button-danger" : "" }}`, []string{" destructive"}},
		{`{{ " x " != Mode }}`, []string{" x "}},
		{`{{or .Type " text"}}`, []string{" text"}},
		{`{{ or(Type, "text ") }}`, []string{"text "}},
		{`{{ Ok ? " active" : "" }}`, nil},
		{`{{printf "%s " .X}}`, nil},
		{`{{if eq .Sep " "}}`, nil},
		{`{{ .A }} " grid" {{ .B }}`, nil},
		{"{{ Tone == \" destructive\"\n ? \"a\" : \"\" }}", []string{" destructive"}},
	} {
		got := PaddedStrings(c.src)
		var vals []string
		for _, p := range got {
			vals = append(vals, p.Text)
			if c.src[p.At] != '"' || c.src[p.To-1] != '"' {
				t.Errorf("%s: offsets %d..%d aren't the literal", c.src, p.At, p.To)
			}
		}
		if len(vals) != len(c.want) {
			t.Errorf("%s: got %q, want %q", c.src, vals, c.want)
			continue
		}
		for i := range vals {
			if vals[i] != c.want[i] {
				t.Errorf("%s: got %q, want %q", c.src, vals, c.want)
			}
		}
	}
}
