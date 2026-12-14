package live

import (
	"context"
	"reflect"
	"slices"
	"strings"
	"testing"
)

type LineItem struct {
	Name string `json:"name"`
	Qty  int    `json:"qty"`
}

type OrderForm struct {
	Customer string     `json:"customer"`
	Items    []LineItem `json:"items"`
}

type orderPage struct {
	Form  OrderForm `live:"client"`
	Saved []LineItem
	Notes []string
}

func (p *orderPage) Template() string { return "order" }

func (p *orderPage) AddItem(ctx context.Context) error {
	p.Form.Items = append(p.Form.Items, LineItem{})
	return nil
}

func (p *orderPage) RemoveItem(ctx context.Context, i int) error {
	p.Form.Items = slices.Delete(p.Form.Items, i, i+1)
	return nil
}

func (p *orderPage) Save(ctx context.Context, f OrderForm) error {
	p.Saved = f.Items
	return nil
}

func TestPathSegments(t *testing.T) {
	for in, want := range map[string][]string{
		"items[0].name":   {"items", "0", "name"},
		"items.0.name":    {"items", "0", "name"},
		"items[0][name]":  {"items", "0", "name"},
		"name":            {"name"},
		"a.b[12].c[3][d]": {"a", "b", "12", "c", "3", "d"},
	} {
		if got := pathSegments(in); !reflect.DeepEqual(got, want) {
			t.Errorf("%s: %v", in, got)
		}
	}
}

func TestBindNestedForm(t *testing.T) {
	v, bad := bindStruct(reflect.TypeFor[OrderForm](), map[string]any{
		"customer":       "ann",
		"items[1].name":  "cups",
		"items[0].name":  "pens",
		"items[0].qty":   "3",
		"items.1.qty":    "x",
		"items[2][name]": "ink",
	}, true)
	f := v.Interface().(OrderForm)
	if f.Customer != "ann" || len(f.Items) != 3 || f.Items[0] != (LineItem{"pens", 3}) || f.Items[1].Name != "cups" || f.Items[2].Name != "ink" {
		t.Fatalf("bound: %+v", f)
	}
	if len(bad) != 1 || bad["items.1.qty"] == nil {
		t.Fatalf("a bad row value is reported by its path: %v", bad)
	}
	// A JSON array, as an island's call sends, binds too.
	v, _ = bindStruct(reflect.TypeFor[OrderForm](), map[string]any{"items": []any{map[string]any{"name": "a", "qty": 2.0}}}, false)
	if f := v.Interface().(OrderForm); len(f.Items) != 1 || f.Items[0] != (LineItem{"a", 2}) {
		t.Fatalf("from JSON: %+v", f)
	}
}

func TestBindPath(t *testing.T) {
	e, err := engineWith(t, map[string]string{"order.html": `{{range $i, $it := .Form.Items}}<input bind:value="Form.Items[$i].Name"><input type="number" bind:value.lazy="Form.Items[$i].Qty"><button @click="RemoveItem($i)">x</button>{{end}}<button @click="AddItem">+</button>`})
	if err != nil {
		t.Fatal(err)
	}
	e.Page(Proto(&orderPage{}))
	page := &orderPage{Form: OrderForm{Items: []LineItem{{"pens", 3}, {"cups", 1}}}}
	s, _ := newSession(e, page)
	html, err := s.renderRoot(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		`<input lv-bind="Form.Items[0].Name" lv-bind-value="pens" value="pens">`,
		`<input type="number" lv-bind="Form.Items[1].Qty" lv-bind-value="1" lv-bind-mods="lazy" value="1">`,
	} {
		if !strings.Contains(html, want) {
			t.Fatalf("missing %s in\n%s", want, html)
		}
	}
	s.Render()
	ctx := context.Background()
	if p := s.Event(ctx, SetEvent, map[string]any{"field": "Form.Items[1].Qty", "value": "7"}); p.Error != "" || page.Form.Items[1].Qty != 7 {
		t.Fatalf("set a row's field: %+v %+v", p, page.Form)
	}
	if p := s.Event(ctx, SetEvent, map[string]any{"field": "Form.Items[5].Qty", "value": "7"}); !strings.Contains(p.Error, "no row 5") {
		t.Fatalf("an index past the end: %+v", p)
	}
	if p := s.Event(ctx, SetEvent, map[string]any{"field": "Saved[0].Qty", "value": "7"}); !strings.Contains(p.Error, "not writable") {
		t.Fatalf("a path outside a client field: %+v", p)
	}
	s.Event(ctx, "AddItem", nil)
	s.Event(ctx, "RemoveItem", map[string]any{"$args": []any{0.0}})
	if len(page.Form.Items) != 2 || page.Form.Items[0].Name != "cups" {
		t.Fatalf("rows: %+v", page.Form.Items)
	}
}

func TestBindPathErrors(t *testing.T) {
	cases := map[string]string{
		`<input bind:value="Form.Itms[0].Name">`:  `live.OrderForm has no field Itms (did you mean Items?)`,
		`<input bind:value="Saved[0].Name">`:      "Saved is not writable from the browser",
		`<input bind:value="Form.Customer[0]">`:   `is a string, not a slice to index`,
		`<input bind:value="Form.Items[i].Name">`: `index "i": use a $variable or a whole number`,
	}
	for src, want := range cases {
		e, err := engineWith(t, map[string]string{"order.html": src})
		if err != nil {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("%s:\n  got  %v\n  want %s", src, err, want)
			}
			continue
		}
		func() {
			defer func() {
				r := recover()
				if r == nil || !strings.Contains(r.(error).Error(), want) {
					t.Errorf("%s:\n  got  %v\n  want %s", src, r, want)
				}
			}()
			e.Page(Proto(&orderPage{}))
		}()
	}
}
