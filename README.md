# laravel-go-liveview

Live, server-rendered pages for Go, in the style of Phoenix LiveView.

A page is a Go struct and an HTML template. Its fields are its state, and
its methods handle events. After each event the server sends only what
changed, over HTTP, server-sent events or a websocket. You don't need a
JavaScript build step.

## Install

**In a go.laravel.com app**, from the app's folder:

1. Install it. You need nothing installed first:

   ```sh
   go run github.com/liveforge/laravel-go-liveview/cmd/live@latest install
   ```

   This adds the Go module, `livelaravel.New(…)` in `bootstrap/app.go`,
   a layout, the npm package and Vite setup, then runs `npm install`.
   `--dry-run` shows the changes without making them.
2. Check the setup: `laravel live:doctor`.
3. Add a page with `laravel make:live Counter handlers/pages`, then route
   it in `routes/web.go`:
   `livelaravel.Live("/counter", &pages.Counter{})`.
4. Run the app with `laravel live:dev` and open `/counter`.

To upgrade later, run `laravel live:upgrade`. It moves the Go module, the
npm package and the `live` command together. In CI or a Dockerfile, run
`laravel live:sync` before `npm ci`.

**In any other Go app:**

1. Run `go get github.com/liveforge/laravel-go-liveview`.
2. Write a page and serve it, as below.
3. Optionally, run `go install github.com/liveforge/laravel-go-liveview/cmd/live@latest`,
   then `live dev` rebuilds and restarts the app on save.

## A first page

```go
type Counter struct{ Count int }

func (c *Counter) Add(ctx context.Context, n int) error {
	c.Count += n
	return nil
}
```

```html
<!-- views/counter.html -->
<h1>Count: {{.Count}}</h1>
<button @click="Add(1)">+1</button>
```

```go
lv, err := live.New(live.Config{Templates: os.DirFS("views")})
if err != nil {
	log.Fatal(err)
}
http.Handle("/", lv.Page(func() any { return &Counter{} }))
http.Handle("/_live/", lv.Runtime()) // the client script and its transports
http.ListenAndServe(":8080", nil)
```

```sh
go get github.com/liveforge/laravel-go-liveview
```

That one module is all of liveview: the engine (`live`), its ui kit
(`.../ui`), the Laravel adapter (`.../laravel`, with `.../laravel/livetest`)
and OpenTelemetry metrics (`.../liveotel`), at one version. The browser
side (the client, the Vite plugin, the kit's scripts and styles) ships in
the same module: the live commands copy it into `.live/npm` at the Go
module's version, and `package.json` links to that copy, so there is no
npm version to install or bump:

```json
"laravel-go-liveview": "file:./.live/npm/laravel-go-liveview"
```

`go get` moves both halves. A build that runs `npm ci` before any live
command (CI, a Dockerfile) runs `laravel live:sync` first, which writes
the copy.

> **The version numbers started again at v0.1.1.** It comes after
> v0.30.2, which retracts every version before it, so `@latest` and
> `laravel live:upgrade` bring an app from any older one to the new line.
> The `v0.22.0` and other old numbers below are of the first line.

> **One module from v0.22.0.** Earlier versions split liveview into three
> Go modules (the library, `.../laravel` and `.../liveotel`) and the kit
> into its own repository, `github.com/liveforge/liveui`, with its own npm
> package. `laravel live:upgrade` moves an app across: it drops the old
> modules from `go.mod` (Go refuses a package two required modules
> provide), rewrites `liveui/components` imports to `ui` in Go (an alias
> such as `lu` goes, its uses becoming `ui.X`; a blank import goes, since
> livelaravel brings the kit) and to `"live/ui"` in
> templates, moves `@import "liveui/css"` to `laravel-go-liveview/ui/css`
> and uninstalls the `liveui` npm package. Templates that still import
> `github.com/liveforge/liveui/components` keep working for now: it reads
> as the ui package.

Every option, rule and edge case is in the
[reference](docs/reference.md).

> **Moved to the liveforge organization.** From v0.19.0 the module is
> `github.com/liveforge/laravel-go-liveview` (and the component kit
> `github.com/liveforge/liveui`). Versions up to v0.18.12 keep the old
> `github.com/paulmanoni/...` path and get no more releases. Move an app
> once with the new command, which rewrites its imports, `go.mod` and
> `package.json`, then upgrades as usual:
>
> ```sh
> go run github.com/liveforge/laravel-go-liveview/cmd/live@latest upgrade
> ```
>
> After that, `laravel live:upgrade` works as before. `laravel live:doctor`
> says so when an app still uses the old path.

## Events

```html
<button @click="Delete(.ID)">Delete</button>     <!-- inside {{range}} -->
<form @submit="Save">…</form>                     <!-- sends the form's fields -->
<input name="q" @input.debounce.300ms="Search">   <!-- sends the value -->
<input bind:value="Query">                        <!-- two-way, live:"client" field -->
<input type="file" bind:file="Photo">             <!-- uploads to a live.Upload field -->
```

```go
func (p *Page) Delete(ctx context.Context, id int) error                  { … }
func (p *Page) Save(ctx context.Context, f struct{ Title string }) error { … }
```

A missing handler or a wrong argument count fails at startup, with the
file, the line and a did-you-mean.

## Forms that post to a route

A form can also be a plain Laravel form, posting to a route that
validates and redirects back with a flash:

```html
<form :action='route("products.update", "product", Editing.ID)' method="put" novalidate>
  <Input name="name" label="Name" :value="Editing.Name" />
</form>
```

It stays valid HTML, so it works without JavaScript: `method="post"`
with a hidden `_method` for put, patch and delete, and the CSRF token.
With JavaScript liveview posts it in the background. A 422's errors show
on the fields, and a redirect back refreshes the page in place (the rows
reload, a dialog closes, the flash shows). The route's answer comes back
signed, and the page acts only on a receipt it verifies, so the browser
can't fake a save or its errors. `lv-success="Saved"` runs a handler on
the route's answer instead
([reference](docs/reference.md#forms-that-post-to-a-route)).

On a stateless `live.Component` page, the browser follows the normal
Laravel redirect and updates the page in place, keeping focus and scroll.
Use `lv-native` for a full page load. Run `live vet ./...` when upgrading
to find forms that now post in the background.

## Components

A component is a struct and a template with the same name. Its fields are
its props. A template imports the components it uses.

```go
type Card struct {
	live.Component
	Title    string `live:",required"`
	Children live.Node
}
```

```html
<!-- components/card.html -->
<section class="card"><h2>{{.Title}}</h2>{{.Children}}</section>
```

```html
<!-- counter.html -->
<script setup>
  import Card from "./components/card"
</script>

<Card :title=".Name" class="wide">
  <p>{{.Count}}</p>
</Card>
```

- Import by path without `.html`, relative or from the app's root
  (`@/handlers/components/card`; islands too). The name is the struct's.
- `:title` is a Go template expression; `title="…"` is a string.
- `Children` gets the tag's content, other `live.Node` fields are named
  slots (`<slot:footer>`, or `<x-slot:footer>`), and other attributes land
  on the root element.

### Beside the struct

Put each template beside the Go file that declares it, in any folder.
Pages are components too: embed `live.Component` for a stateless page and
`live.LiveComponent` for one with events.

```
handlers/pages/admin/dashboard.go       type Dashboard struct{ live.LiveComponent … }
handlers/pages/admin/dashboard.html
handlers/components/empty_state.go      type EmptyState struct{ live.Component … }
handlers/components/empty_state.html
```

```html
<!-- handlers/pages/admin/dashboard.html -->
<script setup>
  import EmptyState from "../../components/empty_state"
</script>
```

The live command registers each package's templates (`//go:embed *.html`
and `live.Files`). From then on the library is strict. Loading fails,
naming both paths, when:

- an `.html` has no struct of its name beside it;
- a component's template is somewhere else;
- a page isn't a component.

See the [reference](docs/reference.md#beside-the-struct).

Embed `live.LiveComponent` instead, and the component keeps its own state
and handles its own events:

```go
type CartItem struct {
	live.LiveComponent
	Item Product `live:",required"`
	Qty  int
}

func (c *CartItem) Inc(ctx context.Context) error { c.Qty++; return nil }
```

## Layouts

A layout is a component that embeds `live.Layout`. The page is its
`Children`.

```go
type Layout struct {
	live.Layout
	Title    string `default:"My app"`
	Children live.Node
}
```

```html
<!-- layout.html -->
<!doctype html>
<html>
<head><title>{{.Title}}</title></head>
<body>{{.Children}}</body>
</html>
```

With several layouts, a page names its own:
`func (*Dashboard) Layout() string { return "AdminLayout" }`.

## Loading after the first paint

`<Suspense>` is built in. It shows its fallback on the first paint, then
its content once the browser joins, so the components inside load their
data in `Init` without holding up the page. If the content fails, the
error slot shows instead.

```html
<Suspense>
  <OrdersTable />
  <slot:fallback><div class="skeleton"></div></slot:fallback>
  <slot:error><p>Couldn't load the orders.</p></slot:error>
</Suspense>
```

A method that returns `(string, error)` works anywhere in a template:
`{{.Total}}` shows the string. Its error fails the render, or shows the
error slot inside `<Suspense>`.

A method that takes a context, `Stats(ctx context.Context) (Stats, error)`,
is read the same way (`{{with .Stats}}`). The engine loads it once per
session, after the join inside `<Suspense>`, and `live.Reload(ctx, "Stats")`
loads it again. See [deferred values](docs/reference.md#deferred-values).

## Streams

A feed or a log can grow without bound. The browser keeps a
`live.Stream`'s items, and the server forgets them once they're sent.

```go
type Feed struct{ Posts live.Stream[Post] }

func (f *Feed) Mount() { f.Posts.Append(latest()...) }
```

```html
<ul>{{range stream .Posts}}<li id="post-{{.ID}}">{{.Text}}</li>{{end}}</ul>
```

## Background work

A `live.Async[T]` field loads in its own goroutine, so a slow query
doesn't freeze the page. Starting it again, or leaving the page,
cancels its `ctx`.

```go
type Report struct{ Sales live.Async[[]Sale] }

func (p *Report) Refresh(ctx context.Context) error {
	p.Sales.Start(ctx, func(ctx context.Context) ([]Sale, error) { return db.Sales(ctx) })
	return nil
}
```

```html
{{if .Sales.Loading}}Loading…{{else if .Sales.Err}}{{.Sales.Err}}{{else}}{{range .Sales.Value}}…{{end}}{{end}}
```

See [background work](docs/reference.md#background-work).

## Updates from the server

A page can listen on a topic, and anything on the server can publish to it.
A broadcast event dispatched with `event.Dispatch` reaches live pages too.

```go
func (p *OrderShow) Connected(ctx context.Context) error {
	live.Listen(ctx, "orders."+p.ID, func(ctx context.Context, e OrderShipped) error {
		p.Status = e.Status
		return nil
	})
	return nil
}

live.Publish(ctx, "orders.42", OrderShipped{Status: "shipped"})
```

With several servers, `Config.Bus` (`livelaravel.RedisBus(rdb)`) carries
them everywhere. See [updates from the server](docs/reference.md#updates-from-the-server).

`live.Presence[M]` lists who is on a topic:
`r.Online.Track(ctx, "room.1", Member{Name: name})`, then
`{{range .Online.List}}`. See [presence](docs/reference.md#presence).

## Browser code

A component's `<script setup>` runs for each instance, with `el`, `props`
and `onUpdate` in scope:

```html
<canvas></canvas>

<script setup>
  import { draw } from "./lib/chart.js";
  const chart = draw(el, props.points);
  onUpdate(() => chart.redraw(props.points));
</script>
```

`live.Send(ctx, ChartPoints{…})` sends data to scripts: the type's
name is the event's, heard with `on("ChartPoints", fn)` in
`<script setup>` or `Live.on` anywhere else
([reference](docs/reference.md#sending-to-browser-code)).

React and Vue components work as islands. With the
[Vite plugin](docs/reference.md#islands), import one and use it as a tag:

```html
<script setup>import StarRating from "../islands/star-rating.vue"</script>

<StarRating :value=".Rating" @rate="Rate" />
```

An island's code is preloaded with the page, a navigation keeps an island
the next page also shows, and an island holds its last height until it
mounts, so pages don't flicker.

## In a go.laravel.com app

```sh
go run github.com/liveforge/laravel-go-liveview/cmd/live@latest install
laravel live:dev
```

`live install` needs nothing installed first. It looks before it changes
anything, and adds only what is missing:

- the Go modules, at one version;
- `livelaravel.New(livelaravel.Config{Templates: resources.Views, Vite: true})`
  in `bootstrap/app.go`'s `Packages` (an app that registers it elsewhere
  is left alone);
- a layout, `handlers/layouts/app_layout.html`, that loads the live entry,
  when the app has none, or the entry added to the app's one layout;
- the `laravel-go-liveview` npm package (copied from the Go module into
  `.live/npm`, `package.json` linking to it), the Vite plugin and a
  `resources/js/live.ts` entry in `vite.config`, `.air.toml` (live
  templates are read from disk in development, so saving one doesn't
  rebuild; a short `kill_delay`) and `.gitignore`;
- then `npm install`, the `live` command at the same version, and
  `go build ./...`.

`--dry-run` shows each change as a diff and writes nothing. Run on an app
that has it all, it says liveview is installed and changes nothing; on one
set up part way, it finishes. What it can't do safely, such as choosing
among several layouts, it prints to do by hand.

`laravel live:doctor` (`live doctor`) checks the setup and changes
nothing: the Go module, the npm package's copy and the `live` command at
one version, npm linked to the copy, and nothing left for `live install`
to add.
Each problem comes with the command that fixes it. `laravel live:init`
does the frontend part alone, as before.

Pages, layouts and components keep their `.html` beside their `.go`
struct (see [Beside the struct](#beside-the-struct)). `resources/views`
holds what isn't a component, such as the document the framework's views
use. Templates have the framework's view helpers. Live pages and plain
views share them. `route … false` gives a relative URL, and `can` takes
a permission name or a policy ability:

```html
<a href='{{route "orders.index" false}}'
   {{if request.RouteIs "orders.*"}}aria-current="page"{{end}}>Orders</a>
{{if can "orders.create"}}<button>New order</button>{{end}}
{{with session "status"}}<p role="status">{{.}}</p>{{end}}
{{user.Email}} · {{config.App.Name}} · {{shared "team"}}
```

`laravel live:dev` runs the app and registers your components and their
templates for you, with Vite (`npm run dev`) beside it. `laravel live:build` builds it the same way. Restart
`live:dev` after upgrading the library, so the new generator writes the
registration files. `laravel live:upgrade` upgrades everything at once
(the Go module, the npm package's copy, component kits, the `live`
command): add a
version, like `laravel live:upgrade v0.1.1`, or leave it out for the
latest. It then runs
`live:init`, so setup a new version needs is added.

Test a page as `webtest` tests a route
([reference](docs/reference.md#testing-live-pages)):

```go
page := livetest.Visit(t, webtest.New(t, app), "/levels")
page.Submit("Save", url.Values{"name": {""}}).AssertInvalid("name")
```

### Go helpers in templates

A template imports a Go package's functions, constants and variables
as it imports components, and calls them in its actions:

```html
<script setup>
  import { Commas, Tone } from "@/handlers/shared"
  import format from "@/handlers/format"
</script>
<td>{{ Commas(Total) }} {{ format.Date(row.Created) }}</td>
<Badge :tone="Tone.Success">Paid</Badge>
```

`laravel live:dev` generates the registration in the build overlay;
see [Go helpers](docs/reference.md#go-helpers).

### The ui kit

liveview ships a kit of ready-made components in its `ui` package:
Button, Input, Card, Dialog, DataTable, Row and Col, and more. It is part
of the one module, at the same version as the engine, so there is nothing
else to install or keep in step. Use it in either of two ways:

- **As it is**: it comes with the Laravel package, so the one import
  that registers liveview in `bootstrap/app.go`
  (`Packages: []laravel.Package{livelaravel.New(…)}`) brings every
  component; Go code imports `ui` only to use its types (`ui.TableQuery`).
  Without Laravel, import it once: `_ "github.com/liveforge/laravel-go-liveview/ui"`.
  Add
  `@import "laravel-go-liveview/ui/css/theme.css"; @import "laravel-go-liveview/ui/css";`
  to the app's CSS, and import components from `"live/ui"`, one a line
  or several in braces, on one line or one name per line:

  ```html
  <script setup>
    import { PageHeader } from "@/handlers/components"
    import {
      Button,
      Card,
      Dialog,
    } from "live/ui"
  </script>
  <Dialog :open="Open"><slot:title>Hello</slot:title>…</Dialog>
  ```

  `live/` is short for liveview's module, as `@/` is for the app's root;
  the full path, `github.com/liveforge/laravel-go-liveview/ui`, works too.
  A kit component doesn't clash with one of the app's of the same name:
  its tag is `live--dialog`, and the import can also be named
  `LiveDialog`. Or import the whole package under a name,
  `import ui from "live/ui"`, then `<ui.Card>`, `<ui.Row>`.

- **Copied, to change as the app's own**:

  ```sh
  laravel live:add --list            # what the kit has
  laravel live:add dialog --dry-run  # the diff, nothing written
  laravel live:add dialog            # copy into handlers/components
  ```

  A component comes with the rest of its package, the packages it
  imports and the scripts its templates load, and the app's imports move
  to the copy. Each copied Go file starts with
  `// live:add <module> <package> <version>`. `--force` replaces a copy,
  `--from` names another kit module, `--dir` another folder.

Other modules can be kits too: a module whose npm package holds a
`live-kit.json` naming it. Its components are imported by Go package
(`import { Chart } from "github.com/acme/kit/charts"`), and
`laravel live:upgrade` moves it with liveview, to its newest release that
works with the new version or the one you name (`kit@v0.2.0`). Copies are
never changed: `live:upgrade` lists the ones whose source has changed
since, and `live add <package> --force --dry-run` shows how.

## Tools

- `go install github.com/liveforge/laravel-go-liveview/cmd/live@latest`
  gives `live dev`, which builds and restarts on save, and registers
  components without `live.Register` lines.
- The VS Code extension in `editors/vscode` completes tags, props, fields,
  handlers and helpers (`request.` lists `RouteIs`, `Is`, `URL`…). Hover
  shows a helper's signature and docs. It also shows the startup errors
  as you type. Other editors can run `live lsp`.

## Examples

```sh
go run ./examples/counter    # events, components, slots
go run ./examples/cart       # live components
go run ./examples/feed       # a stream
go run ./examples/islands    # a Vue island and a layout
go run ./examples/search     # bind:
go run ./examples/table      # a live 1,000-row table
```

Sessions are held in memory on one server.
