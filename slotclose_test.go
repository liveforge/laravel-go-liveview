package live

import (
	"context"
	"strings"
	"testing"
)

// A slot tag closes itself when it has nothing inside: <slot:name />.
func TestSelfClosingSlot(t *testing.T) {
	src := `<Card title="a">x<slot:footer /></Card><Card title="b">y<x-slot:footer/></Card>`
	files := map[string]string{"shop.html": shopImports(src) + src}
	for k, v := range shopComponents {
		files[k] = v
	}
	got := renderPage(t, files, &shop{})
	if strings.Count(got, `<section class="card">`) != 2 || strings.Contains(got, "<footer>") {
		t.Fatal(got)
	}
}

// A row slot that needs only its attributes closes itself too.
func TestSelfClosingValueSlot(t *testing.T) {
	e, err := engineWith(t, map[string]string{
		"components/table.html": tableFiles["components/table.html"],
		"ledger.html":           `<script setup>import Table from "./components/table"</script><Table :rows=".Orders"><slot:col label="Empty" /><slot:col label="ID" as="$o">#{{$o.ID}}</slot:col></Table>`,
	})
	if err != nil {
		t.Fatal(err)
	}
	s, _ := newSession(e, &ledger{Orders: []Order{{1, "5"}}})
	html, err := s.renderRoot(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if want := `<tr><th>Empty</th><th>ID</th></tr><tr><td></td><td>#1</td></tr>`; !strings.Contains(html, want) {
		t.Fatalf("want %s in %s", want, html)
	}
}
