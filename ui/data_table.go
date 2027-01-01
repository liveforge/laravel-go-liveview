package ui

import (
	"context"
	"fmt"
	"html/template"
	"net/url"
	"reflect"
	"strconv"
	"strings"

	live "github.com/liveforge/laravel-go-liveview"

	"github.com/liveforge/laravel-go-liveview/ui/internal/icon"
)

// Column is a column of a DataTable. A sortable one asks to sort by Key;
// Numeric aligns it and its cells to the right. Columns come from Go
// (:columns) or are written in the template, one <slot:column> each,
// whose content draws the column's cell, taking what it needs of the
// Cell with v-slot:
//
//	<DataTable :rows="Orders" :query="Query" :total="Total" @query="Load">
//	  <slot:column key="no" label="#" v-slot="{ index }">{{ Query.Offset() + index + 1 }}</slot:column>
//	  <slot:column key="customer" label="Customer" sortable v-slot="{ row }">{{ row.Customer }}</slot:column>
//	  <slot:column key="total" label="Total" sortable numeric v-slot="{ row: o }">{{ o.Amount() }}</slot:column>
//	</DataTable>
//
// A column written without content shows the row's field named by Key.
type Column struct {
	Key      string          `json:"key"`
	Label    string          `json:"label"`
	Sortable bool            `json:"sortable,omitempty"`
	Numeric  bool            `json:"numeric,omitempty"`
	Class    string          `json:"class,omitempty"`
	Cell     live.Slot[Cell] `json:"-"`
}

// Cell is what a column's slot passes its content: the row of :rows it
// draws, its index on the page, and whether it is the page's last.
type Cell struct {
	Row   any  `live:"row"`
	Index int  `live:"index"`
	Last  bool `live:"last"`
}

// TableQuery is what a DataTable asks its owner to load: the search, the
// sort and the page. Load exactly that page, with Limit and Offset, and
// count the total: a DataTable never holds a whole table.
type TableQuery struct {
	Search  string `json:"search"`
	Sort    string `json:"sort"`
	Desc    bool   `json:"desc"`
	Page    int    `json:"page"`
	PerPage int    `json:"perPage"`
}

// FirstQuery is a table's query before the user asks for anything.
var FirstQuery = TableQuery{Page: 1, PerPage: 10}

// Limit and Offset are the query's page as SQL counts it.
func (q TableQuery) Limit() int  { return q.norm().PerPage }
func (q TableQuery) Offset() int { n := q.norm(); return (n.Page - 1) * n.PerPage }

func (q TableQuery) norm() TableQuery {
	if q.Page < 1 {
		q.Page = 1
	}
	if q.PerPage < 1 || q.PerPage > 100 {
		q.PerPage = FirstQuery.PerPage
	}
	return q
}

// QueryOf reads a TableQuery from a page's URL query (q, sort, dir, page,
// per_page), so a table's state survives a reload and can be linked.
func QueryOf(v url.Values) TableQuery {
	q := TableQuery{Search: v.Get("q"), Sort: v.Get("sort"), Desc: v.Get("dir") == "desc"}
	q.Page, _ = strconv.Atoi(v.Get("page"))
	q.PerPage, _ = strconv.Atoi(v.Get("per_page"))
	return q.norm()
}

// Values is the query as URL parameters, for live.PushPatch; the first
// page's defaults are left out.
func (q TableQuery) Values() url.Values {
	q = q.norm()
	v := url.Values{}
	set := func(k, s string) {
		if s != "" {
			v.Set(k, s)
		}
	}
	set("q", q.Search)
	set("sort", q.Sort)
	if q.Sort != "" && q.Desc {
		v.Set("dir", "desc")
	}
	if q.Page > 1 {
		v.Set("page", strconv.Itoa(q.Page))
	}
	if q.PerPage != FirstQuery.PerPage {
		v.Set("per_page", strconv.Itoa(q.PerPage))
	}
	return v
}

// Rows is one page of a table: its rows, how many there are in all, and
// the query they answer. A page loads it from the request, and a
// DataTable given it as :rows needs no :query, :total or @query: it
// moves the page's address itself, and the page loads again.
//
//	func (p *Orders) Orders(r *web.Request) (ui.Rows[Order], error) {
//		q := ui.QueryOf(r.URL.Query())
//		orders, total, err := p.load(r, q)
//		return ui.Rows[Order]{Items: orders, Total: total, Query: q}, err
//	}
//
//	<DataTable :rows="Orders" noun="order">…</DataTable>
type Rows[T any] struct {
	Items []T
	Total int
	Query TableQuery
}

func (r Rows[T]) tableRows() (any, int, TableQuery) { return r.Items, r.Total, r.Query }

type tableRows interface {
	tableRows() (any, int, TableQuery)
}

// DataTable is the frame of a table searched, sorted and paged on the
// server: a search box, headers that sort, the pager, rows per page and
// the empty state. Its owner draws the rows, one <tr> each, in the default
// slot, and loads them when the table emits "query" with a TableQuery:
//
//	<DataTable :columns="Columns" :query="Query" :total="Total" @query="Load">
//	  {{ for _, p := range Rows }}<tr><td>{{ p.Name }}</td>…</tr>{{ end }}
//	</DataTable>
//
// <slot:toolbar> holds buttons beside the title; <slot:header>,
// <slot:empty> and <slot:footer> replace the title, the empty state and
// the "Showing a–b of N" line.
type DataTable struct {
	live.LiveComponent
	live.Pure
	Columns []Column
	// Rows is a slice the table draws itself, a row each, with its
	// columns' cells. Without it the owner draws the rows as children.
	// Rows[T] brings its total and query, and the table then moves the
	// address itself.
	Rows        any
	Query       TableQuery
	Total       int
	Title       string
	Description string
	Searchable  bool   `default:"true"`
	Placeholder string `default:"Search…"`
	// Noun names the rows in the summary ("order", "orders" by itself).
	Noun       string `default:"row"`
	EmptyTitle string `default:"Nothing here yet"`
	EmptyText  string
	Sizes      []int
	Resizable  bool `default:"true"`
	Flush      bool // no outer border, for a table inside a Card
	URL        *url.URL
	Children   live.Node
	Toolbar    live.Node
	Header     live.Node
	Empty      live.Node
	Footer     live.Node
}

// Mount takes the total and the query of Rows, on each new page of them.
func (t *DataTable) Mount() {
	if r, ok := t.Rows.(tableRows); ok {
		_, t.Total, t.Query = r.tableRows()
	}
}

// ask asks for the rows of q: at the page's address for Rows, else of
// the owner.
func (t *DataTable) ask(ctx context.Context, q TableQuery) error {
	if _, ok := t.Rows.(tableRows); !ok {
		return live.Emit(ctx, "query", q)
	}
	v := url.Values{}
	if t.URL != nil {
		v = t.URL.Query()
	}
	for _, k := range []string{"q", "sort", "dir", "page", "per_page"} {
		v.Del(k)
	}
	for k, vs := range q.Values() {
		v[k] = vs
	}
	live.PushPatch(ctx, "?"+v.Encode())
	return nil
}

func (t *DataTable) list() any {
	if r, ok := t.Rows.(tableRows); ok {
		items, _, _ := r.tableRows()
		return items
	}
	return t.Rows
}

func (t *DataTable) Search(ctx context.Context, f struct{ Q string }) error {
	q := t.Query.norm()
	q.Search, q.Page = f.Q, 1
	return t.ask(ctx, q)
}

// SortBy sorts by the column: ascending, then descending, then not at all.
func (t *DataTable) SortBy(ctx context.Context, key string) error {
	q := t.Query.norm()
	switch {
	case q.Sort != key:
		q.Sort, q.Desc = key, false
	case !q.Desc:
		q.Desc = true
	default:
		q.Sort, q.Desc = "", false
	}
	q.Page = 1
	return t.ask(ctx, q)
}

func (t *DataTable) GoTo(ctx context.Context, page int) error {
	q := t.Query.norm()
	q.Page = min(max(page, 1), t.Last())
	return t.ask(ctx, q)
}

func (t *DataTable) Resize(ctx context.Context, f struct {
	PerPage int `live:"per_page"`
}) error {
	q := t.Query
	q.PerPage, q.Page = f.PerPage, 1
	return t.ask(ctx, q.norm())
}

func (t *DataTable) Page() int { return t.Query.norm().Page }
func (t *DataTable) Size() int { return t.Query.norm().PerPage }

func (t *DataTable) Last() int {
	if t.Total == 0 {
		return 1
	}
	return (t.Total + t.Size() - 1) / t.Size()
}

func (t *DataTable) From() int {
	if t.Total == 0 {
		return 0
	}
	return t.Query.Offset() + 1
}

func (t *DataTable) To() int { return min(t.Query.Offset()+t.Size(), t.Total) }

// Counted is the summary's noun for the total: "1 order", "12 orders".
func (t *DataTable) Counted() string {
	if t.Total == 1 {
		return t.Noun
	}
	return plural(t.Noun)
}

func plural(n string) string {
	if n == "" {
		return n
	}
	switch last := n[len(n)-1]; {
	case last == 'y' && len(n) > 1 && !isVowel(n[len(n)-2]):
		return n[:len(n)-1] + "ies"
	case last == 's' || last == 'x' || last == 'z' || len(n) > 1 && (n[len(n)-2:] == "ch" || n[len(n)-2:] == "sh"):
		return n + "es"
	}
	return n + "s"
}

func isVowel(b byte) bool { return b == 'a' || b == 'e' || b == 'i' || b == 'o' || b == 'u' }

// Pages is up to five page numbers around the current one.
func (t *DataTable) Pages() []int {
	last := t.Last()
	count := min(5, last)
	start := max(1, min(t.Page()-count/2, last-count+1))
	pages := make([]int, count)
	for i := range pages {
		pages[i] = start + i
	}
	return pages
}

func (t *DataTable) Prev() int { return max(t.Page()-1, 1) }
func (t *DataTable) Next() int { return min(t.Page()+1, t.Last()) }

func (t *DataTable) SizeOptions() []int {
	if len(t.Sizes) > 0 {
		return t.Sizes
	}
	return []int{10, 25, 50, 100}
}

// Sorted is a column's aria-sort, "" unless the table is sorted by it.
func (t *DataTable) Sorted(key string) string {
	switch {
	case t.Query.Sort != key || key == "":
		return ""
	case t.Query.Desc:
		return "descending"
	}
	return "ascending"
}

// SortIcon is the arrow of a sortable column's header.
func (t *DataTable) SortIcon(key string) template.HTML {
	switch t.Sorted(key) {
	case "ascending":
		return icon.SVG("arrow-up", "lu-sort lu-sort-on")
	case "descending":
		return icon.SVG("arrow-down", "lu-sort lu-sort-on")
	}
	return icon.SVG("chevrons-up-down", "lu-sort")
}

func (t *DataTable) Glyph(name string) template.HTML { return icon.SVG(name, "") }

// Items is Rows as a list.
func (d *DataTable) Items() []any {
	v := reflect.ValueOf(d.list())
	if v.Kind() != reflect.Slice && v.Kind() != reflect.Array {
		return nil
	}
	out := make([]any, v.Len())
	for i := range out {
		out[i] = v.Index(i).Interface()
	}
	return out
}

// CellOf draws a column's cell for row, the i-th of the page: its slot,
// given a Cell, else the row's field (or method) named by the column's
// Key.
func (d *DataTable) CellOf(c Column, row any, i int) (template.HTML, error) {
	if c.Cell.Given() {
		// A tag written empty (<slot:column key="city"></slot:column>)
		// shows the field, as one left out does.
		last := i == reflect.ValueOf(d.list()).Len()-1
		if h, err := c.Cell.Render(Cell{Row: row, Index: i, Last: last}); err != nil || !blank(string(h)) {
			return h, err
		}
	}
	v := reflect.ValueOf(row)
	if m := v.MethodByName(fieldName(v.Type(), c.Key)); m.IsValid() && m.Type().NumIn() == 0 && m.Type().NumOut() >= 1 {
		return template.HTML(template.HTMLEscapeString(fmt.Sprint(m.Call(nil)[0].Interface()))), nil
	}
	for v.Kind() == reflect.Pointer {
		v = v.Elem()
	}
	if v.Kind() == reflect.Struct {
		if f := v.FieldByName(fieldName(v.Type(), c.Key)); f.IsValid() {
			return template.HTML(template.HTMLEscapeString(fmt.Sprint(f.Interface()))), nil
		}
	}
	if v.Kind() == reflect.Map {
		if f := v.MapIndex(reflect.ValueOf(c.Key)); f.IsValid() {
			return template.HTML(template.HTMLEscapeString(fmt.Sprint(f.Interface()))), nil
		}
	}
	return "", nil
}

// fieldName finds a key's field or method in t, case and _ aside:
// "unit_price" is UnitPrice.
func fieldName(t reflect.Type, key string) string {
	want := strings.ToLower(strings.ReplaceAll(key, "_", ""))
	for i := 0; i < t.NumMethod(); i++ {
		if strings.ToLower(t.Method(i).Name) == want {
			return t.Method(i).Name
		}
	}
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	if t.Kind() == reflect.Struct {
		for i := 0; i < t.NumField(); i++ {
			if strings.ToLower(t.Field(i).Name) == want {
				return t.Field(i).Name
			}
		}
	}
	return key
}

// blank reports whether rendered content shows nothing: spaces and
// liveview's tracking marks (a NUL and a letter) only.
func blank(h string) bool {
	for i := 0; i < len(h); i++ {
		switch h[i] {
		case 0:
			i++
		case ' ', '\t', '\n', '\r':
		default:
			return false
		}
	}
	return true
}
