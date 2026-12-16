package live

import (
	"strings"
	"testing"
)

type helperTone string

const (
	helperToneSuccess helperTone = "success"
)

var _ = Helpers("example.com/shop/format", map[string]any{
	"Commas":       func(n int) string { return strings.Repeat("1,", n/1000) + "000" },
	"Plural":       func(n int, noun string) string { return noun + "s" },
	"Upper":        func(s string) (string, error) { return strings.ToUpper(s), nil },
	"MaxRows":      50,
	"Tone.Success": helperToneSuccess,
})

type helperPage struct {
	Component
	Total int
	Name  string
}

func TestTemplatesImportGoHelpers(t *testing.T) {
	cases := map[string]string{
		`<script setup>import { Commas, Plural, MaxRows, Tone } from "example.com/shop/format"</script>
<p>{{ Commas(Total) }} {{ Plural(2, "order") }} {{ MaxRows }} {{ Tone.Success }}</p>`: `<p>1,000 orders 50 success</p>`,
		`<script setup>import format from "example.com/shop/format"</script>
<p>{{ format.Upper(Name) }} {{ format.Tone.Success }} {{ if Total > format.MaxRows }}big{{ end }}</p>`: `<p>ANN success big</p>`,
		`<script setup>import { Upper } from "./format"</script><p>{{ Upper("x") }}</p>`: `<p>X</p>`,
		`<script setup>import { Upper, Tone } from "./format"</script><p title="{{ Upper(Name) }}" class="b-{{ Tone.Success }}">x</p>`: `<p title="ANN" class="b-success">x</p>`,
	}
	for src, want := range cases {
		got := renderPage(t, map[string]string{"helper_page.html": src}, &helperPage{Total: 1000, Name: "ann"})
		if !strings.Contains(got, want) {
			t.Errorf("%s\n got %s\nwant %s", src, got, want)
		}
	}
}

func TestGoHelperImportErrors(t *testing.T) {
	cases := map[string]string{
		`<script setup>import { Comas } from "example.com/shop/format"</script><p>{{ Comas(1) }}</p>`:      `that package's helpers are Commas, MaxRows, Plural, Tone, Upper`,
		`<script setup>import { Commas } from "example.com/shop/format"</script><p>{{ Commas(1, 2) }}</p>`: `Commas takes 1 arguments, given 2`,
		`<script setup>import { MaxRows } from "example.com/shop/format"</script><p>{{ MaxRows() }}</p>`:   `MaxRows is a value, not a function`,
		`<script setup>import { Commas } from "example.com/shop/format"</script><p>{{ Commas }}</p>`:       `Commas is a function: call it`,
		`<script setup>import { Commas } from "example.com/shop/format"</script><p>x</p>`:                  `import Commas from "example.com/shop/format" is unused`,
		`<script setup>import { X } from "example.com/shop/nothing"</script><p>x</p>`:                      `that package has no components or helpers the app registered`,
		`<script setup>import nothing from "example.com/shop/nothing"</script><p>x</p>`:                    `that package has no components or helpers the app registered`,
		`<script setup>import format from "example.com/shop/format"</script><p>x</p>`:                      `import format from "example.com/shop/format" is unused`,
	}
	for src, want := range cases {
		_, err := engineWith(t, map[string]string{"helper_page.html": src})
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s\n got %v\nwant %s", src, err, want)
		}
	}
}

func TestNamespaceImportsComponents(t *testing.T) {
	files := map[string]string{
		"shop.html": `<script setup>import ui from "./components"</script><ui.Card title="a"><ui.Button variant="x">b</ui.Button></ui.Card>`,
	}
	for k, v := range shopComponents {
		files[k] = v
	}
	if got := renderPage(t, files, &shop{}); !strings.Contains(got, `<section class="card"><h2>a</h2><button class="btn btn-x" type="button">b</button></section>`) {
		t.Errorf("<ui.Card>: %s", got)
	}
	files["shop.html"] = `<script setup>import ui from "./components"</script><ui.Crad title="a" />`
	if _, err := engineWith(t, files); err == nil || !strings.Contains(err.Error(), `<ui.Crad>: "./components" has no component Crad; its components are Button, Card`) {
		t.Errorf("unknown <ui.X>: %v", err)
	}
}
