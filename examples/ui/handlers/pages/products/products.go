package products

import (
	"context"
	"net/http"
	"slices"
	"strconv"
	"sync"

	live "github.com/liveforge/laravel-go-liveview"
	"go.laravel.com/validation"
	"go.laravel.com/validation/rule"
	"go.laravel.com/web"
)

// Products shows plain Laravel forms on a live page: the dialog's form
// posts to products.store or products.update, Delete's to
// products.destroy, each an ordinary route that validates and redirects
// back with a flash. The page only picks the row and opens the dialog;
// the redirect refreshes it in place, so the list reloads, the dialog
// closes and the flash shows. Without JavaScript the same forms post.
type Products struct {
	live.LiveComponent
	Rows       []Product
	FormOpen   live.State[bool]
	DeleteOpen live.State[bool]
	Editing    Product // zero for Add
}

func (p *Products) Mount(ctx context.Context) error {
	p.Rows = all()
	return nil
}

// Add opens the dialog empty.
func (p *Products) Add(ctx context.Context) error {
	p.Editing = Product{}
	p.FormOpen.Set(true)
	return nil
}

// Edit opens the dialog on a row.
func (p *Products) Edit(ctx context.Context, id int) error {
	if row, ok := find(id); ok {
		p.Editing = row
		p.FormOpen.Set(true)
	}
	return nil
}

// Remove asks before a row is deleted.
func (p *Products) Remove(ctx context.Context, id int) error {
	if row, ok := find(id); ok {
		p.Editing = row
		p.DeleteOpen.Set(true)
	}
	return nil
}

// Product is a row of the store's catalogue.
type Product struct {
	ID    int
	Name  string
	Price string
}

// ProductForm is what the dialog posts.
type ProductForm struct {
	Name  string `json:"name"`
	Price string `json:"price"`
}

func (f *ProductForm) Rules() validation.Rules {
	return validation.For(f,
		rule.Field(&f.Name, rule.Required, rule.Max(40)),
		rule.Field(&f.Price, rule.Required, rule.Numeric),
	)
}

// Store is products.store.
func Store(r *web.Request) *web.Response {
	in, err := r.Validate[ProductForm]()
	if err != nil {
		return web.Fail(err)
	}
	catalogue.Lock()
	catalogue.next++
	catalogue.rows = append(catalogue.rows, Product{ID: catalogue.next, Name: in.Name, Price: in.Price})
	catalogue.Unlock()
	return web.Back().With("status", in.Name+" added.")
}

// Update is products.update.
func Update(r *web.Request) *web.Response {
	id, _ := strconv.Atoi(r.PathValue("product"))
	in, err := r.Validate[ProductForm]()
	if err != nil {
		return web.Fail(err)
	}
	catalogue.Lock()
	defer catalogue.Unlock()
	i := slices.IndexFunc(catalogue.rows, func(p Product) bool { return p.ID == id })
	if i < 0 {
		return web.Abort(http.StatusNotFound)
	}
	catalogue.rows[i].Name, catalogue.rows[i].Price = in.Name, in.Price
	return web.Back().With("status", in.Name+" saved.")
}

// Destroy is products.destroy.
func Destroy(r *web.Request) *web.Response {
	id, _ := strconv.Atoi(r.PathValue("product"))
	catalogue.Lock()
	defer catalogue.Unlock()
	i := slices.IndexFunc(catalogue.rows, func(p Product) bool { return p.ID == id })
	if i < 0 {
		return web.Abort(http.StatusNotFound)
	}
	name := catalogue.rows[i].Name
	catalogue.rows = slices.Delete(catalogue.rows, i, i+1)
	return web.Back().With("status", name+" deleted.")
}

var catalogue = struct {
	sync.Mutex
	rows []Product
	next int
}{rows: []Product{{1, "Canvas tote", "24"}, {2, "Linen apron", "38"}, {3, "Enamel mug", "16"}}, next: 3}

func all() []Product {
	catalogue.Lock()
	defer catalogue.Unlock()
	return slices.Clone(catalogue.rows)
}

func find(id int) (Product, bool) {
	catalogue.Lock()
	defer catalogue.Unlock()
	i := slices.IndexFunc(catalogue.rows, func(p Product) bool { return p.ID == id })
	if i < 0 {
		return Product{}, false
	}
	return catalogue.rows[i], true
}
