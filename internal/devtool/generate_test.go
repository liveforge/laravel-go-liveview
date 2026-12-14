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
