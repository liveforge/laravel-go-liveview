# Getting started

Liveview adds live pages to a [Laravel for Go](https://laravel.com/go/docs)
app. A live page is a route like any other. Its state is a Go struct, its
view is an HTML template, and a click or a submit calls a Go method. You
write no API and no client code to keep in step with it.

In this guide you'll add a products page with a table, a form in a dialog, a
delete and a test:

![The products page, with its form showing validation errors](../site/assets/products.png)

## What you already know still applies

| In Laravel | On a live page |
|---|---|
| Routes, names and groups | The page is a route: `route.Get("/products", livelaravel.Page(&products.Products{}))` |
| Middleware | Runs on the page load and again on every event |
| `Rules()` and `Authorize(r)` | Run before the form's handler; errors show on their fields |
| `web.Back()`, `web.RedirectRoute(…)`, `web.Fail(err)` | A handler returns them, and the page does what they say |
| Models, services and `auth.User` | Work in every handler, from its `ctx` or `*web.Request` |
| `route`, `session`, `old`, `can`, `vite` in views | Work in live templates |
| Broadcast events | Reach live pages that listen on the channel |
| `webtest` and `laraveltest` | `livetest` drives a live page through the same test client |

Your Inertia pages and plain views stay as they are. Add live pages one
route at a time.

## Install

You need a Laravel for Go app. If you don't have one, make it with
`laravel new shop --go`. From the app's folder, run:

```sh
go run github.com/liveforge/laravel-go-liveview/cmd/live@latest install
laravel live:doctor
```

The first command adds only what is missing: the Go module, a layout in
`handlers/layouts`, the Vite plugin and entry, and this line in
`bootstrap/app.go`. Add `--dry-run` to see the changes without making
them. The second checks the setup.

```go
// bootstrap/app.go
Packages: []laravel.Package{livelaravel.New(livelaravel.Config{Templates: resources.Views, Vite: true})},
```

It also adds the styles of the [UI kit](../ui/README.md) to
`resources/css/app.css`, and its `Toaster` to the layout, for messages
such as "Product saved."

## Add the model

```sh
laravel make:migration create_products_table
```

Add two columns to the migration, then run `laravel migrate`:

```go
return schema.Create(ctx, "products", func(table *schema.Blueprint) {
	table.ID()
	table.String("name")
	table.Integer("price")
	table.Timestamps()
})
```

```go
// models/product.go
package models

import "time"

type Product struct {
	ID        int64     `json:"id"`
	Name      string    `json:"name"`
	Price     int64     `json:"price"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}
```

## Make the page

```sh
laravel make:live Products handlers/pages/products --model=Product
```

This writes the whole page: the list, the form and a test. It prints the
route too. Add it to `routes/web.go`, with the two imports:

```go
// routes/web.go
import (
	"app/handlers/pages/products"

	livelaravel "github.com/liveforge/laravel-go-liveview/laravel"
)

route.Get("/products", livelaravel.Page(&products.Products{})).Name("products")
```

Start the app and open `/products`:

```sh
laravel live:dev
```

Add a product, edit it, and save one with no name. Open the page in a second
tab: what you change in one shows in the other. `live:dev` runs `laravel dev`
and registers your live pages and components for you.

The rest of this guide reads what the command wrote. It's your code now, to
change as you like. For a page with no model, leave out `--model`.

## The page

```go
// handlers/pages/products/products.go
package products

import (
	live "github.com/liveforge/laravel-go-liveview"
	"github.com/liveforge/laravel-go-liveview/ui"
	"go.laravel.com/model"
	"go.laravel.com/pagination"
	"go.laravel.com/web"

	"app/models"
)

// Products lists the products, with a form to add and edit one. Watch
// loads Rows again when anyone changes a product the page shows.
type Products struct {
	live.LiveComponent
	live.Watch[models.Product]
}

func (*Products) Title() string { return "Products" }

// Rows is the page of rows the address asks for.
func (*Products) Rows(r *web.Request) (ui.Rows[models.Product], error) {
	q := ui.QueryOf(r.URL.Query())
	rows := model.Query[models.Product]()
	if q.Search != "" {
		rows = rows.WhereLike("name", "%"+q.Search+"%", false)
	}
	switch q.Sort {
	case "name", "price":
	default:
		q.Sort = "name"
	}
	if q.Desc {
		rows = rows.OrderByDesc(q.Sort)
	} else {
		rows = rows.OrderBy(q.Sort)
	}
	page, err := rows.Paginate(r, pagination.Page{Number: q.Page, Size: q.PerPage})
	if err != nil {
		return ui.Rows[models.Product]{}, err
	}
	return ui.Rows[models.Product]{Items: page.Items(), Total: page.Total(), Query: q}, nil
}

func (*Products) Delete(r *web.Request, id int64) *web.Response {
	if _, err := model.Destroy[models.Product](r, id); err != nil {
		return web.Fail(err)
	}
	return web.Back().With("status", "Product deleted.")
}
```

- **`Rows` is the page's data.** The template reads it by name. It runs when
  the page opens, when the table's address changes (a search, a sort, page 2)
  and when a product it shows changes.
- **`live.Watch` keeps it up to date.** When anyone creates, edits or deletes
  a product, every open page that shows it loads `Rows` again. You call
  nothing. [Updates from the server](reference.md#updates-from-the-server)
  says when a page asks the database and when it doesn't.
- **`Delete` answers as any Laravel handler does.** `web.Back()` stays on the
  page, and its status shows as a toast.

## The template

```html
<!-- handlers/pages/products/products.html -->
<script setup>
  import ProductForm from "./product_form"
  import { Button, DataTable, Dialog } from "live/ui"

  const open = ref(false)
  const product = ref({ name: "", price: null })

  function add() {
    product.value = { name: "", price: null }
    open.value = true
  }
  function edit(row) {
    product.value = row
    open.value = true
  }
</script>

<main class="mx-auto flex max-w-4xl flex-col gap-6 p-8">
  <header class="flex items-center justify-between gap-4">
    <h1 class="text-xl font-semibold">Products</h1>
    <Button @click="add">Add product</Button>
  </header>

  <DataTable :rows="Rows" noun="product" empty-title="No products yet">
    <slot:column key="name" label="Name" sortable v-slot="{ row }">{{ row.Name }}</slot:column>
    <slot:column key="price" label="Price" sortable numeric v-slot="{ row }">{{ row.Price }}</slot:column>
    <slot:column label="Actions" class="w-px" v-slot="{ row }">
      <div class="flex gap-2">
        <Button variant="outline" size="sm" @click="edit(row)">Edit</Button>
        <Button variant="ghost" size="sm" @click="Delete(row.ID)" confirm="Delete {{ row.Name }}?" confirm-label="Delete" confirm-tone="danger">Delete</Button>
      </div>
    </slot:column>
  </DataTable>

  <Dialog :open="open" close-on-save>
    <slot:title>{{ product.id ? "Edit" : "Add" }} product</slot:title>
    <ProductForm v-bind="product" />
    <slot:footer>
      <Button variant="outline" data-close>Cancel</Button>
      <Button type="submit" form="product">Save</Button>
    </slot:footer>
  </Dialog>
</main>
```

- **Names that start with a capital are Go's; lowercase names are the
  browser's.** So `@click="add"` opens the dialog at once, with no request,
  while `@click="Delete(row.ID)"` calls the Go method.
- `ref` is Vue's. `open` says whether the dialog shows, and `product` is the
  record in it. `v-bind` gives the form its fields by name.
- `confirm` asks before `Delete` runs.
- `close-on-save` closes the dialog when `Save` succeeds.

To show a part only when something holds, put `:if` on its tag, and `:for`
to repeat one: `<Button :if='can("products.create")' @click="add">`.
[Templates at a glance](reference.md#templates-at-a-glance) has all of it on
one page.

## The form

A form is a component: a struct whose fields are the form's fields. Its
`Rules()` are the framework's, so the messages are too.

```go
// handlers/pages/products/product_form.go
package products

import (
	live "github.com/liveforge/laravel-go-liveview"
	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/validation"
	"go.laravel.com/validation/rule"
	"go.laravel.com/web"

	"app/models"
)

// ProductForm adds a product, or changes the one with its ID.
type ProductForm struct {
	live.Component
	ID    int64
	Name  string
	Price *int64
}

func (f *ProductForm) Rules() validation.Rules {
	return validation.For(f,
		rule.Field(&f.Name, rule.Required, rule.Max(255)),
		rule.Field(&f.Price, rule.Required, rule.Min(0)),
	)
}

// Save runs once the rules pass. The ID comes from the browser: check
// here, or in Authorize, who may change that row.
func (f *ProductForm) Save(r *web.Request) *web.Response {
	if err := f.store(r); err != nil {
		return web.Fail(err)
	}
	return web.Back().With("status", "Product saved.")
}

func (f *ProductForm) store(r *web.Request) error {
	if f.ID == 0 {
		return model.Create(r, &models.Product{Name: f.Name, Price: *f.Price})
	}
	row, err := model.Find[models.Product](r, f.ID)
	if err != nil {
		return err
	}
	return model.Update(r, &row, db.Values{"name": f.Name, "price": *f.Price})
}
```

```html
<!-- handlers/pages/products/product_form.html -->
<script setup>
  import { Input } from "live/ui"
</script>

<form id="product" @submit="Save" novalidate class="flex flex-col gap-4">
  <Input v-model="Name" label="Name" required />
  <Input v-model="Price" label="Price" type="number" required />
</form>
```

- `Save` runs only when `Authorize` and `Rules` pass. When they don't, the
  errors show on their fields and what was typed stays.
- `v-model="Name"` shows the field and gives the input its name.
- `Price` is a pointer so that a new product's price starts empty, not `0`.
- The `ID` has no input, so a submit can't change it. It still comes from the
  browser's `product`, so check who may edit which row.
- For a name no two products share, add
  `model.Unique[models.Product]("name").Ignore(f.ID)` to its rules.

## Protect it

The page is a route, so put it in the group that has your auth
middleware. It runs again on every event: a user who signs out in another
tab can't go on clicking. For a permission on one component, or a policy
in one handler, see
[auth and services](reference.md#auth-and-services-in-every-callback).

## Test it

The command wrote a feature test too. It uses the test client your app
already has, with its database:

```go
// tests/feature/products_test.go
package feature

import (
	"net/url"
	"testing"

	"github.com/liveforge/laravel-go-liveview/laravel/livetest"

	"app/tests"
)

func TestProducts(t *testing.T) {
	app := tests.New(t)
	page := livetest.Visit(t, app.Client, "/products")
	other := livetest.Visit(t, app.Client, "/products") // a second tab

	page.SetRef("open", true)
	page.SubmitForm("#product", url.Values{"name": {""}}).AssertInvalid("name")
	page.SubmitForm("#product", url.Values{"name": {"First"}, "price": {"5"}}).AssertValid()
	page.AssertSee("First")
	other.Receive().AssertSee("First")

	page.Call("Delete", 1).AssertSee("No products yet")
}
```

```sh
live test ./...
```

`live test` is `go test` with your pages and components registered.

## Deploy it

```sh
laravel live:build -o bin/app
```

This builds the assets, then the binary with the templates and assets in
it. In CI or a Dockerfile, run `laravel live:sync` before `npm ci`.

## Where to go next

- [In a go.laravel.com app](reference.md#in-a-golaravelcom-app): view
  helpers, layouts, Inertia and configuration.
- [Laravel responses](reference.md#laravel-responses): what a handler can
  return.
- [Forms that post to a route](reference.md#forms-that-post-to-a-route):
  keep a form on your `products.store` route, posted in the background.
- [Components](reference.md#components): props, slots and imports.
- [Editor support](reference.md#editor-support-vs-code): completion, and
  the startup errors as you type.
