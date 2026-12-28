package devtool

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestGenerate(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "x.go"), []byte("package shop\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := Generate([]string{"page", "OrderList", dir}); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(filepath.Join(dir, "order_list.go"))
	if !strings.HasPrefix(string(b), "package shop\n") || !strings.Contains(string(b), "type OrderList struct") || !strings.Contains(string(b), "func (o *OrderList) Add(") {
		t.Fatalf("page:\n%s", b)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "order_list.html")); !strings.Contains(string(b), "<h1>Order list</h1>") {
		t.Fatalf("template:\n%s", b)
	}
	if err := Generate([]string{"page", "OrderList", dir}); err == nil || !strings.Contains(err.Error(), "exists; nothing written") {
		t.Fatalf("overwrite: %v", err)
	}
	comp := filepath.Join(dir, "ui")
	if err := Generate([]string{"component", "Card", comp}); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(comp, "card.go")); !strings.HasPrefix(string(b), "package ui\n") {
		t.Fatalf("component package:\n%s", b)
	}
	if err := Generate([]string{"component", "StarRating", "--island=svelte", comp}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(comp, "star-rating.svelte")); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"page", "orders"}, {"widget", "Card"}, {"component", "Card", "--island=angular"}, {"page"}} {
		if err := Generate(args); err == nil {
			t.Errorf("%v: no error", args)
		}
	}
}

func TestLayoutScaffold(t *testing.T) {
	dir := t.TempDir()
	if err := Generate([]string{"layout", "AdminLayout", dir}); err != nil {
		t.Fatal(err)
	}
	if paths := layoutFiles(dir); len(paths) != 1 || filepath.Base(paths[0]) != "admin_layout.html" {
		t.Fatalf("installer layouts: %v", paths)
	}
	comps := index(dir)
	c := comps["admin-layout"]
	if c == nil || !c.Document || len(c.Slots) != 1 || len(c.Props) != 1 || c.Props[0].Name != "title" {
		t.Fatalf("%+v", c)
	}
	typ := owner(filepath.Join(dir, "admin_layout.html"), comps, typesIndex(dir))
	if typ == nil || typ.Fields["Title"] == nil || typ.Fields["Children"] == nil {
		t.Fatalf("%+v", typ)
	}
	const setup = `<script setup>import AdminLayout from "./admin_layout"</script>`
	const body = `<AdminLayout title="Orders"><p>ok</p></AdminLayout>`
	file := filepath.Join(dir, "orders.html")
	for _, test := range []struct {
		body  string
		valid bool
	}{{body, true}, {"<div>" + body + "</div>", false}, {body + body, false}} {
		if err := os.WriteFile(file, []byte(setup+test.body), 0644); err != nil {
			t.Fatal(err)
		}
		var out strings.Builder
		err := vetTemplates(dir, false, &out)
		if (err == nil) != test.valid {
			t.Fatalf("vet %s: %v", test.body, err)
		}
		if ds := layoutDiagnostics(setup+test.body, comps); (len(ds) == 0) != test.valid {
			t.Fatalf("editor %s: %v", test.body, ds)
		}
	}
}

// A live layout's scaffold: its handler is the layout's own, as the
// editor and the engine read it.
func TestLiveLayoutScaffold(t *testing.T) {
	dir := t.TempDir()
	if err := Generate([]string{"layout", "ShopLayout", "--live", dir}); err != nil {
		t.Fatal(err)
	}
	comps := index(dir)
	if c := comps["shop-layout"]; c == nil || !c.Document {
		t.Fatalf("%+v", c)
	}
	typ := owner(filepath.Join(dir, "shop_layout.html"), comps, typesIndex(dir))
	if typ == nil || typ.Methods["ToggleMenu"] == nil || !typ.Methods["ToggleMenu"].Handler || typ.Fields["MenuOpen"] == nil || typ.Fields["Title"] == nil {
		t.Fatalf("%+v", typ)
	}
	if err := Generate([]string{"page", "Orders", "--live", dir}); err == nil {
		t.Fatal("--live on a page")
	}
}
