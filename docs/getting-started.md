# Getting started

Liveview adds live pages to a [Laravel for Go](https://laravel.com/go/docs)
app. A live page is a route like any other. Its state is a Go struct, its
view is an HTML template, and a click or a submit calls a Go method. You
write no API and no client code to keep in step with it.

In this guide you'll add a products page with a list, a form in a dialog,
a delete and a test:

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

This guide uses buttons, inputs and a dialog from the [UI kit](../ui/README.md)
that comes with liveview. Add its styles to your stylesheet:

```css
/* resources/css/app.css */
@import 'tailwindcss';
@import 'laravel-go-liveview/ui/css/theme.css';
@import 'laravel-go-liveview/ui/css';
```

## Make a page

```sh
laravel make:live Products handlers/pages/products
```

This writes a small counter page: `products.go`, `products.html` beside
it, and `products_test.go`. Route it in `routes/web.go`, with the two
imports it needs:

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

Click the button. The browser calls `Add` in Go, and the count changes
without a page load. `live:dev` runs `laravel dev` and registers your live
pages and components for you. Leave it running as you go on.

## Add the model

```sh
laravel make:migration create_products_table
```

Add two columns to the migration, then run `laravel migrate`:

```go
return schema.Create(ctx, "products", func(table *schema.Blueprint) {
	table.ID()
	table.String("name").Unique()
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

## List, delete and stay up to date

Replace the counter with the real page. Delete `products_test.go` too,
since it tests the counter; you'll write a new test below.

```go
// handlers/pages/products/products.go
package products

import (
	"context"

	live "github.com/liveforge/laravel-go-liveview"
	"go.laravel.com/model"

	"app/models"
)

type Products struct {
	live.LiveComponent
	Rows []models.Product
}

// Changed is published when a product is saved or deleted.
type Changed struct{}

func (p *Products) Title() string { return "Products" }

// HandleParams runs on the first load and after a save's web.Back().
func (p *Products) HandleParams(ctx context.Context) error {
	return p.load(ctx)
}

func (p *Products) load(ctx context.Context) (err error) {
	p.Rows, err = model.Query[models.Product]().OrderBy("name").Get(ctx)
	return err
}

// Delete asks first; DeleteNow runs once the user confirms.
func (p *Products) Delete(ctx context.Context, id int64) error {
	return live.Confirm(ctx, live.Ask{
		Title: "Delete product",
		Text:  "This can't be undone.",
		Label: "Delete",
	}, "DeleteNow", id)
}

func (p *Products) DeleteNow(ctx context.Context, id int64) error {
	if _, err := model.Destroy[models.Product](ctx, id); err != nil {
		return err
	}
	live.Publish(ctx, "products", Changed{})
	live.Flash(ctx, "success", "Product deleted.")
	return p.load(ctx)
}

// Connected runs once the browser has joined the page.
func (p *Products) Connected(ctx context.Context) error {
	live.Listen(ctx, "products", func(ctx context.Context, _ Changed) error {
		return p.load(ctx)
	})
	return nil
}
```

- `Rows` is the page's state. The server keeps it while the page is open,
  so `Delete` can change it and return.
- `HandleParams` loads the rows. Any method that takes a `ctx` can use
  your models with it, as a route's handler does with its request.
- `live.Publish` tells every open page that listens on `"products"`.
  With several servers, set [`Config.Bus`](reference.md#updates-from-the-server)
  to `livelaravel.RedisBus(rdb)`.

## Write the form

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

type ProductForm struct {
	live.Component
	ID    int64
	Name  string
	Price *int64
}

func (f *ProductForm) Rules() validation.Rules {
	return validation.For(f,
		rule.Field(&f.Name, rule.Required, rule.Max(100), model.Unique[models.Product]("name").Ignore(f.ID)),
		rule.Field(&f.Price, rule.Required, rule.Min(1)),
	)
}

// Save runs once the rules pass.
func (f *ProductForm) Save(r *web.Request) *web.Response {
	if err := f.store(r); err != nil {
		return web.Fail(err)
	}
	live.Publish(r, "products", Changed{})
	live.Flash(r, "success", f.Name+" saved.")
	return web.Back()
}

func (f *ProductForm) store(r *web.Request) error {
	if f.ID == 0 {
		return model.Create(r, &models.Product{Name: f.Name, Price: *f.Price})
	}
	product, err := model.Find[models.Product](r, f.ID)
	if err != nil {
		return err
	}
	return model.Update(r, &product, db.Values{"name": f.Name, "price": *f.Price})
}
```

```html
<!-- handlers/pages/products/product_form.html -->
<script setup>
  import { Input } from "live/ui"
</script>

<form id="product" @submit="Save" class="space-y-4">
  <Input v-model="Name" label="Name" />
  <Input v-model="Price" label="Price" type="number" />
</form>
```

- `Save` runs only when `Authorize` and `Rules` pass. When they don't, the
  errors show on their fields and what was typed stays.
- `v-model="Name"` shows the field and gives the input its name.
- `Price` is a pointer so that a new product's price starts empty, not `0`.
- `web.Back()` stays on the page and runs its `HandleParams` again.
  `live.Flash` shows a toast.
- The `ID` has no input, so a submit can't change it. It still comes from
  the browser's `editing` value below, so check in `Authorize` who may
  edit which record.

## Write the template

```html
<!-- handlers/pages/products/products.html -->
<script setup>
  import ProductForm from "./product_form"
  import { Button, Dialog } from "live/ui"

  const open = ref(false)
  const editing = ref({ id: 0, name: "", price: null })

  function add() {
    editing.value = { id: 0, name: "", price: null }
    open.value = true
  }
  function edit(row) {
    editing.value = row
    open.value = true
  }
</script>

<main class="mx-auto max-w-2xl space-y-6 p-8">
  <header class="flex items-center justify-between">
    <h1 class="text-xl font-semibold">Products</h1>
    <Button @click="add">Add product</Button>
  </header>

  <p :if="len(Rows) == 0" class="rounded-lg border border-border p-4">No products yet.</p>
  <ul :else class="divide-y divide-border rounded-lg border border-border">
    <li :for="_, row := range Rows" id="product-{{ row.ID }}" class="flex items-center gap-3 p-4">
      <span class="flex-1">{{ row.Name }}, {{ row.Price }}</span>
      <Button variant="outline" size="sm" @click="edit(row)">Edit</Button>
      <Button variant="ghost" size="sm" @click="Delete(row.ID)">Delete</Button>
    </li>
  </ul>

  <Dialog :open="open" close-on-save>
    <slot:title>{{ editing.id ? "Edit" : "Add" }} product</slot:title>
    <ProductForm v-bind="editing" />
    <slot:footer><Button type="submit" form="product">Save</Button></slot:footer>
  </Dialog>
</main>
```

`:if`, `:else-if` and `:else` draw a tag only when a condition holds, and
`:for` repeats one, as `v-if` and `v-for` do in Vue. The values are Go
expressions. Here the page says "No products yet." until there is a row,
and then shows the list. They go on components too:
`<Button :if='can("products.create")' @click="add">`. See
[conditions on tags](reference.md#conditions-on-tags) and
[loops on tags](reference.md#loops-on-tags).

Lowercase names are the browser's and exported names are Go's. So
`@click="add"` opens the dialog at once, with no request, while
`@click="Delete(row.ID)"` calls the Go method. `close-on-save` closes the
dialog when `Save` succeeds.

Open the page in two tabs and add a product in one. It appears in both.

## Protect it

The page is a route, so put it in the group that has your auth
middleware. It runs again on every event: a user who signs out in another
tab can't go on clicking. For a permission on one component, or a policy
in one handler, see
[auth and services](reference.md#auth-and-services-in-every-callback).

## Test it

`livetest` uses the test client your app already has, with its database:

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
	other := livetest.Visit(t, app.Client, "/products")

	page.SetRef("open", true)
	form := page.Find("#product").Component()
	form.Submit("Save", url.Values{"name": {""}, "price": {"5"}}).AssertInvalid("name")
	form.Submit("Save", url.Values{"name": {"Mug"}, "price": {"5"}}).AssertValid()
	page.AssertSee("Mug, 5")

	other.Receive().AssertSee("Mug, 5")

	page = livetest.Visit(t, app.Client, "/products")
	page.Call("Delete", 1).Confirm().AssertDontSee("Mug, 5")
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
