---
name: live-pages
description: Builds, tests and debugs live pages and components (laravel-go-liveview) in a Laravel for Go app. Use when working on a Go struct with an .html template beside it, a livelaravel.Page route, @click or @submit handlers, v-model forms, dialogs, the live/ui kit, or an error that starts with "live:".
---

# Live pages

A live page is a Go struct with an `.html` template beside it, served by an ordinary route: `route.Get("/products", livelaravel.Page(&products.Products{}))`. Its fields are its state, and a click or a submit calls its methods on the server.

## 1. Read the installed version's docs

Never guess the API from Livewire, Phoenix LiveView or Vue. The docs come with the module:

```sh
go list -m -f '{{.Dir}}' github.com/liveforge/laravel-go-liveview
```

In that folder:

| Topic | File |
| --- | --- |
| A page from route to test | `docs/getting-started.md` |
| All of the template language, on one page | `docs/reference.md`, "Templates at a glance" |
| Everything else, by heading (`grep -n '^##' docs/reference.md`) | `docs/reference.md` |
| The ready-made components (Button, Input, Dialog, DataTable) | `ui/README.md` |

Look at a page the app already has before writing a new one, and follow it.

## 2. Write

- Start with `laravel make:live Orders handlers/pages/orders --model=Order` for a page that lists, adds, edits and deletes a model's rows, `laravel make:live Name handlers/pages/name` for any other, and `laravel make:component Name handlers/components`.
- Handlers take what they need: `Delete(ctx context.Context, id int64) error`, `Save(r *web.Request) *web.Response`. Use the framework's rules, models and responses in them.
- In templates write `:if`, `:else`, `:for` and `{{ Name }}`. Exported names are Go's; lowercase names are the page script's, in the browser.
- For the everyday jobs use these, not another way:

  | To | Write |
  | --- | --- |
  | Say "Saved" | `return web.Back().With("status", "Saved.")` |
  | Ask "Are you sure?" | `confirm="Delete {{ row.Name }}?"` on the button |
  | Tie an input to a value | `v-model="Name"` |
  | Show data | a method: `Rows(r *web.Request) ([]models.Order, error)` |
  | Keep it up to date with what others do | embed `live.Watch[models.Order]` in the page or component; model writes say so themselves, a query's `Update` needs `live.Changed[models.Order](r)` |
  | A fast table | embed `live.Pure` in your own table component, and in a row type or small component whose methods the cells call, when those methods read only their fields and arguments (no clock, no database); `Label(row.Status)` in a cell, not `Label(row)` |
  | Open a dialog | `const open = ref(false)` and `<Dialog :open="open">`: plain Vue refs, no helper |

- The browser is untrusted. A route's middleware runs on every event, but check in the handler, or in `Authorize`, that this user may change this record.

## 3. Check, without a browser

Run both after every change:

```sh
live vet ./...
live test ./...
```

`live vet` reports every template mistake (an unknown field, handler, prop or import) as `file:line:column: message`, and exits 1 when there is one. `live vet -json ./...` prints one JSON object a line. Plain `go vet` and `go test` don't know the templates.

Test a page with `livetest.Visit(t, client, "/products")` from `github.com/liveforge/laravel-go-liveview/laravel/livetest`: `Find(selector).Click()`, `SubmitForm("#order", url.Values{…})`, `AssertSee`, `AssertInvalid`, and `livetest.State[*Products](page)` for the struct.

## 4. Debug a running page

With `APP_ENV=local` and `APP_DEBUG=true`:

- **The app's log** has a line for each event, such as `LIVE  422  /products ProductForm.Save [name]  2.1ms`: the page, the handler, and the fields that failed. A script's error in the browser is logged there too, as `browser: …`.
- **The state of every open page**, its components and its last events:

  ```sh
  curl -s -H 'Accept: application/json' http://localhost:8000/_live/debug
  curl -s -H 'Accept: application/json' 'http://localhost:8000/_live/debug?s=SESSION_ID'
  ```

- `laravel live:doctor` checks the setup when nothing works at all: versions, the npm package, the layout.
