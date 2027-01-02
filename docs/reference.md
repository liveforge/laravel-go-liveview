# Reference

Everything the [README](../README.md) leaves out: every option, rule and
edge case, by topic.

- [Install](#install)
- [How it works](#how-it-works)
- [Templates at a glance](#templates-at-a-glance)
- [Events](#events)
- [Components](#components)
- [Live components](#live-components)
- [Component scripts](#component-scripts)
- [Streams](#streams)
- [Islands](#islands)
- [In a go.laravel.com app](#in-a-golaravelcom-app)
- [The live command](#the-live-command)
- [Editor support](#editor-support-vs-code)
- [Config](#config)
- [Event options](#event-options)
- [Navigation](#navigation)
- [Component rules](#component-rules)
- [Layouts](#layouts)
- [Component script rules](#component-script-rules)
- [Observability](#observability)
- [Debugging](#debugging)
- [Performance](#performance)
- [Browser and reconnects](#browser-and-reconnects)
- [Transports](#transports)

## Install

| Where | Steps |
| --- | --- |
| A go.laravel.com app | 1. `go run github.com/liveforge/laravel-go-liveview/cmd/live@latest install`<br>2. `laravel live:doctor`<br>3. `laravel live:dev` |
| Any other Go app | 1. `go get github.com/liveforge/laravel-go-liveview`<br>2. Optionally, `go install github.com/liveforge/laravel-go-liveview/cmd/live@latest`, then `live dev` |
| Upgrade | `laravel live:upgrade [version]` (or `live upgrade`) |
| CI or a Dockerfile | `laravel live:sync` before `npm ci` |

Each step is explained in
[In a go.laravel.com app](#in-a-golaravelcom-app) and
[The live command](#the-live-command). You never install the npm package
separately: it is copied from the Go module (see [`live sync`](#the-live-command)).

## How it works

1. **First request.** The page renders to plain HTML, so it works and can
   be indexed before any JavaScript runs.
2. **Connect.** The client script joins the page's session, which holds
   your struct: over HTTP, server-sent events or a websocket, picked by
   what the page uses (see [Transports](#transports)).
3. **Event.** `@click="Add(1)"` sends the event. The server calls
   `Add(ctx, 1)`, renders again and sends only the values that changed.
   The browser patches the DOM in place.

Lifecycle methods are optional, and each may leave out any argument and
the error:

```go
func (c *Counter) Mount(ctx context.Context, r *http.Request) error // before the first render
func (c *Counter) HandleParams(ctx context.Context, u *url.URL) error // after Mount, and on each patch
func (c *Counter) Title() string                                     // the page's <title>
func (c *Counter) Template() string                                  // template name; default "counter"
```

A method that has a built-in name but the wrong signature is an error at
startup, so it can't silently never run.

## Templates at a glance

Everything a template may hold, on one page. **Names that start with a
capital are Go's** (a field, a method, a component); **lowercase names are
the browser's** (a ref or a function of the page's script), a loop's
variable, or a template function.

| Write | It does |
|---|---|
| `{{ Name }}`, `{{ Count > 0 ? "some" : "none" }}` | Shows a value: any [Go expression](#go-syntax-in-templates) |
| `:if`, `:else-if`, `:else` | Draws a tag [when a condition holds](#conditions-on-tags) |
| `:for="_, row := range Rows"` | [Repeats](#loops-on-tags) a tag |
| `:title="Name"` | Sets an attribute, or a component's prop, [from an expression](#bound-attributes) |
| `v-bind="record"` | Spreads a map or a ref as attributes or props |
| `v-model="Name"` | Ties an input [to a form's field, or to a ref](#a-component-that-is-its-form) |
| `@click="Delete(row.ID)"` | Calls [a Go method](#events) |
| `@click="open = true"`, `@click="add"` | Runs [in the browser](#page-scripts) |
| `@input.debounce.300ms="Search"` | [Waits](#event-options) for the typing to pause |
| `confirm="Delete it?"` | [Asks](#dialogs-and-confirms) before the event |
| `<Card>`, after `import Card from "./card"` | Uses [a component](#components) |
| `<slot:footer>…</slot:footer>` | Fills a component's named slot |
| `v-slot="{ row }"` | Takes [what a slot passes](#slots-that-take-a-value) |
| `<Suspense>`, `async` | Loads the slow part [after the page shows](#loading-after-the-first-paint) |
| `bind:value="Query"`, `bind:file="Photo"` | Keeps a page's `live:"client"` field, or [an upload](#uploads), in step with an input |
| `lv-navigate`, `lv-loading`, `lv-ignore` | The runtime's own: [links](#navigation), [loading states](#loading-states), markup a script owns |

For the everyday jobs there is one way to start with:

| To | Write |
|---|---|
| Say "Saved" | `return web.Back().With("status", "Saved.")` |
| Ask "Are you sure?" | `confirm="…"` on the button |
| Tie an input to a value | `v-model` |
| Show data | a method: `Rows(r *web.Request) ([]Row, error)` |
| Keep it up to date with what others do | `live.Watch[models.Row]` in the page's struct |
| Open a dialog | `const open = ref(false)`, `<Dialog :open="open">` |

Older templates write `{{.Name}}`, `{{if .Open}}` and `{{range .Rows}}`,
Go's own template language. That works, also in the same file.

## Errors

```go
func (p *Orders) Cancel(ctx context.Context, id int) error {
	if !p.owns(id) {
		return live.Errorf("That order is not yours.")
	}
	return p.orders.Cancel(ctx, id)
}
```

`live.Errorf` text shows the visitor in a toast. Any other error is
logged and shows a generic message; with `Config.Dev` its page opens
over the live page instead: the error, what it wraps, a panic's stack.
The page points to your code: the line that panicked, or the method
that returned the error (a returned error carries no stack, so its own
line is gone). `live.Frame(err)` gives that location.

In a go.laravel.com app a live error goes through the framework, as a
handler's does: the app's logger and `Errors.Report` get it, the
visitor sees `web.PublicMessage`, a `web.Errorf(403, …)` or a not found
opens the app's error view over the page, and in debug mode a server
error opens the framework's debug page. An error that redirects (a
`web.Responder`) sends the browser on. A page whose `Mount` fails
answers with the framework's error page.

An error in a template opens the debug page at the template that has it:
its file and line, the code around it with that line marked, and what is
wrong. That covers a template that doesn't parse, a check of live's own,
and a method or helper that fails while a page or a later update draws.
The line is the one in your file, also inside slots, `<DataTable>` cells
and after component tags (with `Config.Dev`, as in every development
setup). `{{old 'name'}}` says "a template's text takes double quotes or
backticks".

To show errors your own way, cancel the `lv:error` event; restyle the
defaults with `.lv-toast` and `.lv-error-page`:

```js
document.addEventListener("lv:error", (e) => {
	e.preventDefault()
	notify(e.detail, e.status) // e.page: the error page's address, if any
})
```

An island or component script that throws (on mount, in a render, in
a hook) shows the same way under `Config.Dev`: a debug page over the
page with the error, the lines around it in your `.vue`/`.jsx` file
(read through Vite's source map) and the stack, instead of a blank where
the island should be. Outside development it is logged, and `lv:error`
fires with `e.script` naming the island.

A live root has the class `lv-error` until its next action succeeds,
and `lv-offline` (with a `.lv-offline-banner` saying "Reconnecting…")
while its connection is down.

## Events

```html
<button @click="Add(1)">+1</button>
<button @click="Delete(row.ID)">Delete</button>        <!-- inside a :for -->
<form @submit="Save">…</form>                          <!-- sends the form's fields -->
<input name="q" @input.debounce.300ms="Search">        <!-- sends the field's value -->
<input name="title" @keydown.enter="Add">
<button @click="js.toggle('#menu')">Menu</button>      <!-- no round trip -->
```

```go
func (p *Page) Delete(ctx context.Context, id int) error           { … }
func (p *Page) Save(ctx context.Context, f struct{ Title string }) error { … }
```

- A handler is an exported method the template names. It takes what it
  needs: `func()`, `func(id int) error`, `func(in Form)`. A
  `ctx context.Context`, or in a go.laravel.com app a `r *web.Request`,
  comes first and is passed for you.
- It returns nothing, an error or, in a go.laravel.com app, a
  `*web.Response`; see [Laravel responses](#laravel-responses).
- **What the browser may call.** A method the page's or component's own
  template names (or that of a component in it that only draws), and one
  whose first argument is a context or the request. Any other exported
  method stays the server's. `Config.StrictHandlers` closes the second
  kind too, unless some template names it.
- `lv-handles="Done"` on the root element names a handler the template
  doesn't show, called by a script in another file (`push("Done")`).
- `Handler(args)` passes arguments by position. Each argument is a
  template expression, evaluated when the page renders (`.ID`, `1`,
  `'text'`).
- Without `(…)`, a form sends its fields and an input sends its value.
  They bind to a struct argument by field name, or by a `live:"key"` tag.
- A missing handler or a wrong argument count fails when the page is
  registered, with the file, the line and a did-you-mean.
- The data can name the handler: `@click="{{.Action}}"` or
  `@click="{{.Action}}(.ID)"`, for a menu built from a list. Such a name
  is checked when the event comes, not at load.
- Any exported handler method can be called by a crafted message, even
  one no template names. Set `Config.StrictHandlers` and the browser
  reaches only the handlers a template, page script or component script
  names, plus `Config.Handlers` (for hand-written JS, or names the data
  gives). Without it, `Dev` logs the first call of a handler nothing
  names.
- A struct argument takes every exported field the message names except
  one tagged `live:"-"` or `json:"-"`. Bind a form to a struct of only
  the fields it may set, not to a model with `Admin` or `OwnerID`.

To bind an input to a field in both directions, use `bind:`. The field
needs the `live:"client"` tag, because it marks the field as writable
from the browser:

```html
<input bind:value.debounce.150ms="Query">
<input type="checkbox" bind:checked="ActiveOnly">
```

```go
type Search struct {
	Query      string `live:"client"`
	ActiveOnly bool   `live:"client"`
}
```

### Middleware

Code that runs around every event (audit, timing, authorization) is
middleware, as in net/http:

```go
func audit(next live.HandlerFunc) live.HandlerFunc {
	return func(ctx context.Context, e live.Event) error {
		start := time.Now()
		err := next(ctx, e)
		slog.Info("live event", "handler", e.Name, "took", time.Since(start), "err", err)
		return err
	}
}

lv, _ := live.New(live.Config{Middleware: []func(live.HandlerFunc) live.HandlerFunc{audit}})
```

- `live.Event` has the `Page`, the `Target` whose handler runs (the page
  or a live component), the handler's `Name` and its `Args`. Bound fields
  arrive as `$set`, as-you-type checks as `$validate`.
- Returning an error without calling `next` refuses the event; the
  browser shows it as a failed handler. The first middleware is the
  outermost.

### Forms

A handler whose argument has a `Rules()` method, the form a framework
route validates with `r.Validate`, gets it validated before it runs:

```go
type LevelForm struct {
	Name  string `json:"name"`
	Level int64  `json:"level"`
}

func (f *LevelForm) Rules() validation.Rules {
	return validation.For(f, rule.Field(&f.Name, rule.Required), rule.Field(&f.Level, rule.Required))
}

func (p *Levels) Save(ctx context.Context, f LevelForm) error { … }
```

```html
<form @submit="Save">
  <input name="name"> {{error "name"}}
  <input name="level" type="number"> {{error "level"}}
</form>
```

- An invalid form doesn't reach the handler. `{{error "name"}}` is the
  field's first message, `{{(errors).Messages "name"}}` all of them, and
  the inputs of failing names get `aria-invalid`.
- A component reads them too: a field component calls `error(Name)` in
  its template, so `<Input name="email">` shows its own error with no
  prop passed (`error(Name, "bag")` for a named form's errors).
- A field edited after it failed looks fixed at once: the client drops
  its `aria-invalid`, marks it `data-lv-edited` (style on that) and hides
  the `role="alert"` element its `aria-describedby` names, until a reply
  names the field again. A submit that comes back with errors moves the
  focus to the form's first invalid field, unless the user is in one.
- Fields bind by their `json` name, as `r.Validate` binds them; a value
  that doesn't convert (`abc` for a number) fails its field.
- In a go.laravel.com app the framework's validator runs, so messages,
  `Rules(r)` and `Authorize(r)` work as in a route. Elsewhere, set
  `Config.Validate`.
- A handler reports what it finds itself with
  `return live.Invalid("name", "Already taken.")`.
- Errors are kept per handler: `{{error "name" "Save"}}` reads one form's
  when a page has several. Use distinct handlers or named error bags
  when forms share field names.
- Closing a dialog, resetting a form, hiding it with `hidden`, or removing
  it from the page clears its validation feedback. Reopening starts clean.
  This works with JavaScript and Go. Dismissing errors does not reset
  application data. Use a reset button to restore native input defaults.
- When reusing a mounted form for a different record, give it a record-specific
  ID such as `id="edit-{{ ID }}"`. If the same form stays mounted and
  visible, call `live.ResetErrors(ctx, "Save")` when starting a new edit.
  With no names, `live.ResetErrors(ctx)` clears every bag.
- `validate="blur"` on the form checks each field as the user leaves it
  (`validate="input"`: as they type), without calling the handler.
- From an island, `live.call("Save", data)` resolves with
  `{ok, errors, error}`.

### A component that is its form

Give the component itself the `Rules()` (or `Authorize(r)`), and its
fields are the form's. The handler takes no form: by the time it runs,
the component is authorized, valid and filled in.

```go
type LevelForm struct {
	live.Component
	ID    int64
	Name  string
	Level int64
}

func (f *LevelForm) Rules() validation.Rules {
	return validation.For(f,
		rule.Field(&f.Name, rule.Required, model.Unique[models.Level]("name").Ignore(f.ID)),
		rule.Field(&f.Level, rule.Required, rule.Min(1)))
}

func (f *LevelForm) Save(r *web.Request) *web.Response {
	if err := save(r, f.ID, f.Name, f.Level); err != nil {
		return web.Fail(err)
	}
	return web.Back().With("status", "Level saved.")
}
```

```html
<!-- level_form.html -->
<form id="level" @submit="Save">
  <Input v-model="Name" label="Name" />
  <Input v-model="Level" type="number" label="Level" />
</form>
```

```html
<!-- the page -->
<Dialog :open="open" close-on-save>
  <slot:title>{{ editing.id ? "Edit" : "Add" }} level</slot:title>
  <LevelForm v-bind="editing" />
</Dialog>
```

- **An input shows what you write**, and nothing by itself. Three ways:

  | | Shows |
  |---|---|
  | `<Input v-model="Name" />` | the field, or what was typed when the last save failed; the input's `name` is the field's |
  | `<Input name="name" value="{{old "name" .Name}}" />` | the same, as in any Laravel form; so do `<textarea>{{old …}}</textarea>`, `{{if selected "kind" "a" .Kind}} selected{{end}}` and `{{if checked "active" 1 .Active}} checked{{end}}` |
  | `<Input name="name" :value="Name" />` | the field |

- **`v-model`** works on inputs, checkboxes (a `bool`, or a list by `value`),
  radio buttons, textareas and the ui kit's fields. The name it gives is the
  field's json name, else as `region_id` of `RegionID`; an input's own
  `name` wins. A field that doesn't exist fails as the templates load, with
  a did-you-mean. A password shows nothing. Mark a plain `<select>`'s
  options with `selected`.
- **A zero shows as `0`**, a nil pointer as nothing: use `*int64` for a
  number that starts empty (`ref({ level: null })`). In a list of choices
  (`<Combobox v-model="RegionID">`) an id of 0 is none chosen.
- What a failed save sent is kept until the next save, the dialog closes or
  the form gets another record; never a password.
- **`live vet`** lists the inputs of a record's form that are for a field and
  don't show it: they'd open empty, and a save would clear the field.
- **A submit sets fields by the inputs' names**, whatever the case, dashes
  and underscores: only those the form has an input for, and never one
  tagged `live:"-"`. `ID` above has none, so a submit can't change it. A
  prop that came from a page script's ref is still the browser's word:
  check in `Authorize` which records the user may change.
- `Authorize` and `Rules` run on a filled copy. When they fail, the
  errors show and the component is as it was.
- `Mount` runs when the form appears and `Update` when its props change,
  as in any component. While the caller passes the same props, a redraw of
  the page around the form keeps what it holds.
- **`v-bind`** on a component passes a ref, a map or a struct as props, by
  name; those the tag gives itself win.
- **`close-on-save`** on `Dialog` closes it when the handler of a form
  component in it succeeds: no error, no failing field.
- A handler that takes a form (`Save(in LevelInput)`) works as before, and
  suits a component with several forms.

### Submit a component form over HTTP

Add `method="post"` to a form with a named Go handler and no application
action. The form can save while the WebSocket reconnects. Other events and
server pushes keep using the page's transport.

```html
<form @submit="Save" method="post" novalidate>
  <input name="name" aria-describedby="name-error">
  <span id="name-error" role="alert">{{error "name" "Save"}}</span>
  <button type="submit">Save</button>
</form>
```

Keep the same handler.
The rendered action identifies the form and component. LiveView runs the
page middleware, event guards and validation, then applies the HTTP reply
directly. No extra route or completion event is needed. Plain
`@submit="Save"` keeps using the page's transport. Forms with application
actions follow the route flow below.

Each submission consumes its rendered action. A retry of the most recent
action returns its previous result. Older actions expire. After a connection
error, check whether the change was saved before submitting again. LiveView
does not automatically replay an uncertain save. For editors in lists, key
the live component by record so removing a record retires its form.

With JavaScript disabled, an initially visible form posts normally. Success
redirects to the page or the handler's navigation target. Validation returns
a page with errors and escaped old input. Passwords, hidden fields and files
are never repopulated from the submission. A missing session requires a
reload. Provide a separate accessible entry point for a JavaScript-only dialog.

For file inputs, add `enctype="multipart/form-data"` and read
`live.FormFiles(ctx, "photo")` during the handler. Copy files you need to
keep before the handler returns. The default file limit is 10 MiB. The
whole request is bounded by the file limit plus `Config.MaxMessage`.
Existing `bind:file` uploads also work.

### Forms that post to a route

A form can be the form a Laravel app already writes: an `action`, the
method you mean, and the route validating with `r.Validate` and
redirecting back with a flash. It works without JavaScript; with it,
liveview posts it in the background and acts on the route's real answer.

```html
<p :if='session("status") != nil' role="status">{{ session("status") }}</p>

<Dialog :open="FormOpen">
  <form id="product-form" novalidate
        :action='Editing.ID != 0 ? route("products.update", "product", Editing.ID) : route("products.store")'
        :method='Editing.ID != 0 ? "put" : "post"'>
    <Input name="name" label="Name" :value="Editing.Name" />
  </form>
  <slot:footer><Button type="submit" form="product-form">Save</Button></slot:footer>
</Dialog>
```

```go
func Store(r *web.Request) *web.Response {
	in, err := r.Validate[ProductForm]()
	if err != nil {
		return web.Fail(err) // 422 with errors; without JS, back with errors and old input
	}
	// … save
	return web.Back().With("status", in.Name+" added.")
}
```

The page needs no save handler: `Edit(id)` only picks the row and opens
the dialog. The route redirects back, so the page refreshes in place: the
rows load again, `FormOpen` is false again (the dialog closes), and the
flash shows.

**Which forms.** Every `<form>` in a page's, component's or layout's
template whose `method` is `post`, `put`, `patch` or `delete`, or that
has an `action` (or `lv-action`) and no method. These stay the browser's:

| Form | What happens |
|---|---|
| `method="get"` | a navigation, live where the page supports it |
| `@submit="…"` | the page's handler, as before |
| `target="…"` | the browser posts it |
| `action` on another site | the browser posts it, with no token added |
| `lv-native` | the browser posts it, reloading the page; it keeps `_method` and the token |

**Checking routes.** After Laravel registers the web and API routes,
LiveView checks literal paths such as `action="/products/42"` against
the route patterns and the form's effective method. A typo reports the
template, line and a nearby route when available. A relative action such
as `action="save"` is checked when its page URL is known. An expression such as
`:action='route("products.update", "id", ID)'` resolves at render time.
Outside Laravel, supply the route patterns with
`lv.SetFormRoutes(map[string][]string{"/products/{id}": {"PUT"}})`
after registering routes and check the returned error.

**The method.** A browser reads `method="put"` as GET, so the form
becomes `method="post"` with `<input type="hidden" name="_method"
value="PUT">`, which Laravel reads as PUT, with or without JavaScript.
`:method="…"` does the same with the value it renders. A form with a
method and a `_method` field of its own fails at load, since the two
could disagree. `method` takes get, post, put, patch or delete;
anything else fails at load.

**CSRF.** When the app has `csrfToken` (livelaravel does), a form that
posts gets `<input type="hidden" name="_token">`, unless it has a
`_token` field (or `{{csrfField}}`) already, its action is another
site's, or its `:method` renders as GET (the token would end up in the
address). The background post also sends `X-XSRF-TOKEN` from the
`XSRF-TOKEN` cookie. If the token was renewed (a sign-in or sign-out in
another tab) and Laravel refuses it, the post is tried once more with
the cookie's; failing again, the page shows "This page has expired" with
a Reload button.

**The post.** The body is URL-encoded, or multipart for
`enctype="multipart/form-data"` (its progress as `data-progress`,
0 to 100, on the form), with the form's fields and the submit button's
name and value. While it posts the form has `aria-busy` and
`data-loading`, and a second submit is ignored. The browser's own checks
(`required`, `type="email"`) still stop a submit unless the form has
`novalidate`; write it when the route's messages should show instead.

Run `live vet ./...` to list forms that now post in the background
and to find required fields where `novalidate` would let the server
supply the validation messages. These hints do not fail the build.

`Config.MaxUpload` sets a per-file limit in bytes for background multipart
posts. For example, `MaxUpload: 5 << 20` allows each file up to 5 MiB.
Zero disables the browser check. Enforce the limit on the server as well.

**Pages without a live connection.** A stateless `live.Component` page
posts with `Accept: text/html` and no live form or session headers.
Laravel redirects normally, flashing errors and old input when validation
fails. The browser applies the returned HTML in place, keeping scroll and
focus. It uses the first response after the redirect so that a second GET
cannot consume the flash. A stateless page cannot declare `lv-success`
or `lv-error`, unless its template has another event or a page script.

**The answer on a connected page is signed.** livelaravel's middleware on the web routes
handles a request carrying `X-Live-Form`: a redirect becomes
`200 {"redirect": url}`, what the route flashed moves into the answer
(so a later page load doesn't show it again), and the response gets
`X-Live-Receipt`, an HMAC (keyed from `APP_KEY`) over the live session,
the form, a one-time nonce, the route, the status, the redirect, the
flash and a hash of the body. The page verifies it (signature, session,
age of at most two minutes, unused nonce, body) before it acts, so the
browser can't run `lv-success` with no post behind it, nor show errors
the server never named.

| The route answers | With `lv-success` / `lv-error` | Without |
|---|---|---|
| a redirect to the same page | `lv-success` runs | the page refreshes in place, the flash in `session("status")` |
| a redirect to another page | `lv-success` runs | a live navigation there |
| 2xx without a redirect | `lv-success` runs | the form's errors clear |
| 422 | the errors show on the fields; `lv-error` runs | the errors show on the fields |
| 403, 404, 5xx | `lv-error` runs | a toast with the response's `message` |
| a file (`Content-Disposition: attachment`) | saved as a download | saved as a download |

The handlers take the route's answer, or nothing:

```go
func (p *Orders) Saved(ctx context.Context, res live.Response) error {
	var created struct{ ID int64 }
	if res.JSON(&created) == nil {
		return p.Open(ctx, created.ID)
	}
	return nil
}
// live.Response: Status, Route, Redirect, Errors, Flash(key), Body(), JSON(&v)
```

A handler named only by `lv-success` or `lv-error` runs on a verified
receipt alone: called by name, as a crafted event, it's refused like a
handler the page doesn't have.

- A form's errors are kept under its `name`, else its route's name,
  else its action's path. `error("email")` reads the form submitted
  last; `error("email", "products.update")` picks one.
- `lv-action="orders.store"` is short for
  `action="{{route "orders.store"}}" method="post"`; it needs a `route`
  function (livelaravel has one), and on another tag, or with a value
  that isn't a route's name, it fails at load.
- Outside livelaravel, put `Engine.Forms` in front of the app's routes:
  `http.ListenAndServe(":8080", lv.Forms(mux))`. It signs the same way,
  without the flash. Several processes behind one address need a shared
  `Config.FormKey` (livelaravel derives one from `APP_KEY`).
- Without JavaScript every such form is already valid: an action,
  `method="post"`, `_method`, `_token`. It posts in full, and Laravel's
  redirect back shows the flash, the errors and the old input.

### Rows

A list of rows is a slice in the form, and adding a row is `append`:

```go
type OrderForm struct {
	Items []LineItem `json:"items"`
}

type Order struct{ Form OrderForm `live:"client"` }

func (p *Order) AddItem(ctx context.Context) error {
	p.Form.Items = append(p.Form.Items, LineItem{})
	return nil
}

func (p *Order) RemoveItem(ctx context.Context, i int) error {
	p.Form.Items = slices.Delete(p.Form.Items, i, i+1)
	return nil
}
```

```html
{{range $i, $it := .Form.Items}}
  <input bind:value="Form.Items[$i].Name"> {{error (printf "items.%d.name" $i)}}
  <button @click="RemoveItem($i)">Remove</button>
{{end}}
<button @click="AddItem">Add a row</button>
```

- `bind:value` takes a path into a `live:"client"` field, its indexes
  the template's variables. A path that doesn't fit the struct is an
  error when templates load, with a did-you-mean; the browser can't
  write past a slice's end.
- A submitted form names rows `items[0].name` (or `items.0.name`,
  `items[0][name]`) and binds them into the slice. A row's struct may
  have its own `Rules()`; its errors are keyed `items.0.name`, and the
  input gets `aria-invalid`.

### Uploads

A `live.Upload` field takes the files an input with `bind:file` picks,
as the user picks them:

```go
type Profile struct {
	Photo live.Upload `accept:"image/*" max:"5MB"`
}

func (p *Profile) Save(ctx context.Context) error {
	if f := p.Photo.File(); f != nil {
		return f.SaveAs("storage/avatars/" + f.Name)
	}
	return nil
}
```

```html
<input type="file" accept="image/*" bind:file="Photo">
<progress lv-progress="Photo"></progress>
{{ Photo.Error }}
<img :if="Photo.File != nil" src="{{ Photo.File.URL }}" alt="{{ Photo.File.Name }}">
<button @click="Save">Save</button>
```

- The field's type is what makes it writable from the browser: no
  `live:"client"` tag. Each file streams to a temporary file, removed
  when the field lets it go (`Clear`, `Remove(i)`, a new file) or the
  session ends; keep one with `SaveAs` or read it with `Open`.
- `accept` lists extensions (`.pdf`) and types (`image/*`,
  `image/png`), checked against the file's contents, not its name's
  claim. `max` is one file's size (10MB when empty). `files:"3"` holds
  up to three (add `multiple` to the input); with one, a new file
  replaces the old. A refused file leaves its reason in `Error`.
- `File` has `Name`, `Size`, `Type` (from the contents) and, for
  images, `URL`: a preview only the uploading page can load.
- `lv-progress="Photo"` sets a `<progress>`'s value, or `data-progress`
  and `--lv-progress` on any element; `lv-loading="Photo"` shows while
  it uploads.

`bind:file` on any other element makes it a drop zone: files dropped on
it upload to the field. While files are dragged over it, it has the
`lv-drag-over` class.

```html
<div class="dropzone" bind:file="Photo">Drop a photo here</div>
```

To send files straight to storage such as S3, tag the field
`upload:"direct"` and sign URLs with `Config.Presign`:

```go
type Profile struct {
	Photo live.Upload `upload:"direct" accept:"image/*" max:"20MB"`
}

live.Config{
	Presign: func(ctx context.Context, f live.FileInfo) (live.Presigned, error) {
		key := "avatars/" + f.ID + path.Ext(f.Name)
		// your storage client; sign Content-Type and Content-Length
		url, err := presignPut(ctx, key, f.Type, f.Size)
		return live.Presigned{URL: url, Key: key, Headers: map[string]string{"Content-Type": f.Type}}, err
	},
	StatUpload: func(ctx context.Context, key string) (live.Stored, error) {
		h, err := headObject(ctx, key)
		return live.Stored{Size: h.ContentLength, Type: h.ContentType}, err
	},
	DeleteUpload: deleteObject,
}
```

- The browser asks the server, which checks `accept` and `max` against
  the file's name, type and size and calls `Presign`; then it sends the
  file to `URL` (`Method`, PUT when empty, with `Headers`) and tells the
  server it is there. The field's `File().Key` is where it went.
- What the browser says of the file is only its word. Sign `f.Type` and
  `f.Size` into the URL (an S3 presigned PUT's Content-Type and
  Content-Length; a POST policy's `content-length-range` up to `f.Max`)
  so storage takes no other file. A field that accepts the file by
  extension alone (`accept:".png"`) gets the type the extension names,
  not the browser's, and when `Headers` has no Content-Type the browser
  is told to send `f.Type`.
- Build the key from `f.ID`, random and the server's, not from `f.Name`:
  a user's name can collide with another's or name a path.
- With `StatUpload`, the server asks storage what arrived once the
  browser says it's done; a file whose size or type isn't what was
  signed, or that is over `max`, is refused with the reason in `Error`
  and passed to `DeleteUpload`, as is a file over the field's `files`
  count. Without `StatUpload`, `File().Size` and `Type` are what the
  browser said, and `Config.Dev` warns when the engine starts.
- The token the browser finishes with was issued to its session, for
  that component's field, and is good once. It lasts an hour, and a
  session has at most 32 waiting: one more fails with "Too many uploads
  at once." A finish after that answers "the upload expired; try again".
- The file never reaches the server, so `Open` and `SaveAs` return an
  error; serve it with `Content-Disposition: attachment` or from another
  domain, since its contents are the user's.
- A field tagged `upload:"direct"` with no `Config.Presign` fails when
  the page is registered.

### Laravel responses

In a go.laravel.com app a handler can return a `*web.Response`, and the
live page does what the response says:

```go
func (f *LevelForm) Save(r *web.Request, in Form) *web.Response {
	row := models.Level{Name: in.Name}
	if err := model.Create(r, &row); err != nil {
		return web.Fail(err)
	}
	return web.Back().With("status", "Level added.")
}
```

| Returned | The live page |
|---|---|
| `web.RedirectRoute(…)`, `web.Redirect(…)` to the same page | moves the address and runs `HandleParams` |
| the same, to another page | goes there, without a full load when it is a live page |
| `web.Back()` | stays, runs `HandleParams` again and draws the page |
| `.With("status", …)` | says it: where the page draws `{{ session("status") }}`, until its next event, else in a toast (the kit's `Toaster`, when the layout has one) |
| `web.Invalid(field, …)`, `web.InvalidErrors(…)` | shows the messages under the form's fields |
| `web.Fail(err)`, `web.Abort(403)` | shows the error as a returned one |
| `web.NoContent()`, `nil` | draws what changed |

`web.Back()` is the page the event came from, and refreshes it in the
same round trip. A response with content (a page, JSON, a file) or a
cookie is an error: link to a route that answers with it.

## Go syntax in templates

An action, a `:prop` value or an event's arguments can be written as a Go
expression, with the template's data in scope by bare name, as a Vue
template's are:

```html
<h2>{{ if Dialog.Mode == "add" }}Add{{ else }}Edit {{ Table.Noun }}{{ end }}</h2>
{{ for i, row := range Table.Rows }}
  <tr class="{{ i%2 == 0 ? "bg-muted" : "" }}">
    <td>{{ row.Name }}</td>
    <td>{{ if CanEdit(row) && Table.Can.Delete }}…{{ end }}</td>
    <td><a href="{{ route("posts.show", "post", row.ID) }}">{{ icon("view", "") }}</a></td>
    <td><button @click="Remove(row.ID)">Delete</button></td>
  </tr>
{{ end }}
<LiveForm dialog :open="DialogOpen" :form="Dialog.Form" />
```

- **Names.** An exported name (`Title`, `CanEdit(row)`) is a field or
  method of the data. A lowercase name is a variable from `for`, `with`
  or `:=`, or else a template function (`route`, `icon`, `printf`,
  `len`). Inside a loop the data stays in scope, so there's no `$.`.
- **Operators.** `== != < <= > >=`, `&& || !` (short-circuiting),
  `+ - * / %` (and `+` joins strings), `x[k]`, `x[a:b]`, calls with
  arguments, and `x | printf("%q")` as the template language's pipe.
  `a ? b : c` is the one addition to Go: as a whole action it draws one
  side only, so `{{ Note != nil ? *Note : "none" }}` is safe; inside an
  expression or a prop both sides are computed.
- **Statements.** `{{ if … }}`, `{{ else if … }}`, `{{ else }}`,
  `{{ end }}`, `{{ with v := … }}`, `{{ x := … }}`, `{{ x = … }}` and
  loops: `for i, v := range x`, `for _, v := range x`, `for range x`.
  As in Go, `for i := range x` gives the index of a slice or map and the
  value of an int or an iterator.
- **State.** A `live.State` field reads as its value: `{{ if DialogOpen }}`.
- **Checked as the templates load.** With `Config.Dev` every name is
  checked against the struct, and loop variables against the element
  type: `gs_card.html:2: GsCard has no field or method Titel (did you
  mean Title?)`, shown on the page that draws it (see the field check
  under Components).
- **In the editor.** `live lsp` completes, hovers, jumps to and checks
  Go syntax as it does the template language: a bare name as the
  struct's field or method, `row.` as the loop element's, the variables
  in scope, and a call's signature (`CanEdit(` shows `r crud.Row`),
  in actions, `:prop` values and an event's arguments. The app's own
  functions (`template.FuncMap{"icon": components.Icon}`) complete and
  hover too, and `Config.Choices` gives the strings an argument takes,
  completed inside the string: `Choices: map[string]func() []string{"icon":
  components.IconNames}` offers the icon names in `icon("…")`. With
  `Config.Dev` the engine writes them to `.live/choices.json`, so they
  appear once the app has run in development.
- **Map literals.** `{"wide": Wide, SpanClass: Columns}` is a map, as
  `:class` takes; it is `dict` underneath.
- **Not supported:** function literals, other composite literals, type
  assertions and assignments to fields. Compute those in Go, in a method.

The template language works as before and both can be mixed in a file:
what starts with `.` or `$`, or isn't a Go expression (`{{icon "x" ""}}`,
`{{eq .A 1}}`), is read as the template language. Go syntax is rewritten
into it as the templates load, so rendering, escaping and change tracking
are the same.

A component's children and slots read the variables around its tag, in
either syntax: `{{ for _, r := range Rows }}<Card>{{ r.Name }}</Card>{{ end }}`.

HTML comments are dropped as the templates load, as Vue's compiler drops
them: markup commented out with `<!-- -->` is inert, its tags, `:props`,
`@events` and `{{ }}` never compiled or run, and the page doesn't get the
comment. A `<!--` inside `<script>`, `<style>`, `<textarea>`, `<title>` or
a `{{ }}` action is text, and stays. `{{/* … */}}` is a note the
template keeps to itself, as before.

### Bound attributes

On a plain element, `:name` sets an attribute from an expression, `:class`
adds classes to the element's own, and `v-bind` spreads a map of
attributes, as in a Vue template:

```html
<input type="file" :id="ID" :name="Input" class="form-file" :accept="Accept"
  :disabled="Hidden" :aria-invalid="Error != ''" :aria-describedby="Described">
<div class="form-field" :class='{"sm:col-span-2": Layout == "grid" && Wide, SpanClass: Layout == "columns"}'>
<textarea v-bind="Control()" class="form-input"></textarea>
```

- **Values.** `false`, `nil` or `""` leaves the attribute out. `true`
  writes a boolean attribute (`disabled`, `checked`, `hidden`, `open`…)
  bare and any other as `"true"`; to write `"false"`, say so:
  `:aria-expanded='Open ? "true" : "false"'`. Anything else is the value,
  escaped for where it stands: a URL in `:href` is checked as
  `html/template` checks one. A `live.State` binds as its value.
- **`:class`** takes a string, a list, or a map of class to condition (its
  true ones, by name), and merges into `class`.
- **`v-bind`** takes a map of names to values (`live.Attrs`,
  `map[string]any`), each by the same rules; a URL attribute is checked,
  and an `on…` attribute is an error.
- **Strings.** Inside a `"…"` value, `'text'` is a string, as in Vue:
  `:aria-invalid="Error != ''"`.
- **Not on component tags.** There `:name` is still a prop; slot and
  island tags keep theirs too. Bind an event with `@click`, not
  `:onclick` (an error as the templates load).

### Conditions on tags

`:if`, `:else-if` and `:else` draw a tag only when a condition holds, as
Vue's `v-if`, `v-else-if` and `v-else`. They go on any tag: an element,
a component, a slot tag, or a `<template>`, which draws only its children.

```html
<p :if='Notice != ""' role="status">{{ Notice }}</p>
<p :else-if="Busy">Saving…</p>
<p :else>Ready.</p>

<template :if="Busy"><Spinner /> Saving…</template>

<LiveForm dialog :open="FormOpen" @success="Saved">
  <slot:title :if='Mode == "edit"'>Edit level</slot:title>
  <slot:title :else>Add level</slot:title>
</LiveForm>

<DataTable :rows="Rows" :query="Query" :total="Total" @query="Load">
  <slot:column key="name" label="Name" as="r">{{ r.Name }}</slot:column>
  <slot:column key="actions" as="r" :if='can("change_level")'>…</slot:column>
</DataTable>
```

- **Chains.** `:else-if` and `:else` go on the next sibling tag; spaces
  and comments between are fine. One tag of the chain is drawn. An
  `:else` or `:else-if` with no `:if` before it is an error as the
  templates load.
- **Slots.** A false `:if` on a slot tag leaves the slot out, as when it
  isn't written: the component's default shows, and `Given` is false. A
  slot chain's tags are one slot's (`<slot:title :if>`,
  `<slot:title :else>`); on a repeated slot (`<slot:column>`), each
  `:if` adds or leaves out its own row.
- **Values.** A Go expression in the template's scope, as a `:prop`'s.
  On a slot tag it is the caller's: the slot's own value (`as="r"`)
  isn't in scope yet.
- **Not props.** A component can't have a prop named `if`, `else` or
  `else-if` (nor a repeated slot's rows a field of those names): the
  templates don't load.
- `{{ if }}` still works, but not around a slot tag: to choose a slot,
  put `:if` on the slot tag.

### Loops on tags

`:for` repeats a tag for each item of a slice, map, int, func or
channel, written as a Go `range`. `<template :for>` repeats only its
children.

```html
<ul>
  <li :for="i, row := range Rows" :key="row.ID">{{ i }}. {{ row.Name }}</li>
</ul>

<dl>
  <template :for="_, g := range Groups"><dt>{{ g.Name }}</dt><dd>{{ g.Note }}</dd></template>
</dl>

<DataTable :rows="Rows" @query="Load">
  <slot:column :for="_, c := range Columns" :label="c.Label" as="r">{{ index r c.Key }}</slot:column>
</DataTable>
```

- **Variables.** As in a Go `range` and the template's `{{ for }}`:
  `i, row := range Rows`, `_, row := range Rows`, `range 3`. With one
  variable, a slice gives its index. They are in scope on the tag's
  attributes and inside it.
- **A loop or an attribute.** `:for` is a loop when its value is one.
  Otherwise it is the bound `for` attribute: `<label :for="ID">` sets
  `for` as before.
- **Keys.** `:key` on a repeated element is written as its `key`
  attribute, which updates match list items by. A live component in a
  `:for` needs a `key`, as in a `{{ for }}`.
- **With `:if`.** As in Vue 3, an `:if` on the same tag is read first,
  once, outside the loop: it can't read the loop's variables (an error as
  the templates load). To test each item, put the `:for` on a
  `<template>` and the `:if` on the tag inside it.
- **Slot tags.** On a repeated slot (`<slot:column>`), each item is one
  row, with the tag's attributes read for that item. The content reads
  the loop's variables and the slot's own value (`as`). A slot tag takes
  `:for` or `:if`, not both; to leave rows out, filter the list in Go.

## Components

A component is a Go struct plus a template with the same name. Its
exported fields are its props.

```go
type Button struct {
	live.Component
	Variant  string `default:"secondary"`
	Children live.Node
}

var _ = live.Register[Button]() // optional with the live command
```

```html
<!-- button.html, beside the Button struct -->
<button class="btn btn-{{ Variant }}" type="button">{{ Children }}</button>
```

```html
<!-- counter.html -->
<script setup>
  import Card from "./components/card"
  import Button from "./components/button"
</script>

<Card :title="Title">
  <Button variant="primary" class="sm" @click="Add(1)">+1</Button>
  <slot:footer>Updated {{ When }}</slot:footer>
</Card>
```

- A template imports each component it uses, by the path of its template
  without `.html`: relative (`./card`), or from the app's root, the
  folder of `go.mod` (`@/handlers/components/card`). `<Button>` then exists in that file only, so a file's
  imports list what it depends on.
- Several components of one folder come in one import, in braces:
  `import { PageHeader, EmptyState } from "@/handlers/components"` is
  `page_header.html` and `empty_state.html` there. Braces from a path
  that isn't a folder of templates, or with a lowercase name
  (`import { a } from "./util"`), stay the script's.
- The import's name is the struct's name: `CartItem` for `cart_item.html`.
  A component may use its own tag without importing itself.
- A component of a Go package, such as liveview's ui kit or another
  module's, is imported by its package and its name:
  `import Dialog from "live/ui"`. `live/` is short for liveview's module
  (`github.com/liveforge/laravel-go-liveview/ui` is the same package), as
  `@/` is for the app's root; another module is named in full
  (`github.com/acme/kit/charts`). `github.com/liveforge/liveui/components`,
  where the kit was once a module of its own, reads as `live/ui` for now.
  Several of one package's components come in one import, in braces:
  `import { Row, Col, Card } from "live/ui"`,
  on one line or one name per line as Vue writes it.
  Braces take a package of components only, at a path of at least
  host/owner/repo, or `live/…`; any other (`import { ref } from "vue"`) stays the
  script's. The app imports the package somewhere (a blank import, or
  the kit's package in `bootstrap/app.go`) so it registers. When the app
  has a `Dialog` of its own, the kit's is imported with its module's name
  in front, `live` for liveview's: `import LiveDialog from "live/ui"`,
  or `import { LiveDialog }`.
  See [Component kits](#component-kits).
- A whole folder or package comes under a lowercase name, its components
  written as `<name.Component>`:
  `import ui from "live/ui"` is
  `<ui.Card>`, `<ui.Badge>`; `import shared from "@/handlers/components"`
  is `<shared.PageHeader>`. A name the folder lacks fails, with its list.
- Props are kebab case, so `MaxLen` is `max-len`. A plain attribute is a
  string converted to the field's type (`id="row-{{.ID}}"`). A `:`
  attribute is a template expression in the caller (`:title=".Title"`).
- `Children live.Node` receives the tag's children. Any other `live.Node`
  field is a named slot (`Footer` is `<slot:footer>`; `<x-slot:footer>`
  works too). A slot tag with nothing inside closes itself:
  `<slot:col label="ID" />`.
- A slot tag is the nearest component tag's around it, as in Vue. A
  component inside another one, in its children or in one of its slots,
  takes its own slot tags with it:

  ```html
  <Card title="Orders">
    <DataTable :rows="Rows">
      <slot:column label="ID" as="o">#{{ o.ID }}</slot:column>  <!-- DataTable's -->
    </DataTable>
    <slot:footer>Updated {{ When }}</slot:footer>                <!-- Card's -->
  </Card>
  ```
- Slot contents are drawn when the component shows them, so a slot under
  an `{{if}}` that is false may read what is only there when it is shown.
  A live component, or one with a `Mount` or `Update` hook or whose
  template calls a method of its own, gets its slots drawn up front.
- Other attributes, such as `class` or `@click`, fall through to the
  component's root element, or on to the component at its root (see
  [A component as the root](#a-component-as-the-root)).
- Mistakes fail when templates load, with the file, the line and a
  did-you-mean. That covers a tag without its import, an unused import,
  unknown props and slots, and missing required props.

### Go helpers

A template imports a Go package's exported functions, constants and
variables the same way, and uses them in its actions, `:prop` values and
event arguments. They exist in that file only, so global template
functions (`route`, `can`, `feature`) stay few.

```html
<script setup>
  import { Commas, Tone } from "@/handlers/shared"
  import format from "@/handlers/format"
</script>

<td>{{ Commas(Total) }}</td>
<td>{{ format.Date(row.Created) }}</td>
<Badge :tone="Tone.Success">Paid</Badge>
```

- In braces, each name is one helper; under a lowercase name, the whole
  package is there as `format.X`. The path is the package's: `@/`, `./`
  or `../` for the app's own, a Go import path for another module's.
  A name in braces may be a component or a helper of the same package.
- A helper is an exported function that isn't generic and returns a
  value, or a value and an error (the error stops the render, as a
  method's does); an exported variable (read when the template runs); or
  a typed constant. A constant named after its type, `ToneSuccess` of
  `type Tone`, is also `Tone.Success`, so `import { Tone }` brings the
  set. An untyped number constant is left out: give it a type.
- Registration is generated: `laravel live:dev` and the `live` command
  add a `live.Helpers(…)` call to the generated registration of the
  template's own package, in the build overlay (in the packages
  themselves under vuka or `live register`). That package imports the
  helper package, so it is linked in, and nothing is written into it,
  so a kit's or another module's package needs nothing from its author.
- Mistakes fail when templates load: a name the package doesn't have
  (with its components and helpers), a call with the wrong number of
  arguments, a constant called as a function or a function read without
  a call, an unused import, and a Go package with nothing registered,
  which otherwise would be dropped without a word.
- `live lsp` completes the names in braces and after `format.` or
  `Tone.`, shows a helper's signature and doc on hover, and goes to its
  Go source.


### Slots that take a value

A `live.Slot[T]` field is content the caller writes once and the
component renders with a value, as many times as it likes. A slice of
rows holding one is a repeated slot: a table's columns. As Vue's
`<slot :row :index>`, the component names what it passes: the fields of
`T` tagged `live:"name"` are the slot's props.

```go
type Table struct {
	live.Component
	Rows []Order
	Cols []Col // <slot:col>
}

type Col struct {
	Label string
	Cell  live.Slot[Cell]
}

// Cell is what a column passes its content.
type Cell struct {
	Row   Order `live:"row"`
	Index int   `live:"index"`
}

func (t *Table) CellOf(row Order, i int) Cell { return Cell{Row: row, Index: i} }
```

```html
<!-- table.html -->
<table>
  <tr>{{range .Cols}}<th>{{.Label}}</th>{{end}}</tr>
  {{range $i, $row := .Rows}}<tr>{{range $.Cols}}<td>{{.Cell.Render ($.CellOf $row $i)}}</td>{{end}}</tr>{{end}}
</table>

<!-- the caller -->
<Table :rows="Orders">
  <slot:col label="#" v-slot="{ index }">{{ index + 1 }}</slot:col>
  <slot:col label="ID" v-slot="{ row }">#{{ row.ID }}</slot:col>
  <slot:col label="Total" v-slot="{ row: o }">{{ o.Total }}</slot:col>
  <slot:col label="All" v-slot="cell">{{ cell.Row.ID }}/{{ cell.Index }}</slot:col>
</Table>
```

- `v-slot="{ row, index }"` takes the props it names, `{ row: o }`
  renames one, and `v-slot="cell"` takes the value whole. A prop the slot
  doesn't pass (`{ rows }`) and a field its type lacks (`row.Totl`) are
  errors when the templates load.
- A prop tagged `of:"Rows"` is an element of the component's `Rows`, as
  Vue's generic components type a slot from a prop: in the caller,
  `row` has the type of what it passes as `:rows`, though the field is
  `any`. So a component that takes any rows (a data table) gets its
  callers' reads checked, `row.Nmae` failing at startup with "did you
  mean Name?", and `live lsp` completes `row.`, hovers it and goes to the
  field. `of` names a slice field of the component; the check needs the
  caller's `:rows` to be a field path (`Rows`, `Report.Rows`).

  ```go
  type Cell struct {
  	Row   any `live:"row" of:"Rows"`
  	Index int `live:"index"`
  }
  ```
- A `T` without tagged fields is one prop, named by the `Slot` field's
  tag (``Note live.Slot[Order] `live:"order"` `` takes
  `v-slot="{ order }"`), or taken whole with `v-slot="o"`.
- The names are variables in the tag's content, not in its attributes,
  which are the caller's. The rest of the caller's data reads as in any
  slot.
- A repeated slot is named for its field in the singular (`Cols` is
  `<slot:col>`); the row's other fields take the tag's attributes
  (`label`, `:wide="Wide"`).
- Embed `live.Pure` in a component with such slots when its methods read
  only its fields and arguments. It isn't drawn again then for a click
  elsewhere on the page (see [Performance](#making-a-page-fast)).
- A lone `Slot[T]` field is a slot of its own name, written once.
  `Given` reports whether the caller wrote it.
- `v-slot` goes on a `<slot:…>` tag. Children and other `live.Node`
  slots pass no value, so a component's own tag takes none.
- `as="o"` names the value too, and is deprecated: on a slot that names
  its props it is the first one (`v-slot="{ row: o }"`), else the value
  whole (`v-slot="o"`). `live lsp` marks it with the `v-slot` to write,
  completes `v-slot`'s props, and reports one the slot doesn't pass.

### Scoped styles

A component's `<style scoped>` styles its own elements only:

```html
<!-- components/tag_chip.html -->
<span class="chip">{{ Label }}</span>

<style scoped>
  .chip { border-radius: 999px; padding: 0 .5em }
</style>
```

- Each element the component's template writes gets a `data-s-…`
  attribute, and each selector matches only elements that have it.
  Children and slot contents keep the styles of the template that wrote
  them.
- The styles of all components are served once, as
  `/_live/components.css`, linked by `{{.Script}}`.
- The style can't hold template actions: it is shared by every instance.

### Teleport and FocusTrap

Both are built in, like `<Suspense>`. `<Teleport to="body">` moves its
children to the end of the element `to` names, out of any parent's
`overflow` or `z-index`; `<FocusTrap>` keeps Tab inside its children
while they show:

```html
<Teleport :if="Editing" to="body">
  <FocusTrap>
    <div role="dialog" class="modal" @click.outside="Close" @window:keydown.escape="Close">
      <input bind:value="Name">
      <button @click="Save">Save</button>
    </div>
  </FocusTrap>
</Teleport>
```

- Events, `bind:` and forms inside a teleport go to the component that
  wrote them, as if in place; patches reach it there.
- A `<FocusTrap>` focuses its `[autofocus]` element, or its first
  focusable one, when it shows, and gives focus back when it goes.
- `<Teleport>` without `to` is a load-time error. Before the browser
  script runs, the children show in place.

### Dialogs and confirms

A `<dialog>` opens and closes in the browser, with no flag on the
server and no round trip: `js.open` shows it modal, Escape or
`js.close` closes it, and patches keep it as it is. A handler closes it
with `live.Push(ctx, js.Close("#edit"))`.

```html
<button @click="js.open('#edit')">Edit</button>
<dialog id="edit"><form @submit="Save">…</form></dialog>
```

`live.Confirm` asks before a handler runs, again holding no state:

```go
func (p *Users) Remove(ctx context.Context, id int) error {
	return live.Confirm(ctx, live.Ask{Title: "Remove user", Text: "They lose access at once.", Label: "Remove"}, "RemoveNow", id)
}
```

- The question shows in a `<dialog class="lv-confirm">` to restyle;
  `RemoveNow(ctx, id)` runs once the visitor confirms.
- In a template, `confirm` on what the visitor clicks does the same, with
  no handler of its own. It goes on any tag with an `@event`, a component's
  too, and on a form that posts to a route:

  ```html
  <Button @click="Delete(row.ID)" confirm="Delete {{ row.Name }}?" confirm-label="Delete" confirm-tone="danger">Delete</Button>
  ```

  `:confirm` takes an expression. `lv-confirm` is the same, as before.
- A dialog rendered with `open` opens: a flag still works where the
  server decides.
- To say "Saved", answer `web.Back().With("status", "Saved.")` (see
  [Laravel responses](#laravel-responses)): it shows as a toast.
- `live.Flash(ctx, "success", "Saved")` shows a toast after any event,
  `<div class="lv-toast lv-flash-success">`; no notice field or markup
  of your own. Handle the `lv:flash` DOM event and call
  `preventDefault()` to show it your way.

### Beside the struct

Put each template beside the Go file that declares its struct, in any
folder. Pages are components too: embed `live.Component`. One with events, a
page script or live components keeps a connection; one that only draws,
whatever its `Mount` loads, keeps none.

```
handlers/pages/admin/dashboard.go     type Dashboard struct{ live.Component … }
handlers/pages/admin/dashboard.html
handlers/components/empty_state.go    type EmptyState struct{ live.Component … }
handlers/components/empty_state.html
```

```html
<!-- handlers/pages/admin/dashboard.html -->
<script setup>
  import EmptyState from "../../components/empty_state"
</script>
```

The live command (`laravel live:dev`, `live:build`) writes each package's
registration, which hands its templates over with `live.Files`:

```go
//go:embed *.html
var _liveFiles embed.FS

var _ = live.Files(_liveFiles)
```

Once one package does, the app is co-located, and strictly. Loading the
templates fails, naming both paths, when:

- an `.html` beside Go files has no struct of its name in that package;
- a component's template is in another folder, or in `Config.Templates`;
- a component has no template beside it;
- a page passed to `Page` doesn't embed `live.Component` or
  `live.LiveComponent`, or names another template with `Template()`.

`Config.Templates` then holds only what isn't a component, such as the
document the framework's views use. `@/` is the app's root, so
`@/handlers/components/card` reads the same from any folder, and
islands import the same way (`@/handlers/islands/chart.vue`); a path
found only under `Config.Templates` still resolves there. In `Config.Dev` the templates
are read from their folders, so an edit shows without a rebuild. Names
stay unique across the app: two structs named `Dashboard` are an error,
whatever their folders. A kit's components are the exception (below).

### Component kits

liveview's own kit is its `ui` package, in the same module and at the
same version as the engine. The Laravel package imports it, so an app
that lists `livelaravel.New` in its Packages has it with no other import,
whether its templates are co-located or in `Config.Templates`; without
Laravel, import it once (`_ "github.com/liveforge/laravel-go-liveview/ui"`).
A kit's templates never make an app co-located. A component kit is any Go package of
co-located components that apps import: it commits its
`zz_live_register.go`, so importing the package registers its
components and templates. Inside the app a kit's components are named
after its module (the ui package's `Dialog` is `live--dialog`, a
`github.com/acme/kit` component's `kit--dialog`), so an app's `Dialog`
and a kit's live side by side, and a kit's components are not the app's
pages.

A kit whose components carry `<script setup>` code or islands is also an
npm package from the same repository, holding a `live-kit.json` with its
Go module, and the folder of its components when that isn't the
package's root. liveview's npm package is the ui kit's:

```json
{ "module": "github.com/liveforge/laravel-go-liveview", "dir": "ui" }
```

Its styles are `laravel-go-liveview/ui/css`, after Tailwind, with
`laravel-go-liveview/ui/css/theme.css` before them for an app without
shadcn colour tokens of its own.

The Vite plugin finds kits in `node_modules` by that file and bundles
their scripts. A Go-package import is the server's, so the plugin drops
it from the scripts Vite reads, unless `node_modules` has a package of
that name. `live lsp` leaves a kit's tags to the check at startup.

## Live components

A component is **live** when its template uses something of it that
changes after it was drawn, and nothing more is written to say so:

| In its template | |
|---|---|
| `@click`, `@submit`, … naming a method of its own | live |
| `@click` naming a method it doesn't have | the event is the parent's |
| a field tagged `live:"client"` bound to an input | live |
| a `live.Async` or `live.Stream` field, one kept in the address, or an `Update` method | live |
| text, props and slots | it only draws |

`live.LiveComponent` in place of `live.Component` makes it live whatever
the template uses. A live component keeps its own state
in the session and handles its own events. An event in it re-renders that
component alone.

```go
type CartItem struct {
	live.Component
	Item Product `live:",required"` // a prop, set by the parent
	Qty  int                        // not passed in: the instance's own state
}

func (c *CartItem) Mount(ctx context.Context) error { c.Qty = 1; return nil }
func (c *CartItem) Inc(ctx context.Context) error   { c.Qty++; return nil }
```

```html
<!-- cart_item.html -->
<div class="line">{{ Item.Name }} × {{ Qty }} <button @click="Inc">+</button></div>
```

```html
<CartItem :for="_, item := range Items" key="{{ item.ID }}" :item="item" />
```

- A component that only draws is made anew each time: its `Mount` runs on
  each draw, once its props are set.
- `Mount(ctx)` runs once, before the first render. `Update(ctx)` runs when
  the parent passes props that differ from last time; a component without
  `Update` runs `Mount` again then.
- Inside `{{range}}` each instance needs a `key`. An instance whose key or
  place disappears is dropped.
- `live.Emit(ctx, "removed", c.Item.ID)` tells the parent:
  `<CartItem @removed="Remove">` calls the parent's `Remove(ctx, id int)`.

### Shared state

A `live.State[T]` is a value a page or component owns and others share,
like a Vue ref. Passed as a prop, the component gets the same value, not
a copy: what either sets, both see, and its owner draws again.

The browser can set a `State`, as it can a `live:"client"` field, so its
value is the visitor's input: never trust it for who may do what.

```go
type Users struct {
	live.LiveComponent
	Editing live.State[bool]
}

func (u *Users) Edit(ctx context.Context) error {
	u.Editing.Set(true)
	return nil
}

type EditUser struct {
	live.LiveComponent
	Open live.State[bool] `live:",show"`
}

func (e *EditUser) Saved(ctx context.Context) error {
	e.Open.Set(false) // closes it: Users draws again, without it
	return nil
}
```

```html
<!-- users.html -->
<EditUser :open="Editing" />

<!-- edit_user.html: a template reads the value -->
<dialog open><template :if="Open">…</template></dialog>

<script setup>
  el.addEventListener("cancel", () => set("open", false));
</script>
```

- `Get()` is the value and `Set(v)` changes it. In a template, `{{.Open}}`
  and `{{if .Open}}` read the value; a component's prop gets the State.
- A plain value passed to a State prop (`open="true"`) is the component's
  own; a State passed to a plain prop gives its value.
- `live:",show"` on a `State[bool]` prop draws and mounts the component
  only while it is true, so the caller writes no `{{if}}`: a closed
  dialog costs nothing, and opens fresh.
- The browser may write a State, as a `live:"client"` field: a script's
  `set(prop, value)` writes it where its owner holds it, and an island's
  `bind:` takes one. Keep anything the browser mustn't change in a plain
  field.
- Its owner is the page or live component that has it as a field and
  wasn't passed it; when an event changes it, the render starts there.

## Component scripts

A component's browser code goes below its markup. `<script setup>` runs
for each instance when it appears; a plain `<script>` runs once per page.

```html
<!-- sparkline.html, beside the Sparkline struct -->
<canvas width="120" height="32"></canvas>

<script setup>
  import { drawSparkline } from "./lib/sparkline.js";

  const chart = drawSparkline(el, props.points);
  onUpdate(() => chart.redraw(props.points));
  onDestroy(() => chart.dispose());
</script>
```

```html
<Sparkline :for="_, p := range Products" key="{{ p.ID }}" :points="p.Sales" />
```

- Setup runs on the first load, and again for each instance an event adds.
  `onUpdate` runs after a patch changes the instance, `onDestroy` when a
  patch removes it.
- Markup a page's own script adds (a table row cloned from a
  `<template>`) has its components' scripts started by `Live.scan()`,
  which also ends those of markup the script removed.
- `props` is the component's props as JSON, kept current: `Points` is
  `props.points`, or the field's `json` name. Only the props the script
  reads as `props.name` are sent; a script that uses `props` whole, or a
  `<script setup src>` file, gets them all.
- `push("Select", { id })` sends an event, like `@click`.
- `on("ChartPoints", fn)` hears what the server sends with `live.Send`
  (see [Sending to browser code](#sending-to-browser-code)).
- The page downloads a component's script the first time it shows that
  component, and never inlines it, so a strict CSP needs no nonces.
- Mistakes fail when templates load: `{{.Points}}` inside a script,
  `props.piont`, `push("Selct")`, or Vue's `onMounted`.

### Sending to browser code

A handler sends data to the page's scripts with `live.Send`. The
message's Go type is its name, and its JSON is the data:

```go
type ChartPoints struct{ Points []float64 `json:"points"` }

func (p *Sales) Zoom(ctx context.Context, days int) error {
	return live.Send(ctx, ChartPoints{Points: p.points(days)})
}
```

```html
<script setup>
  on("ChartPoints", (m) => chart.update(m.points));
</script>
```

- Sent from a live component, it reaches the scripts inside that
  component; from the page, every script on it.
- Islands and other scripts use `Live.on("ChartPoints", fn)`, which
  hears every message of that name and returns a function that stops
  listening (call it in a `useEffect` cleanup or Vue's `onUnmounted`).
- `Send` works in an event handler, `Connected` and a listener. It
  fails outside a live session, for a value of an unnamed type (a map),
  and for one `encoding/json` can't encode.
- Built with the `live` command, a `<script setup>`'s `on("ChartPonts")`
  fails when its template loads, and in the editor: no `live.Send` in
  the module sends a `ChartPonts` (did you mean ChartPoints?). The check
  is skipped when some `Send`'s type can't be read from the source (an
  interface value or a function's result).

### With Vite

With the [Vite plugin](#islands) set up, set `live.Config{Vite: true}`.
Component scripts are then built by Vite: npm packages,
`<script setup lang="ts">`, and islands you import.

```html
<!-- product_card.html -->
<div>
  <h3>{{ Name }}</h3>
  <StarRating :value="Rating" load="visible" @rate="Rate" />
</div>

<script setup lang="ts">
  import StarRating from "../islands/star-rating.vue";
  import { Chart } from "chart.js";
</script>
```

- The `StarRating` tag exists only in components that import it. Anywhere
  else it is an error that names the import to add.
- Each component's script and each imported island is its own chunk. A
  page downloads them only when it shows that component or island.

### Types

`live types` generates a `.d.ts` file per component in `.live/types`. Each
file holds `Props` (from the Go struct), `Root` (the root element's type)
and `Events`. To get full TypeScript IntelliSense, move setup into a file
next to the template:

```html
<canvas width="120" height="32"></canvas>
<script setup src="./sparkline.ts"></script>
```

```ts
// sparkline.ts
import type { Setup } from "../../.live/types/sparkline";

export default (({ el, props, onUpdate }) => {
  const ctx = el.getContext("2d"); // el is an HTMLCanvasElement
  onUpdate(() => ctx?.fillText(props.title, 0, 16));
}) satisfies Setup;
```

`.ts` needs the Vite plugin. Without Vite, write `sparkline.js` and
type it with a `/** @type {import("../../.live/types/sparkline").Setup} */`
comment. The template still checks the file's `props.x` reads when it
loads.

`.live/types/sends.d.ts` types `on()`: each name a `live.Send` sends,
with its Go type's JSON. `on("ChartPoints", (m) => m.points)` knows
`m.points` is a `number[]`, and a name nothing sends is an error.

## Page scripts

A page's `<script setup>` may hold browser state and functions, as Vue's: the page works like a frontend, and reaches the server only when it calls Go.

```html
<script setup>
  import { Button, Dialog } from "live/ui"

  const open = ref(false)                      // browser state
  const editing = ref(null)
  const title = computed(() => editing.value ? "Edit level" : "Add level")

  function add() { editing.value = null; open.value = true }   // any JavaScript
  function edit(row) { editing.value = row; open.value = true }
  async function save() {
    const err = await Save(editing.value?.ID ?? 0)              // Go: a live event
    if (!err) open.value = false
  }
</script>

<Button @click="add">Add</Button>
<button @click="edit(row)">Edit</button>      <!-- row: the server's, sent as JSON -->
<button @click="open = !open">Toggle</button>  <!-- an inline handler -->
<p :if="open">{{ title }}</p>
<input v-model="name">
<Dialog :open="open">…</Dialog>
```

- **Lowercase names are the browser's**, exported names Go's. `@click="add"` runs the script's function in the browser; `@click="Save"` is a live event, as always. Inside a function, `Save(…)` calls the page's Go handler and resolves to `null`, or to `{ error, errors }` when it failed; `Rows` reads a page field (sent with the page and each patch).
- **What the template reads changes at once** when the browser can work it out from the script's values alone: text (`{{ title }}`), a bound attribute (`:title`, `:href`), `:class="{ on: open }"`, an `:if`/`:else` chain (kept in the page and shown or hidden, as Vue's `v-show`) and `v-model`. Anything else that reads a ref (a component's prop, a `:for`, `len(items)`) is drawn by the server from its **mirror**: each ref is kept in the session, the browser sending what changed, so a redraw never sets a ref back.
- **The first paint** is the server's: a ref starts as a literal (`false`, `0`, `""`, `null`, `[]`, `{…}`), and a computed the template reads is an expression (`computed(() => …)`, without `?.`, `??` or arrow functions inside). Function bodies are any JavaScript.
- **A function the template calls without `(…)` gets `ctx`**: `ctx.event`, `ctx.el` (the element with the handler), `ctx.form` (its form), `ctx.fields` (the form's fields, `{ Product: "Lamp" }`) and `ctx.value` (a field's value). With `(…)` it gets the arguments, as written.
- **Forms**: `@submit="Save"` sends the form's fields to Go, as always; `@submit="save"` calls the script's function (the page doesn't reload). Inside it, `await Save(ctx)` sends what `@submit="Save"` would: the fields bind to the handler's struct, the form is busy meanwhile, and the errors land on its fields and in the result. `Save(ctx.form)`, `Save(new FormData(…))` and `Save(event)` send a form's fields too.

  ```html
  <form @submit="place"><input name="Product"><button>Place order</button></form>
  ```

  ```js
  async function place(ctx) {
    if (!ctx.fields.Product.trim()) return              // checked in the browser first
    if (!(await Place(ctx))) open.value = false         // closed once the order is placed
  }
  ```

  `ctx` is the browser's, as any event is: the handler checks what it gets.
- **A ref for a component's `live.State` prop** (`<Dialog :open="open">`) is shared: the component's `set("open", false)` writes the ref.
- **A dialog a ref opens shows at once.** The browser has how a closed `<Dialog>` or `<AlertDialog>` looks open, from the join's reply on, and puts it up when the ref turns true: its title, text and buttons, and a form whose props come from a ref (`<LevelForm v-bind="editing" />`), the inputs that show a field filled from it. The server draws the same with the next patch, keeping what was typed; a Save pressed before that is sent after it. Nothing in a closed dialog mounts or loads: a form with an `Init`, `Mount`, `Update` or deferred method, and any other live component, appears once the server has drawn it, and so does text only the server can work out. A component of your own does the same with `live:",show,ahead"` on its State; leave `ahead` off when its script acts on its props as it mounts (a confirmation that sends them).
- **Go reads and sets refs**: `live.Ref[bool](ctx, "open")` is the browser's last value, `live.SetRef(ctx, "open", false)` sets it and the browser's ref follows with the reply.
- **Moving state to Go**: give the page a field (`Open live.State[bool]`), drop the ref and write `Open` in the template; a ref that a field of the page now holds fails at startup, saying so.
- Refs are deep (`items.value.push(x)` is seen); `v-model` on a number input gives a number. `watch`, `watchEffect`, `onMount` and `nextTick` are in scope.
- **In the editor**, `live lsp` completes and describes the script's scope (`ref`, `computed`, `watch`…), the page's Go handlers and fields, the script's own names, `ctx`'s members in a function the template calls, and a ref's `.value`; it reports a `ctx` member that doesn't exist. **In tests**, `livetest`'s `SetRef` and `Ref` stand for the browser (see [Testing live pages](#testing-live-pages)).
- **A page beside its Go files** (a struct embedding `live.LiveComponent`, as `live new page` writes) has a page script when its setup declares a `ref` or `computed`, or a function a lowercase `@event` calls; it is then read as a page only, not as a component tag too. A setup of imports, or of component code (`el`, `props`), stays a component's.
- A layout's setup, and a page's that defines templates, still hold only imports. Under `Config.Vite` the page scripts are still served by the engine, so they import `.js` files by relative path, not npm packages. A file they import sits in a folder of templates, its own page's or another's (`../../components/form_dialog.js`), and a build embeds it with them.

**Security.** The browser is untrusted, as for any event:

- It may call only the page's event handlers (`func(ctx, …) error`), through the same checks and middleware as `@click`; a script calling any other method fails at startup.
- It may write only the refs the script declares, each at most 64 KB as JSON and 64 per message; never a field.
- The script reads only the page fields it names, never one tagged `live:"-"` or `json:"-"`; their values go to the browser.
- Bindings set text, never HTML, bound URL attributes take only safe schemes (`javascript:` becomes `#unsafe`), and an event attribute (`:onclick`) can't be bound. The runtime uses no `eval` or `new Function`, so a strict CSP holds.

`live lsp` knows the script's names: it completes refs and computed values in expressions and functions in `@events`, goes from a name to its declaration, and reports a function the script lacks.

## Streams

A feed, a chat or a log can grow without bound. Make it a `live.Stream`:
the browser keeps the items, and the session drops them once they're sent.

```go
type Feed struct{ Posts live.Stream[Post] }

func (f *Feed) Mount() { f.Posts.Append(latest()...) }

func (f *Feed) Remove(ctx context.Context, id int) error {
	f.Posts.Delete(fmt.Sprint("post-", id))
	return nil
}
```

```html
<ul><li :for="_, p := range stream(Posts)" id="post-{{ p.ID }}">{{ p.Text }}</li></ul>
```

- Each item needs an `id` on its first element. `Delete` takes that id.
  Appending an item whose id the browser already holds replaces it in place.
- The methods are `Append`, `Prepend`, `Insert(i, items...)`, `Delete(id)`,
  `Reset(items...)` and `Limit(n)`. With a limit, the browser keeps at most n items and drops
  them from the far end.
- After a reconnect, the browser keeps the items it has.
- Infinite scroll: `<ul @viewport.bottom="More">` calls `More` when the
  last item shows; `More` appends the next page.

## Updates from the server

A page changes on its own events. To keep it up to date with what others
do, embed `live.Watch` with the model it shows:

```go
type Products struct {
	live.Watch[models.Product]
}

func (*Products) Rows(r *web.Request) (ui.Rows[models.Product], error) { … }
```

When anyone creates, edits or deletes a product, with `model.Create`,
`Update`, `Save`, `Delete` or `Destroy`, in a handler, a job or a command,
the page calls its data methods (`Rows`) and its `HandleParams` again. You
call nothing. A write that is rolled back says nothing.

A page asks the database only for a change it shows:

| The page | When a row changes |
|---|---|
| shows every row (a short list, a dashboard) | loads again |
| shows one page of a longer list, with that row on it | loads again |
| shows one page of a longer list, without that row | asks nothing; the browser says "This list has changed", with a Refresh button |
| is in a hidden browser tab | waits, and loads once when it is looked at |
| made the change itself | loads before the reply |

However many changes come, a page loads for others at most once a second,
and never misses the last one. Pages that ask the database the same thing
for the same change share one answer: 50 people on the same list ask for
its rows once. Each page still runs its route's middleware, so what that
reads (the session, the signed-in user) is read per page.

- A row is known by its `ID` field. A "longer list" is a `ui.Rows` or a
  paginator whose total is more than its items; a plain slice counts as
  every row.
- To watch several models, name the fields:

  ```go
  type Dashboard struct {
  	Orders   live.Watch[models.Order]
  	Products live.Watch[models.Product]
  }
  ```

- A component may watch too. It then loads and draws again alone: its data
  methods, and its `Update`. What a `Mount` loaded isn't loaded again,
  unless a component has neither.
- A write that sends no model event says so itself, and so does a change to
  a type that isn't a model. Give the IDs when you know them:

  ```go
  _, err := model.Query[models.Product]().Where("stock", "=", 0).Update(r, db.Values{"active": false})
  live.Changed[models.Product](r)
  ```

- With several servers, or a queue worker in a process of its own, set
  `Config.Bus` (below), so they hear of each other's changes.
- The "This list has changed" line is a `<div class="lv-stale">`. To show it
  your own way, listen for the `lv:stale` DOM event, call
  `event.preventDefault()`, and call `event.detail.refresh()` to load it.
- Shared answers stay in memory for a second at most. Only reads for a watch
  share them, on the app's default connection and outside a transaction. If
  your database decides which rows a visitor sees from who is connected
  (row-level security), turn sharing off:

  ```go
  livelaravel.New(livelaravel.Config{
  	WatchReads: func(ctx context.Context, _ uint64) context.Context { return ctx },
  })
  ```

To do something else with a message, such as change one field without
loading anything, listen on a topic yourself:

```go
func (p *OrderShow) Connected(ctx context.Context) error {
	live.Listen(ctx, "orders."+p.ID, func(ctx context.Context, e OrderShipped) error {
		p.Status = e.Status
		return nil
	})
	return nil
}
```

and publish to it from anywhere on the server:

```go
live.Publish(ctx, "orders.42", OrderShipped{Status: "shipped"})
```

- In a go.laravel.com app, an event with `BroadcastOn()` dispatched with
  `event.Dispatch` is published on each channel's name (`orders.42`), so
  the code that updates Echo pages updates live pages too.
- A listener runs like an event handler, one at a time with the
  session's events; what it changes reaches the browser as a patch.
  Messages that arrive together are sent as one patch.
- A listener takes messages of its type only. Listening again on the same
  topic and type replaces it.
- Call `Listen` in `Connected` or an event handler, in the page or a live
  component. It stops when the page is left, the component goes, or the
  session expires.
- Topics are the server's: a browser can't listen on one, so they need no
  authorization.
- A page listening from an event handler opens the event stream; one
  listening from `Connected` already has it.
- Messages reach the sessions of this process. With several app
  servers, set `Config.Bus` and they reach every server:

  ```go
  livelaravel.New(livelaravel.Config{Bus: livelaravel.RedisBus(rdb)})
  ```

  A `live.Bus` is two methods (`Publish`, `Subscribe`), so any pub/sub
  can carry it. Messages cross as JSON and are decoded into the
  listener's type; the publishing server delivers its own as the value
  it was given. A listener on an interface type hears its own server's
  messages only.

### Presence

A `live.Presence[M]` field lists who is on a topic: a page's visitors,
a document's editors. Each page tracks itself, and every tracking page's
list stays current.

```go
type Member struct{ Name string }

type Room struct{ Online live.Presence[Member] }

func (r *Room) Connected(ctx context.Context) error {
	return r.Online.Track(ctx, "room.1", Member{Name: user(ctx).Name})
}
```

```html
<p>{{ Online.Len }} online: <span :for="_, m := range Online.List">{{ m.Name }} </span></p>
```

- `List` is in the order they came; `Len` is how many.
- A page leaves when its tab closes (and is back if it rejoins), when
  it is navigated away from, its live component goes, or its session
  ends. `Track` again updates the meta.
- To act on changes, listen on the same topic:
  `live.Listen(ctx, "room.1", func(ctx context.Context, e live.Joined[Member]) error { … })`,
  and `live.Left[Member]`.
- With a `Config.Bus` the list spans every server, and a server that
  stops answering drops out within a minute. One field tracks one
  topic.

## Islands

An island is a client component, written in React or Vue, inside a live
page. It renders in the browser, and the server sends it props. In a
go.laravel.com app, the component file is the whole setup:

```text
resources/views/live/
  rating.go     type Rating struct{ Stars int `live:"client"` }
  rating.html   <island:stars :max="5" bind:stars="Stars" @submit="Submit" />
  stars.jsx     export default function Stars({ max, stars, onStarsChange, onSubmit }) { … }
```

Once, add the plugin and load the app's scripts in the live layout:

```sh
laravel live:sync                  # the npm package, copied from the Go module into .live/npm
npm i -D react react-dom           # or vue
```

```js
// vite.config.js
import live from "laravel-go-liveview/vite";
export default { plugins: [laravel({ input: ["resources/js/app.js"] }), live()] };
```

```html
{{vite "resources/js/app.js"}} {{.Script}}   <!-- in the live layout's <head> -->
```

- `stars.jsx` is `<island:stars>`, and `DatePicker.vue` is
  `<island:date-picker>`. Each island is its own chunk, fetched only when
  a page shows it.
- Props are the framework's own: `bind:stars` gives a React component
  `stars` and `onStarsChange(value)`, and a Vue component
  `v-model:stars` (`defineModel("stars")`). `@submit` is `onSubmit` in
  React and `emit("submit")` in Vue. The field a bind writes needs the
  `live:"client"` tag.
- Templates are checked against the file when they load: an unknown
  island, prop or event, or a `bind:` the component can't write back, is
  an error with a did-you-mean.

### Loading and fallback

The tag's children render on the server and show until the island
mounts. `load="visible"` or `load="idle"` delays loading the island;
`class` and `style` go on its element, so you can reserve its space:

```html
<island:chart :data="Sales" load="visible" class="h-64">
  <p>Loading chart…</p>
</island:chart>
```

Islands don't flicker:

- Without a fallback, an island holds the height it last had on that page
  (kept for the browser session) until it mounts.
- A navigation keeps an island the next page shows too, also once its
  `<Suspense>` content arrives: the same mounted component hears the new
  page's props, instead of mounting again. So it must follow its props
  (a Vue `watch`, not a value copied once into a `ref`).
- With `IslandAssets` set, a `<link rel="modulepreload">` before the island
  fetches its code with the page. livelaravel reads them from the Vite
  build, or in dev from `public/live-islands.json`, which the Vite plugin
  writes (add it to `.gitignore`).
- A React island's first render is synchronous (the Vite plugin passes
  `flushSync`), so the fallback and the component swap in one frame.

### Islands without Vite

Register the island yourself, with the adapter from `/_live/`:

```html
<island:week :days="Days" bind:picked="Picked" @book="Book" />

<script type="module">
  import { createApp, h, shallowReactive } from "vue";
  import { vueIsland } from "/_live/vue.js";
  Live.island("Week", vueIsland({ createApp, h, shallowReactive }, Week));
</script>
```

React works the same way through `/_live/react.js`. A bound prop arrives
as a controlled value: `bind:stars` gives the component `stars` and
`onStarsChange(value)`.

```js
import { createElement } from "react";
import { createRoot } from "react-dom/client";
import { reactIsland } from "/_live/react.js";
Live.island("Stars", reactIsland({ createElement, createRoot }, Stars));
```

`Live.lazyIsland("Chart", () => import("./chart.js"))` fetches the
island's code only when a page shows it. For any other library, register
a function that mounts the island and returns how to update and remove it:

```js
Live.island("Stars", (el, props, live) => {
  // render into el; live.set("stars", n) writes a bound field
  return { update(props) { /* render again */ }, destroy() { /* clean up */ } };
});
```

## In a go.laravel.com app

```sh
go run github.com/liveforge/laravel-go-liveview/cmd/live@latest install
```

`live install` writes the following for you. By hand, it is
`go get github.com/liveforge/laravel-go-liveview` and:

```go
// bootstrap/app.go
laravel.Options{
	Packages: []laravel.Package{livelaravel.New()}, // templates in resources/views
}

// routes/web.go
livelaravel.Live("/counter", &live.Counter{})
```

Templates are read from `resources/views`, in any folder. Here each page
and component sits in `live/`, with its `.html` next to its `.go` struct:

```text
resources/views/live/
  counter.go    type Counter struct{ Count int }        (a page)
  counter.html  <h1>{{.Count}}</h1> <Data title="Hi" />, importing ./data
  data.go       type Data struct{ live.Component; Title string }
  data.html     <p>{{.Title}}</p>
```

```sh
laravel live:dev
```

- `laravel live:dev` is `laravel dev` with every component registered for
  you. There are no `live.Register` lines and no generated files. It also
  rebuilds when a `.go` file under `resources/` changes, and Ctrl+C stops
  both the dev server and your app.
- `laravel dev` runs the app's `npm run dev` (Vite, for islands and
  component scripts). Without the laravel CLI, live:dev runs it itself
  when `package.json` has a `dev` script and no Vite dev server answers at
  `public/hot`; Ctrl+C stops it too.
  Everything `laravel dev` starts (air, a queue worker) builds with the
  components registered, so `.air.toml` needs nothing.
- In a module that requires vuka, whose `go` shim builds with an overlay
  of its own, both commands write the registrations as
  `zz_live_register.go` files in the packages instead. Commit them: any
  build, `air` and `go test` included, then registers the components.
- `laravel live:build -o bin/app` is `go build` with the same
  registration, for the binary you deploy. It runs `npm run build` first
  (`-no-assets` skips it), so a `public/` package that embeds the build
  (`//go:embed all:*`) carries the current assets. Both commands find
  that `embed.FS` and register it (`live.Public`), so the binary needs
  neither `public/` nor Node on the server; `Config.Public` overrides it.
  Started without a `public/` directory, it writes the embedded manifest
  there, so the framework's own `{{vite}}` (Inertia's pages) finds it
  too; the files are served from the embed.
- Pages are ordinary framework routes, so `.Name`, `.Middleware` and
  `route:list` work, and pages and events run through the web middleware.
  Inside `route.Prefix` or `route.Group`, use
  `route.Get("/orders/{order}", livelaravel.Page(&OrderShow{}))`.
- An Inertia visit to a live page (a `<Link>`, or the redirect after an
  Inertia form such as a sign-in) loads it in full: the page answers
  409 with `X-Inertia-Location`.
- `livelaravel.Request(ctx)` returns the framework request, with its
  session and user. A page's socket only joins from the browser session,
  and signed-in user, that rendered it.
- Templates have the framework's view helpers, as its own views do:
  `{{route "orders.show" "order" .ID}}`, `{{url "/about"}}`,
  `{{csrfField}}`, `{{old "name" .Name}}`, `{{error "name"}}`,
  `{{if auth}}`, `{{with user}}`, `{{if can (updatePost .)}}`,
  `{{feature "billing_v2"}}`, `{{.Name | upper}}`, `{{date "Jan 2" .At}}`,
  `{{forHumans .At}}` and the list helpers. They read the page's request
  on the first render and each message's own request on events, as do `{{head "Orders"}}`
  and `{{dump .Order}}` (with `APP_DEBUG`). They are whatever the installed
  framework has, so one a later version adds works without an upgrade of
  live. Live's own `json` and `list` stay. Your `Funcs` win.
- `{{template "posts.card" .}}` includes a view of the app, or of the
  framework, when live has no template of that name:
  `{{template "pagination::links" .Posts}}` draws a paginator's links,
  with the views you published. Such a view only draws: an event, a
  component or a `live.` value belongs in a live template.
- `{{render "orders" .}}` is a `{{define}}`d block as HTML, to pass as a
  value. A page that extends a layout (`{{template "layout" .}}`) fills its
  `{{block}}`s for itself: pages may define the same names.
- `{{request}}` is the framework request, as Laravel's `request()`:
  `{{if request.RouteIs "orders.*"}}`, `{{if request.Is "admin/users*"}}`,
  `{{request.URL.Path}}`. `{{if can "orders.edit"}}` takes a permission
  name and asks the signed-in user's `Can(string) bool`; a guest has
  none. `{{route "orders.show" "order" .ID false}}` is the path alone, as
  Laravel's `route(name, [], false)`. All work in the app's plain views too.
- Values a middleware shares with `view.Share(r, "team", team)` read as
  `{{with shared "team"}}{{.Name}}{{end}}`, fresh on every event, so a
  layout's menu or flash messages need no page field.
- The app's own helpers go in `ContextFuncs`, which also registers them
  for its plain views, so one set serves both:

  ```go
  livelaravel.New(livelaravel.Config{
      ContextFuncs: func(ctx context.Context) template.FuncMap {
          return template.FuncMap{
              "perm": func(p string) auth.Ability[models.User] { return policies.Perm(p) },
          }
      },
  })
  ```

  `{{if can (perm "users.edit")}}`. Read the request from `ctx` inside
  each helper, not before returning the map.
- `APP_DEBUG` turns on template reloading and full error text.
- `go run ./laravel/example serve` runs the example. It needs an `APP_KEY`;
  then open `http://localhost:8000`.

### Auth and services in every callback

An event, a patch and `Connected` each run as a request to the page's
route: its middleware run first, on any transport. So page code reads
the user, the services and the session as a controller does:

```go
type Levels struct {
	Rows   []models.Level
	levels *catalog.Levels // injected from the app's services
}

func (p *Levels) Delete(ctx context.Context, id int) error {
	r := livelaravel.Request(ctx) // this message's request
	if err := auth.Authorize(r, policies.DeleteLevel(id)); err != nil {
		return err
	}
	r.Session().Flash("status", "Deleted") // saved when the message ends
	return p.levels.Delete(ctx, id)
}
```

```go
livelaravel.New().Services(func(ctx context.Context) any { return services.From(ctx) })
```

- The route's middleware guard every message, not only the first load:
  a user who signed out, or lost a gate, is sent where the middleware
  say (the sign-in page, a 403). Wrap the ones a message doesn't need
  again, such as a layout's shared data, in `livelaravel.PageOnly(mw...)`:
  they run on page loads only. `livelaravel.IsMessage(r)` tells a
  middleware which one it is running for.
- A live component guards its own events as a route guards its page:
  one that needs a permission says so, and every event aimed at it is
  checked before its handler runs.

  ```go
  func (*OrderRefunds) Permission() string { return "orders.refund" }
  ```

  The signed-in user's `Can(string) bool` decides, as `{{if can
  "orders.refund"}}` does; without the permission the event is refused
  with the framework's 403 ("This action is unauthorized.") and its
  handler doesn't run, whatever the browser sends. `livelaravel.New` sets
  this up (`livelaravel.Guarded`), before `Config.Middleware`. The page
  route's middleware still run first, so a page needs no `Permission`
  when its route already asks for one. Hiding the button that sends the
  event (`{{if can "orders.refund"}}`) is the template's part; the
  permission is what protects it.

  The same `Permission` guards what the component loads: without it, its
  `Mount` and `Update` (a page's `Mount` and `HandleParams`) don't run, and
  answer with the 403 as if they had returned it. On an `async` tag the
  component says so in its own place; otherwise the page around it answers
  403, so leave the component out for others: `:if='can("orders.refund")'`.
  A component without those hooks still draws. Its data methods aren't
  guarded: load what needs the permission in `Mount`.

  When the permissions follow the component's state, or an event needs
  more than one, it says `Permissions` instead (`livelaravel.GuardedBy`);
  the user needs every one it names. These guard events only, since the
  list may follow what `Mount` loads:

  ```go
  func (c *DocumentRemoval) Permissions(ctx context.Context) ([]string, error) {
  	if c.Kind == "certificate" {
  		return []string{"certificates.delete"}, nil
  	}
  	return []string{"attachments.remove", "certificates.delete"}, nil
  }
  ```

  It runs on the instance the event is for, before the handler: it may
  read what the server set (props, what `Mount` loaded) and look things
  up through `ctx`, and an error stops the event. It must not decide on a
  `live.State` or a field tagged `live:"client"`, which the browser
  writes.
- `livelaravel.Request(ctx)` has the route's parameters, and what the
  route's middleware put on the context is there.
- `Services` names where your services come from. A page's or
  component's field whose type is a services value, or one of its
  fields' types, is filled before `Mount` and `Init` and again for each
  message; unexported fields too. The user and the session stay on
  `ctx`.
- Work the engine starts in the background, such as `Connected` after a
  navigate, runs through `laravel.Background`: shutdown waits for it,
  and its errors are reported.
- On a websocket, a session the message saves keeps its cookie; a
  sign-in or sign-out changes the page's owner, and the page reloads.
  An open websocket checks the session store before each message and
  every minute: once a sign-out (or a sign-in) has destroyed the session
  it joined with, its next message reloads the page. With
  `SESSION_DRIVER=cookie` there is no store to ask, so an open socket
  keeps working until it reconnects.

### Testing live pages

`livetest` drives a live page through the app's own handler, as
`webtest` drives a route: same middleware, session and validation.

```go
func TestLevels(t *testing.T) {
	client := webtest.New(t, app).ActingAs(admin)

	page := livetest.Visit(t, client, "/admin/levels")
	page.Submit("Save", url.Values{"name": {""}}).AssertInvalid("name")
	page.Submit("Save", url.Values{"name": {"PhD"}}).AssertValid().AssertSee("PhD")
	page.Call("Delete", 3).AssertDontSee("Diploma")
}
```

- `SubmitForm("#level", url.Values{"name": {"PhD"}})` fills a form's fields
  by name and submits it, wherever the form is. A name it has no field for
  fails the test.
- `Visit` loads and joins the page; a page's `Connected` has run when
  it returns.
- Actions: `Call(handler, args...)` (by position, as
  `@click="Delete(.ID)"`), `Submit(handler, url.Values)` (as
  `@submit`), `Set(field, value)` (as `bind:value`),
  `Upload(field, webtest.FakeImage(...))` (as `bind:file`), and
  `Receive()` for what the server sends on its own, such as a
  `Publish`. `Component(cid)`, or `Find(sel).Component()`, aims them
  at a live component. `Confirm()` answers yes to a `live.Confirm`.
- Assertions read the page the browser would show: `AssertSee`,
  `AssertDontSee`, `AssertInvalid`, `AssertValid`, `AssertOK`,
  `AssertError`, `AssertStatus`, `AssertRedirect`, `AssertPushed` and
  `AssertSent(ChartPoints{…})` (a zero value matches any message of
  its type). `Receive()` also applies the result of a `live.Async` or of
  an `async` component's `Mount`.
  `HTML()` is the page itself; `ErrorPage()` loads the page a failure
  opens over it.
- `Find(selector)` acts through the element's own wiring, so the test
  proves the template calls the handler: `Find("#row-3 button").Click()`,
  `Find("input[name=title]").Fill("Pens")`, `Check()`, `Uncheck()`,
  `Find("form").Submit()`, plus `Text()` and `Attr(name)`. A click that
  would do nothing fails the test. `Count(selector)` counts matches.
  `Submit()` on a form that posts sends it to its route through the app,
  as the browser does, with a real receipt: the route's 422 shows, a
  redirect refreshes the page, `lv-success` runs.
  `AssertRedirect("/levels")` and `AssertFlash("status", "Level added.")`
  check what the route answered.
- `livetest.State[*Levels](page)` is the page's struct (or a live
  component's, after `Component`), to assert on Go values.
- A [page script](#page-scripts)'s code runs in the browser, not in a
  test: `SetRef("open", true)` sets a ref as the script would, and the
  server draws what reads it from its mirror (a component's `:open`, a
  `:for`); `Ref("open")` is the ref as the browser holds it, including
  what a handler's `live.SetRef` set. Clicking an element whose handler
  is the script's (`@click="open = true"`, `@submit="save"`) fails,
  saying so: set the refs it sets, and `Call` or `Submit` the Go handler
  it calls.
- `livetest.Render(t, lv, &Card{Title: "x"})` renders one component
  with the app's engine, without a page.

Without go.laravel.com, the root `livetest` package drives a plain
`net/http` handler the same way:

```go
page := livetest.New(t, mux).Visit("/orders")
page.Find("#new").Click().AssertSee("New order")
```

## The live command

```sh
go install github.com/liveforge/laravel-go-liveview/cmd/live@latest
live dev
```

`live` wraps the go command and registers every component through a build
overlay, so the `live.Register` lines are optional. Nothing is written
into your project.

- `live dev` runs `laravel dev` in a go.laravel.com app. In any other
  project it builds your app and restarts it on save.
- `live new page OrderList [dir]` (`laravel make:live` in an app) writes
  `order_list.go`, `order_list.html` and a `livetest` test, and prints the
  route to add. With `--model=Order` it writes the page of a model's rows:
  a table to search, sort and page, a form in a dialog to add and edit, a
  delete that asks, and a feature test. It reads `models/order.go`, and says
  which fields it left out;
  `live new component Card [dir]` (`laravel make:component`) the same for
  a component, in `./components` by default. `--island=vue` (`react`,
  `svelte`; `-island` for make:component) writes an island file instead.
  Neither overwrites a file.
- `live build`, `run`, `test`, `install` and `list` run the same go
  command with the overlay.
- `live fmt [paths]` (`laravel live:fmt`) formats the `.html` templates in
  place, as gofmt does Go: one style, no options. It indents two spaces
  per element and `{{if}}`/`{{range}}` block, and script and style bodies
  by their brackets; it never joins or splits lines, and `<pre>` and
  `<textarea>` keep their text. `live lsp` formats the same way (the editor's
  Format Document), so a general HTML formatter, which wraps inside
  `{{ }}` and pads strings, can be turned off for these templates.
- A string compared with a space at its edge (`{{if eq .Layout " grid"}}`,
  `{{ Tone == " destructive" }}`) never matches: usually an HTML
  formatter's doing. The editor warns at the string, and with
  `Config.Dev` the engine logs it once as the templates load.
- `live overlay` prints the overlay file, for
  `GOFLAGS=-overlay=$(live overlay)` in scripts and CI.
- `live register` (`laravel live:register`) writes the registrations into the packages as
  `zz_live_register*.go` instead. Commit them: plain `go build` and
  `go test` then register the components without the overlay. Starting
  `live dev` or `laravel live:dev` switches back to the build overlay
  and removes generated registration files, including the imports file.
  Handwritten files stay in place. Modules that require Vuka keep their
  registrations in the source tree because its Go shim uses its own overlay.
- Each main package of the app gets a registration file that imports every
  component package, so a package used only from templates needs no
  blank import.
- `live clean` removes this project's overlay.
- `live install [--dry-run] [--version v]` (`laravel live:install`) sets
  liveview up in a go.laravel.com app, or finishes a setup left part done:
  the Go modules, the package in `bootstrap/app.go`, a layout that loads
  the live entry, the ui kit's styles in `resources/css/app.css`, the frontend setup of `live:init`, `npm install` and the
  `live` command. A step already done is left alone; an app with nothing
  missing is reported installed and not changed. `--dry-run` shows the
  diffs.
- `live vet [-json]` (`laravel live:vet`) reports every mistake in the
  templates, then runs `go vet`. See [Debugging](#debugging).
- `live help` lists the commands.
- `live doctor` (`laravel live:doctor`) checks the setup without changing
  it and exits non-zero on a problem, naming the command that fixes it.
- `live sync` (`laravel live:sync`) copies the npm package from the Go
  module go.mod resolves into `.live/npm/laravel-go-liveview` (the files
  its `package.json` lists: the client, the Vite plugin, the ui kit's
  scripts and styles) and points `package.json` at it
  (`"laravel-go-liveview": "file:./.live/npm/laravel-go-liveview"`). A
  version already copied is left alone; a `replace`'s folder is copied
  again when its files change. `live dev`, `live build`, `live init`,
  `live install` and `live upgrade` do it themselves, with `npm install`
  when `node_modules` doesn't link to the copy yet; run it before `npm ci`
  in CI or a Dockerfile, where no other live command runs first.
  `.live` is gitignored. A `package.json` that links the package elsewhere
  (`file:../laravel-go-liveview`, a checkout) is left as it is.
- `live add <component>... [--dry-run] [--force] [--list] [--from module] [--dir handlers/components]`
  (`laravel live:add`) copies components from a kit (liveview's ui by
  default) into the app, to change as its own. A component comes with its
  package (`live add dialog` copies the ui package), the kit's packages
  it imports and the scripts its templates load; the app's imports of
  what was copied move to the copy. Each copied Go file starts with
  `// live:add <module> <package> <version>`, which `live upgrade` and
  `live doctor` read to say when the kit has changed what a copy came
  from. `--force` replaces a copy (with `--dry-run`, it shows the diff).
- `live upgrade [version]` (`laravel live:upgrade` in an app) moves every
  liveview dependency to one version, the latest when none is given: the
  Go module (`go get`), the npm package's copy in `.live/npm` (moving a
  `package.json` that installed it from GitHub to the copy), and the
  `live` command itself, which the editor runs. Then it runs `live:init`. The library is fetched from GitHub
  (`GONOPROXY`), so a tag just pushed arrives at once, and it is still
  checked against the checksum database. Restart `live:dev` and reload
  the editor after it. The versions started again at v0.1.1; the higher
  numbers of the earlier line are retracted. Moving an app that still has
  liveview in several modules, it first folds
  it onto the one module: it drops `.../laravel`, `.../liveotel` and
  `github.com/liveforge/liveui` from `go.mod`, rewrites liveui's imports
  to the ui package (`ui.X` in Go, `"live/ui"` in templates,
  `laravel-go-liveview/ui/css` in stylesheets) and uninstalls the `liveui`
  npm package. Other component kits move with it (one go.mod requires,
  one npm installed, or one `live add` copied from): each to its newest
  release whose go.mod accepts the new version, or to the one named as
  `kit@v1.2.0`. Copies are left alone; those the kit (or the ui package)
  has since changed are listed.
- `live types` writes TypeScript types for component scripts into
  `.live/types` (gitignored), and `live dev` keeps them current from then
  on. See [Types](#types).

## Editor support (VS Code)

```sh
go install github.com/liveforge/laravel-go-liveview/cmd/live@latest
cd editors/vscode && npm install
```

In VS Code, run **Developer: Install Extension from Location…** and pick
`editors/vscode`. The extension gives you:

- completion for component tags (adding the import) and their props,
  events, handler names, `{{.Fields}}` (inside `{{range}}`, the item's
  fields, also for `range stream`), template functions and keywords;
- the same for a component's `:prop="…"` expressions, read with the dot
  that holds where the tag stands;
- the `:if`, `:else-if`, `:else` and `:for` directives on component and
  slot tags, and a `:for`'s variables in completion, hover and
  go-to-definition on its tag and inside it;
- `async` on the tag of a component with a `Mount`, which go-to-definition
  opens, an error where it can't be, and `Loading` in its template;
- hover and go-to-definition, from the template (a `:prop` and an
  `@event` handler included) to the Go code;
- in `<script setup>`: the keys of `props` with their types, handler names
  in `push("…")`, and the names in scope;
- the load-time errors as you type, plus `range stream` over a field that
  isn't a `live.Stream`, and `range` over one that is.
- quick fixes: on a handler the struct doesn't have, **Create handler**
  writes the method (parameters typed from the call's arguments); on an
  attribute of a component tag that isn't a prop, **Add field** adds it
  to the component's struct;
- rename on a handler renames the Go method and its calls in the
  template together.

Other editors can run `live lsp` as an HTML language server.

## Config

| Field | Default | Meaning |
|---|---|---|
| `Templates` | required | an `fs.FS`; every `*.html` file is parsed |
| `Funcs` | none | extra template functions; they win over the two below |
| `PureFuncs` | none | functions whose result depends on their arguments only: a part calling them is still skipped while its values don't change |
| `ContextFuncs` | none | `func(ctx) template.FuncMap`: functions that need the render's context (the page's request, or each message's on events); livelaravel registers them for the app's plain views too |
| `Layout` | the one component embedding `live.Layout`, else a minimal document | the component that wraps a page on its first render (see below) |
| `Prefix` | `/_live` | where `Runtime()` is mounted |
| `SessionTTL` | 1 minute | how long a session waits for its browser to join, or to rejoin |
| `MaxSessions` | 10000 | sessions a process holds, pending or joined; negative for no cap. When full, the oldest pages no browser has reached yet (and expired ones) are dropped; if none can be, a new page answers 503 with `Retry-After`, logged once |
| `DrawingMemory` | 32 MiB | bytes of markup kept to use again, for all visitors together (see Performance); negative keeps none |
| `EventRate`, `EventBurst` | 20 a second, bursts of 60 | messages a session's browser may send (events, patches); a negative `EventRate` turns it off. One over the limit doesn't run: it fails with "Too many events." (status 429, through `ErrorText`). A browser that keeps on is disconnected: its websocket closes (policy violation), an HTTP POST answers 429 and the browser retries with backoff. A presign counts too |
| `MaxMessage` | 1 MiB | the largest message the browser may send over the websocket or an HTTP POST: a larger websocket message closes it, a larger POST answers 400. Uploads have their field's `max` instead |
| `ErrorText` | `PublicError` text, else a generic message | the text a visitor sees for a failed event; any other failure is logged with `slog` (the app's log, the terminal with `LOG_CHANNEL=stderr`), with a panic's stack under `Dev`. A value the browser sent that doesn't fit its field shows plainly (`live: Count: must be a number`); under `Dev`, with the JSON decoder's text |
| `Failure` | `ErrorText`, and the error's page under `Dev` (livelaravel: the framework's) | `func(ctx, err) live.Failure`: how a failed callback shows (text, status, page, redirect), and reports it |
| `PageError` | the error's text (livelaravel: the framework's error page) | answers a page whose first render failed |
| `Dev` | false | re-parses templates on every render and shows full errors |
| `Owner` | the owner cookie (livelaravel: the session and user) | `func(*http.Request) string`: names who a request comes from; a session takes a websocket, an event or an upload only from the owner of the request that rendered its page (see [Transports](#transports)) |
| `NoOwnerCookie` | false | with no `Owner`, sets no owner cookie: anyone who knows a session's id may join it, as before. Only for a client that keeps no cookies |
| `OwnerValid` | none (livelaravel: the session is still in the store, with the same user) | `func(r *http.Request, owner string) bool`: whether an open websocket's or event stream's owner still is; asked before each websocket message and every minute. On false the browser reloads and the session ends |
| `NoCompression` | false | sends pages and replies as they are; otherwise they are gzipped for a browser that takes it |
| `NoTracking` | false | turns off skipping unchanged parts (see Performance) |
| `Transport` | by use | pins `"websocket"`, `"sse"` or `"http"` (see Transports) |
| `SameRoute` | same path | `func(a, b *url.URL) bool`: which addresses patch instead of navigate |
| `Within` | none (livelaravel: the page's route) | runs each callback after the first render inside a request to the page's address; returns where to send the browser when that request answers instead |
| `Go` | a goroutine (livelaravel: `laravel.Background`) | runs work the engine starts in the background, such as `Connected` |
| `Inject` | none (livelaravel: `Services`) | fills a page's or component's dependencies before `Mount`/`Init` and on each callback |
| `Bus` | this process only | a `live.Bus` that carries `Publish` to the app's other servers (`livelaravel.RedisBus`) |
| `Observer` | none | hears every event's handler, time and bytes, for metrics (see [Observability](#observability)) |
| `Presign` | none | signs a storage URL for a `live.Upload` field tagged `upload:"direct"` (see [Uploads](#uploads)) |
| `StatUpload` | none | what storage holds at a direct upload's key, checked against what `Presign` signed (see [Uploads](#uploads)) |
| `DeleteUpload` | none | removes a direct upload `StatUpload` refused |
| `StrictHandlers` | false | the browser calls only handlers a template or script names, plus `Handlers` (see [Events](#events)) |
| `Handlers` | none | handler names the browser may call under `StrictHandlers` that no template names |
| `Middleware` | none | `func(live.HandlerFunc) live.HandlerFunc` wrappers around every event (see [Middleware](#middleware)) |
| `NoSecurityHeaders` | false (livelaravel: true) | leaves out the headers a page's response gets unless its handler or the host set them first: `X-Frame-Options: SAMEORIGIN`, `X-Content-Type-Options: nosniff`, `Referrer-Policy: strict-origin-when-cross-origin`. Scripts, stylesheets and JSON replies keep `nosniff` (see [Security headers and CSP](#security-headers-and-csp)) |
| `Nonce` | none (livelaravel: `vite.CSPNonce`) | `func(r *http.Request) string`: the Content-Security-Policy nonce of `r`'s response, added as `nonce="…"` to every `<script>`, `<style>` and stylesheet `<link>` the engine writes |

### Security headers and CSP

A page's response (its first load, a navigate's reply, the development
error and debug pages) gets `X-Frame-Options: SAMEORIGIN`,
`X-Content-Type-Options: nosniff` and
`Referrer-Policy: strict-origin-when-cross-origin`, each unless the
handler or the host's middleware set it first. A page another site
frames, such as an embeddable product widget, sets
`NoSecurityHeaders: true`, or its own `X-Frame-Options` before the page
answers. Under livelaravel the framework's `SecurityHeaders` middleware
sets them, and a route leaves them out with
`.Without(middleware.SecurityHeaders{})`.

The engine sets no Content-Security-Policy: the app writes its own and
hands the engine its nonce. Every inline tag the engine writes carries
it (the page's scripts, the `<Suspense>` fallback's style, the error and
debug pages' styles), and live.js gives it to the `<style>` elements it
adds and to the scripts a navigate brings, when they carried the
reply's nonce:

```go
type nonceKey struct{}

func withCSP(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		nonce := rand.Text()
		w.Header().Set("Content-Security-Policy", "script-src 'nonce-"+nonce+"' 'strict-dynamic'; "+
			"style-src 'self' 'nonce-"+nonce+"'; object-src 'none'; base-uri 'none'")
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), nonceKey{}, nonce)))
	})
}

lv, _ := live.New(live.Config{
	Templates: os.DirFS("views"),
	Nonce: func(r *http.Request) string {
		n, _ := r.Context().Value(nonceKey{}).(string)
		return n
	},
})
mux.Handle("/products", withCSP(lv.Page(func() any { return &Products{} })))
mux.Handle("/_live/", withCSP(lv.Runtime()))
```

With livelaravel, the app's middleware calls `vite.WithCSPNonce`, as for
its other views; `cspNonce` gives the same value to its own tags.

What the policy still has to allow:

- `style=""` attributes in the app's templates (an island's `$style`
  among them) need `style-src-attr 'unsafe-inline'`; the engine writes
  none itself, and live.js sets styles through `el.style`, which a policy
  allows.
- An island's `<link rel="modulepreload">` carries no nonce. Under
  `'strict-dynamic'` the preload is refused but the module still loads,
  imported by the nonced script; `'self'` in `script-src` allows both.
- Component and page scripts, islands and the runtime load as files
  under `Prefix` or from Vite: `'strict-dynamic'` (or `'self'` and the
  Vite origin) allows them. An island framework that compiles templates
  in the browser, as Vue's full build does, needs `'unsafe-eval'`.

## Event options

- Modifiers: `prevent`, `stop`, `self`, `once`, `debounce.300ms`,
  `throttle.300ms`, and keys (`enter`, `escape`, `space`, `tab`, arrows,
  `delete`, `backspace`, single letters).
- Events: `click`, `dblclick`, `submit`, `change`, `input`, `keydown`,
  `keyup`, `focus`, `blur`, `mouseenter`, `mouseleave`. `lv:click` is an
  alias of `@click`.
- Client commands: `js.show`, `js.hide`, `js.toggle` (a selector, and a
  [transition](#element-transitions) name if you like), `js.focus`,
  `js.focusFirst` (a selector), `js.addClass` / `js.removeClass` /
  `js.toggleClass` (a selector and a class), `js.setAttr` (or `js.set`; a
  selector, an attribute and its value), `js.removeAttr` /
  `js.toggleAttr` (a selector and an attribute), `js.dispatch` (a
  selector and an event), `js.text` (a selector and text), `js.navigate`
  and `js.patch` (a URL). They change the page at once; the server's
  patch then sets it as the server has it.
  You can chain several, then a handler:
  `@click="js.hide('#menu'); Save"`.
- From a handler, package `js` has the same commands, typed:

  ```go
  live.Push(ctx, js.Show("#modal").Transition("fade"), js.Focus("#name"))
  ```

  `js.Navigate(url)` and `js.Patch(url)` move like an `lv-navigate` link
  (see [Navigation](#navigation)), as `live.PushNavigate` and
  `live.PushPatch` do. An address with a script scheme (`javascript:`,
  `data:`) is never followed: the server doesn't send it and the browser
  doesn't go there, so a user's value can't run script as a redirect. A `js.Cmd` also marshals inside a
  [`live.Send`](#sending-to-browser-code) message. `live.Command` still works.
- While an event is in flight, its element has `aria-busy="true"`,
  `data-loading` and the `lv-busy` class.

### Element transitions

`lv-enter="fade"` plays the `fade` transition when a patch adds the
element; `lv-leave="fade"` plays it before a patch removes it. The
classes are the ones [page transitions](#page-transitions) use:

```html
<li :for="_, row := range Rows" id="row-{{ row.ID }}" lv-enter="fade" lv-leave="fade">{{ row.Name }}</li>

<style>
  .fade-enter-active, .fade-leave-active { transition: opacity .3s }
  .fade-enter-from, .fade-leave-to { opacity: 0 }
</style>
```

- The first paint plays no enter transition; patches do.
- `js.show('#m', 'fade')` and `js.Show("#m").Transition("fade")` play
  the same classes.

### Loading states

```html
<span lv-loading="Save">Saving…</span>
<button @click="Save" lv-loading="Save" lv-loading.attr="disabled">Save</button>
<table lv-loading lv-loading.class="opacity-50">…</table>
```

- `lv-loading="Save"` shows an element while `Save` runs, and hides it
  from the first paint until then. Several names: any of them. No name:
  any event of the page.
- `lv-loading.class` adds classes instead, `lv-loading.attr` an
  attribute, and `lv-loading.remove` hides the element while it runs.

## Navigation

Put `lv-navigate` on a link, a GET form or any element around them, such
as the layout's `<body>`, and moving between pages needs no page load:

```html
<nav lv-navigate>
  <a href="/users?page={{ Next }}">Next</a>   <!-- same page: a patch -->
  <a href="/orders">Orders</a>              <!-- another live page: a navigate -->
</nav>
```

```go
func (p *Users) HandleParams(u *url.URL) { p.Page, _ = strconv.Atoi(u.Query().Get("page")) }
```

A page, layout or nested component can read the live address directly.
Declare an exported field of type `*url.URL`. Its name is up to you.

```go
type Users struct {
    live.LiveComponent
    URL *url.URL
    Request *web.Request // optional, supplied by livelaravel
}

func (p *Users) Next(ctx context.Context) error {
    q := p.URL.Query()
    q.Set("page", "2")
    live.PushPatch(ctx, "?" + q.Encode())
    return nil
}
```

Each field gets its own snapshot before initialization, events and rendering.
Use `{{ URL.Path }}` in a template. Editing the snapshot does not navigate.
Keep `HandleParams` to reload data after a patch. The field alone does not
enable patching. Query parameters still need validation.

The request is also the live context: pass it to a query, or to
`live.Emit`, `live.PushPatch` and the rest, in an event, in `Connected`
and in a patch's `HandleParams`. A form component needs nothing else:

```go
func (f *LevelForm) Save(r *web.Request, in Form) error {
    row := models.Level{Name: in.Name}
    if err := model.Create(r, &row); err != nil {
        return err
    }
    return live.Emit(r, "saved", row.Name)
}
```

The Laravel request belongs to the current operation. Read it inside the
hook or handler and avoid retaining it for background work. Use the URL
field for the current live address. Both injected types are excluded from
component props and browser state. Use `live:"-"` on an application-owned
field to opt out.

- **Patch:** on a page with `HandleParams`, an address with the page's
  path keeps the page and its state. `HandleParams` runs, and only what
  changed is sent; the route's middleware doesn't run again. The address
  changes once the reply is applied. A page without it is navigated to.
- **Navigate:** another live page that loads no script or style this one
  lacks is fetched in place; its route's middleware runs as on any
  request. The page's root is swapped in whole, and the layout around it
  is morphed: its nodes stay, so a sidebar keeps its scroll and an input
  its text. The new page renders into the session the browser already
  has, whatever its transport, so the reply is a diff like an event's:
  markup the browser was sent before (a page header, a table's rows)
  costs only its values. The layout comes as its changes from the last
  navigate (a new title, a moved `aria-current`), or whole on the first.
  The old page's live components go and the new page's mount, as on a
  load; a page needing another transport gets a session of its own.
  Anything else is a full load.
- **Fields kept in the address.** Tag a page's or live component's
  field `live:"url"` and it is read from the query string before `Mount`
  and on each patch, and an event that changes it replaces the address
  (no new history entry). No `HandleParams` needed:

  ```go
  type Users struct {
  	live.LiveComponent
  	Query Query `live:"url"` // ?search=…&sort=…&page=…
  }
  type Query struct {
  	Search string
  	Sort   string
  	Page   int
  }
  ```

  A struct keeps each plain field (string, bool, number) under its
  kebab-case name, or its `url:"…"` tag; `live:"url=u"` keys them
  `u.search`, `u.sort`… for two tables on one page. A zero value leaves
  the address; a key missing from it leaves its field as it is.
- Back and forward work, and restore the scroll position.
  `lv-navigate="replace"` replaces the history entry; `lv-navigate="off"`
  opts a link out. Modified clicks, `target` and `download` keep the
  browser's behaviour.
- While a navigate takes over 150 ms, `<html>` has the `lv-navigating`
  class and a 2px `.lv-progress` bar shows.
- `lv-prefetch` on a link, or around links, fetches another page while
  the pointer rests on it (or a finger touches it), so the click shows it
  at once. A prefetched page is used within 10 seconds.

### Page transitions

A navigation keeps the page on screen until the next one is in hand,
so the screen never goes blank while the server answers. Once the wait
shows (150ms, when the progress bar appears) the page dims, and the next
one fades in from there; a quick reply swaps with no fade. Name another
transition with `lv-transition`, on the page's top element or anything
around it in the layout, and write its classes as for Vue's
`<Transition>`:

```html
<main lv-transition="slide">…</main>

<style>
  .slide-enter-active, .slide-leave-active { transition: all .2s ease }
  .slide-enter-from { opacity: 0; transform: translateX(16px) }
  .slide-leave-to { opacity: 0; transform: translateX(-16px) }
</style>
```

- The classes are `NAME-leave-from`, `-active`, `-to` on the old page while
  the next one loads, then `NAME-enter-from`, `-active`, `-to` on the new.
- JavaScript hooks instead of classes:
  `Live.transition("slide", { leave(el, done) { … }, enter(el, done) { … } })`
  (or return a promise).
- A named transition's leave runs while the next page loads, so one that
  hides the page (`opacity: 0`) leaves the screen blank for as long as
  the server takes.
- `lv-transition="none"` turns it off. The default, `lv-page`, marks the
  waiting page `lv-page-wait` (dimmed under `html.lv-navigating`) and
  enters with `lv-page-enter-from` and `-active`; restyle those to change
  it. Under reduced motion it dims and swaps without fading.

## Loading after the first paint

A page's `Connected(ctx)` runs once, when its browser joins, and what it
changes is sent as a patch. Load slow data there, and show a placeholder
until it arrives:

```go
func (p *Report) Connected(ctx context.Context) error {
	rows, err := slowQuery(ctx)
	p.Rows, p.Loaded = rows, true
	return err
}
```

```html
<ul :if="Loaded"><li :for="_, r := range Rows">…</li></ul>
<div :else class="skeleton"></div>
```

It doesn't run again when a dropped connection rejoins.

### Suspense

`<Suspense>` is built in, so it needs no import. On the first paint it
shows its fallback. Once the browser joins, the page renders again with
the content, so the components inside run their `Init` only then. Each
component loads its own data, and the page needs no `Loaded` flag.

```html
<Suspense>
  <OrdersTable />
  <slot:fallback><div class="skeleton"></div></slot:fallback>
  <slot:error><p>Couldn't load the orders.</p></slot:error>
</Suspense>
```

If the content fails, the error slot shows instead: a component's `Init`
returned an error, or a method returned one. A method that returns
`(string, error)` shows its string (`{{.Total}}`) and fails on its error.
The error is reported as a failed event's is, and with `Config.Dev` (in
a go.laravel.com app, debug mode) its page opens over the live page.
Without an error slot, the page fails as it would without Suspense.

- The fallback stays invisible for its first 200ms, keeping its space:
  content that loads sooner replaces it without a flash of skeleton.
- Without a fallback, nothing shows until the join.
- `<Suspense eager>` starts the page's deferred values the content reads
  (see Deferred values) with the first paint, so they are ready, or
  nearer, when the browser joins. A visitor that never joins, such as a
  crawler, still costs those queries.
- On a navigate the browser is already there: the page's deferred values
  load first, and when they come within 150ms the content shows at once,
  without the fallback.
- Suspense blocks nest, and a component's template can use them.
- Outside a live page, such as in a plain view, the content renders at
  once.

### Deferred values

A method that takes a `context.Context` and returns a value and an
error is read in the template as a field. Inside `<Suspense>` it runs
after the browser joins.

```go
func (p *Dashboard) Stats(ctx context.Context) (Stats, error) {
	return loadStats(ctx, p.UserID)
}
```

```html
<Suspense>
  {{with .Stats}}<p>{{.Users}} users</p>{{end}}
  <slot:fallback><div class="skeleton"></div></slot:fallback>
  <slot:error><p>Couldn't load the stats.</p></slot:error>
</Suspense>
```

The value is loaded once per session and kept across events. To load it
again, call `live.Reload` in a handler:

```go
func (p *Dashboard) Refresh(ctx context.Context) error {
	live.Reload(ctx, "Stats") // no names: all of them
	return nil
}
```

- The page's deferred values load in parallel after the join. A
  component's load when it renders.
- An error shows the nearest error slot and isn't kept, so the next
  render tries again. A panic is an error.
- Outside `<Suspense>` the method runs during the render, so it delays
  the first paint.
- A stateless component's values are kept per place and props: other
  props load them again.
- Read it as `.Stats` or `$.Stats`; a value in a variable (`$p.Stats`)
  isn't deferred.
- It is kept even when the fields it reads change. A value worked out
  from the fields every render is a method without the `ctx`
  (`func (p *Levels) FormAction() string`); one that needs the `ctx` (a
  route lookup) is reloaded by the handlers that change what it reads
  (`live.Reload(ctx, "FormAction")`). With `Config.Dev`, a kept value is
  checked again after its page's or component's fields change, and a log
  warning names it when it would now be another.
- The page must be one `Page` names, or a registered component. Methods
  run concurrently, so they shouldn't write the struct.

### Loading from the request

A method that takes a `*web.Request` and returns a value and an error is
a page's data, as a route's index action answers it. The template reads
it as a field:

```go
func (p *Orders) Orders(r *web.Request) (ui.Rows[models.Order], error) {
	q := ui.QueryOf(r.URL.Query())
	page, err := model.Query[models.Order]().Paginate(r, pagination.Page{Number: q.Page, Size: q.PerPage})
	if err != nil {
		return ui.Rows[models.Order]{}, err
	}
	return ui.Rows[models.Order]{Items: page.Items(), Total: page.Total(), Query: q}, nil
}
```

```html
<DataTable :rows="Orders" noun="order">…</DataTable>
```

- It loads when the page opens, and again when the page's address changes
  (`live.PushPatch`, a redirect to the page, Back and Forward) and when a
  handler returns `web.Back()`. Other events keep the value;
  `live.Reload(r, "Orders")` loads it again.
- The page needs no `HandleParams` to move its address in place. One that
  has it keeps it, and it runs before the load.
- A live component can load the same way.
- It returns a value, so it is never an event handler: the browser can't
  call it.
- `ui.Rows[T]` holds a page of rows, their total and the query they
  answer. A `DataTable` given one needs no `:query`, `:total` or
  `@query`: search, sort and paging move the address (`q`, `sort`, `dir`,
  `page`, `per_page`), keeping its other parameters. Two tables on a page
  would share them, so give the second its rows with `@query`.
- It takes one round trip: the reply to the click brings the page at its
  new address. So does any handler that moves the page within its own path
  with `live.PushPatch` or a redirect.
- In a test, `page.Find("#next").Click().Follow()` goes where the click
  moved the address.

### Background work

A slow query started by a click shouldn't freeze the page. Make the
field a `live.Async[T]` and start the work: it runs in its own
goroutine while the page keeps answering events, and its result is
patched in when it returns.

```go
type Report struct{ Sales live.Async[[]Sale] }

func (p *Report) Refresh(ctx context.Context) error {
	from := p.From // read the page here, not in the work
	p.Sales.Start(ctx, func(ctx context.Context) ([]Sale, error) {
		return p.db.Sales(ctx, from)
	})
	return nil
}
```

```html
<div :if="Sales.Loading" class="skeleton"></div>
<p :else-if="Sales.Err != nil">{{ Sales.Err }}</p>
<ul :else><li :for="_, s := range Sales.Value">…</li></ul>
```

- `Loading`, `Value`, `Err` and `Done` (a run finished, none running)
  read the field. A new run keeps the old `Value` until it finishes.
- The work takes its inputs as arguments or a closure and returns its
  result. It must not change the page, which events change while it
  runs. Its error is the field's (`Err`), not the page's; a panic is an
  error.
- Its `ctx` has the request's values, and is cancelled when `Start`
  runs again, on `Cancel()`, or when its page or live component goes.
  `Set(v, err)` gives the field a value at once.
- Started in `Mount` or a component's `Init`, the work runs once the
  browser joins, so the first paint isn't held up; the field is
  `Loading` until then.
- The field belongs to a page or a live component (a stateless
  component renders anew each time). A page on the HTTP transport opens
  the event stream for the result.

### A Mount in the background

The page waits for a component's `Mount`, so it is drawn with what `Mount`
found. Where that is slow, `async` on the tag draws the component at once,
from its props, and runs the same `Mount` in the background:

```html
<FacilityForm v-bind="editing" />        <!-- waits, the default -->
<FacilityForm v-bind="editing" async />  <!-- shows at once -->
```

```html
<p :if="Loading">Refreshing…</p>
```

- **What the user types stays.** The values `Mount` found fill only the
  inputs the user hasn't changed.
- **Events wait.** A click or a submit in the component, Save among them,
  goes to the server once it has loaded.
- **A failure shows in the component**, with a **Try again** button
  (`.lv-load-error`, to style); until it loads, its events don't run. The
  message is a `live.PublicError`'s, or the general one, as for a handler.
- New props run `Update`, or `Mount` when there is none, in the background
  too, and cancel the run before. So does closing the component. `Mount`
  gets a `ctx` that is cancelled: pass it to the queries.
- `Mount` runs on a copy, put in place in one step once it is done. As in
  `live.Async`'s work, its `ctx` has the request's values but not the
  session: `live.Send` and the like don't work in it.
- `Loading` in the template is true while it runs. A field or a method of
  that name on the component wins. The root has `data-lv-loading`
  meanwhile, for CSS.
- **A quick load shows no skeleton.** An element with `:if="Loading"`
  stays out of sight for the first 200 ms, so a load that ends sooner never
  flashes it. `delay` on the tag sets its own, in milliseconds, and `0`
  shows it at once; `Config.LoadingDelay` sets the app's:

  ```html
  <ResultDetails :id="id" async delay="500" />
  ```

  The wait is the browser's alone: the load starts at once, and a test sees
  `Loading` straight away. It is for `:if` (and `:else-if`) on an element or
  a component; on a `<template>`, or as `{{ if Loading }}`, it shows at once.
  A prop of the component's named `delay` wins over it.
- `:async="expr"` decides as it draws; a prop named `async` wins over it.
- On a page's first paint, `Mount` runs once the browser joins. A test
  waits for it with `Receive()`.
- It needs a live component with a `Mount` or an `Update`, and without
  `live.Async`, `live.Stream` or `live.Upload` fields. `Init` isn't run in
  the background.

## Component rules

- `default:"…"` sets a prop's default, and `live:",required"` makes it
  required. An `Init()` method runs before props are set.
- A prop whose type has a `Values()` method listing its values takes
  only those: an option set.

  ```go
  // InputType is the kind of value an Input takes.
  type InputType string

  const (
  	Text  InputType = "text"
  	Email InputType = "email" // checked for an @ by the browser
  	Date  InputType = "date"
  )

  func (InputType) Values() []InputType { return []InputType{Text, Email, Date} }
  ```

  A template that passes another value (`<Input type="emial">`) fails
  when it loads, with a did-you-mean, and so does a `default` the set
  doesn't list. A bound value (`:type="Kind"`) of the set's own type
  passes; one converted from a plain string is checked as it renders. The
  same check covers a handler's arguments and form fields, `live:"url"`
  fields (an unknown value keeps the default) and client fields, so one
  type serves the prop, the form and the address. `live lsp` completes
  the values inside the attribute with their constants' comments,
  underlines one the set doesn't list, and lists them on hover, for the
  app's components and a kit's alike. A string, int or other type without
  `Values` stays free.
- A number or a bool passed to a string prop is its text:
  `:value="Level"` gives an `Input` "3" for an `int` 3.
- A field of a nil pointer is an error that names the pointer. Check it:
  `{{ Obj != nil ? Obj.Name : "" }}`, or put `:if="Obj != nil"` around.
- An empty `live.Node` is false in `{{if}}`. Slots render with the
  caller's dot.
- Fallthrough: `class` is appended to the root element's, and other
  attributes replace. With several root elements, mark one with `attrs`.
  An attribute the root element can't take is an error, unless the struct
  has a `live.Attrs` field to collect it. `on*` attributes never fall
  through, `srcdoc` is an error, and a URL attribute (`href`, `src`, …)
  that isn't relative, http(s), mailto or tel is written `#ZgotmplZ`, as
  html/template writes it.
- Pages sit in any folder except a `components` one, named by their base
  name. Beside Go files, an `.html` is a page only if a struct there owns
  it (`counter.html` and `Counter`) or it defines templates, as a layout
  does; other views are left alone. Elsewhere, a template that fails to
  load and imports no component (like an Inertia `app.html`) is skipped,
  and routing it as a live page reports its error at startup.
- Imports: a page may hold a `<script setup>` of imports only, of
  components and (with the Vite plugin) islands. With the
  Vite plugin, an `@/` path that is no template is left to Vite's alias. Slot
  content uses the imports of the file it's written in. An `<x-card>` tag
  is an error that names the import to add.
- A page file is the template of the page it's named after, so
  `counter.html` belongs to `Counter` and `order_edit.html` to
  `OrderEdit`. As in html/template, its `{{define}}`s are templates of
  their own, and the text outside them is the page: a page may render a
  layout with `{{template "layout" .}}` and define its blocks. A file of
  `{{define}}`s alone (layouts, partials) is no page. Other top-level
  templates are pages too.
- Everything html/template parses works, and stays right as events
  change the data: `{{template}}`, `{{block}}`, variables and `=`,
  `{{break}}`/`{{continue}}`, `{{else if}}`/`{{else with}}`, ranging over
  ints and iterator funcs, `{{- trim -}}`, comments, and literal braces
  for Vue (`` {{`{{ x }}`}} ``). A `<Tag>` inside an action, a
  `<script>`, a `<style>` or a `<textarea>` is not a component.
- A partial called with any dot (`{{template "row" .}}` inside a
  `{{range}}`) may hold components, slots, `@events` and the context
  functions; its `.` and `$` are the call's data, as in Go. A component's
  template may hold `{{define}}`s and `{{block}}`s too, and a prop takes
  any pipeline (`:items="slice .Rows 0 3"`).
- A page in a folder also answers to its dotted path, as the framework's
  views do: `{{template "posts.teaser" .}}` renders `posts/teaser.html`.
  `dict` passes several values: `(dict "Post" . "Compact" true)`.
  `{{dump .}}` writes a value as Go does, with `Config.Dev` only.
- Field typos are caught when the templates load: `{{.Titel}}` in a
  page's or a component's template (on its own dot or `$`) is
  "OrderShow has no field or method Titel (did you mean Title?)". With
  `Config.Dev` the page that draws it fails with the error (livelaravel
  shows it on the debug page) until the file is fixed, while the rest of
  the app runs; without it, it is logged as a warning.
- With `Config.Dev` no template error stops the app: one that doesn't
  parse is logged at startup and fails each render, so the page shows it,
  and the next render after the fix draws again. Without `Config.Dev` it
  stops the app, so a broken build never serves.
  Paths through maps, interfaces and `{{range}}`/`{{with}}` bodies are
  left to the render.
- A live component's template is one element. DOM events on its tag
  (`@click`) are refused, because they belong inside its template. Events
  in slot content still go to the caller.
- An event that a parent doesn't handle with `@name` is ignored.

## Layouts

### Import a document component

Run `live new layout AdminLayout handlers/layouts` or
`laravel make:live-layout AdminLayout handlers/layouts`. A stateless layout
needs only the component marker.

```go
type AdminLayout struct {
    live.Component
}
```

In `admin_layout.html`, put the page content inside the document body.
LiveView supplies the title as escaped text and the children as rendered
markup. It inserts its runtime scripts in the head.

```html
<!doctype html>
<html lang="en">
<head><title>{{ Title }} · Admin</title></head>
<body>
  <main>{{ Children }}</main>
</body>
</html>
```

Import the layout in a page and use it as the only outer element.

```html
<script setup>
  import AdminLayout from "@/handlers/layouts/admin_layout"
</script>

<AdminLayout title="Academic Levels">
  <h1>Academic Levels</h1>
  <button @click="Add">Add</button>
</AdminLayout>
```

A literal `title` takes precedence over the page’s `Title() string` method.
For a dynamic title, omit the prop and use that method. You can declare
`Title string` with a default and `Children live.Node` explicitly. The
default applies when the page supplies no title.

The imported document overrides `Config.Layout`. A conflicting page
`Layout()` is an error. Keep document components at the page root.
Ordinary wrappers like cards can appear inside them. Page events update
the content within the layout. Navigation renders the destination’s
document with the new request context, including the title and navigation
links. A layout that embeds `live.Component` is drawn anew each time; give
it state and events of its own by embedding `live.LiveComponent`.

### Layouts with state

A layout that embeds `live.LiveComponent` is a live layout: a sidebar that
opens, an unread count, a search box. `live new layout AdminLayout --live`
(`laravel make:live-layout AdminLayout -live`) writes one.

```go
type AdminLayout struct {
	live.LiveComponent
	SidebarOpen live.State[bool]
	Unread      int
	URL         *url.URL // the page's, kept current
}

func (l *AdminLayout) ToggleSidebar(ctx context.Context) error {
	l.SidebarOpen.Set(!l.SidebarOpen.Get())
	return nil
}

func (l *AdminLayout) Connected(ctx context.Context) error {
	live.Listen(ctx, "inbox", func(ctx context.Context, m Message) error {
		l.Unread++
		return nil
	})
	return nil
}
```

```html
<body>
  <button @click="ToggleSidebar">Menu</button>
  <aside :if="SidebarOpen">…</aside>
  <a href="/inbox">Inbox ({{ Unread }})</a>
  <main>{{ Children }}</main>
</body>
```

- **Its state stays** while the browser moves between pages that use the
  same layout inside `lv-navigate`. A full page load, another layout, or
  signing in or out starts a new one.
- **Its events draw the layout alone.** The page isn't mounted or drawn
  again, and what is typed in its forms stays. The browser gets what
  changed in the document around the page. A part the event didn't change
  keeps what scripts did to it.
- **Live components inside it** (a `Dialog`, a `DropdownMenu`) keep their
  state too, and its forms show their errors, with `method="post"` or not.
- `Mount(ctx)` runs once, `Update(ctx)` at each move to another page, and
  `Connected(ctx)` once, when the browser has joined: where to `Listen`.
- An event runs through the current page's route and its middleware, then
  the layout's own guard (`Permission() string`, as a page's), then the
  handler.
- The template needs a `<body>`: events around the page are heard there.
  Streams, page scripts (`ref`) and `<Suspense>` fallbacks are the page's:
  a layout is drawn whole. Files uploaded in a layout go at the next move,
  as a page's do.
- A page in a live layout has a session, even one with nothing live of its
  own, and uses the websocket unless `Transport` says otherwise. Pinned to
  `"http"`, what the server pushes comes with the next event.
- In a test, `page.Layout()` finds, sees and calls what is around the page:
  `page.Layout().Find("#menu").Click().AssertSee("Reports")`.

### Select a layout by name

A named layout embeds `live.Layout`. Its template is a
whole document. The page is its `Children`, and its `Title`, if it has
one, is the page's `Title()`.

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
<head><title>{{ Title }}</title></head>
<body><Nav />{{ Children }}</body>
</html>

<script setup>import Nav from "@/components/nav"</script>
```

- The one layout is used without config. With several, `Config.Layout`
  names the one pages use, like `"AppLayout"`, and a page with a
  `Layout() string` method picks its own:
  `func (*Dashboard) Layout() string { return "AdminLayout" }`. A name
  that is no layout fails when the page is routed, with a did-you-mean.
- A layout's `Init(ctx)` gets the request's context, so it can read the
  signed-in user (in a go.laravel.com app, `livelaravel.Request(ctx)`).
- live's scripts go in `<head>` before the layout's own, after an import
  map. A layout's `<script>` tags stay where they are; its `<script
  setup>` holds imports only.
- The layout renders once, on the first load; events re-render the page.

A component can embed another instead of `live.Component`: it renders its
own template, then the embedded component's around it, as its
`Children`. A kit's layout extends that way:

```go
type Layout struct {
	kit.Layout                       // kit.Layout embeds live.Layout
	Title      string `default:"My app"`
	Children   live.Node
}
```

```html
<!-- layout.html: rendered as <kit.Layout><Card>…</Card></kit.Layout> -->
<Card :title="Title">{{ Children }}</Card>
```

- Fields of the same name and type as the embedded component's props
  (`Title`) pass down to it. Its defaults apply too.
- The embedded component's root element takes the caller's attributes.
- A layout another layout embeds is never picked on its own. The embedded
  component also still works as a tag: `<Shell title="…">…</Shell>`.

### A component as the root

A template's root may be another component, for a stateless component and a
live one alike:

```html
<!-- product_form.html: ProductForm, a live.LiveComponent -->
<Dialog :open="Open">
  <slot:title>Add product</slot:title>
  <form id="product" @submit="Save">…</form>
</Dialog>
```

```html
<ProductForm :open="open" size="lg" class="wide" @saved="Saved" />
```

- What isn't a prop of `ProductForm` falls through to `Dialog`, as in Vue:
  `size` is a prop there, so it takes it, and over what the template
  passes; `class` adds to the template's and to the `<dialog>`'s; the rest
  lands on the `<dialog>`. It goes on through as many components as there
  are, and an attribute none of them takes is an error.
- A `live.State` prop doesn't fall through: give the outer component a
  field for it and pass that on, as `Open` above.
- A stateless component whose root is a live one takes no DOM event
  (`@click`): it would be the inner one's.
- With several roots, mark the component `attrs` to make it the one.
- A live component, or one with a script, is drawn inside `<lv-c>`, the
  element its updates replace. It is `display: contents`, so it draws no
  box, and takes none of the caller's attributes. CSS sees it in between:
  `.toolbar > .button` doesn't match a button in one. So the root can't be
  a component that draws a `<tr>`, `<td>`, `<li>`, `<option>` or another
  element that needs its own parent; that is an error, and the element
  goes in the template itself.

## Component script rules

- In scope in `<script setup>`: `el` (the root element), `props`,
  `onMount(fn)` (a function it returns runs on destroy), `onUpdate(fn)`,
  `onDestroy(fn)`, `onDisconnect(fn)`, `onReconnect(fn)`,
  `on(name, fn)`, `push(event, args)`, `call(event, args)`,
  `set(prop, value)` (a `live.State` prop, see [Shared state](#shared-state)) and
  `listens(event)`: whether the caller handles an event this live
  component emits (`<Dialog @close="Reset">`), so the script sends it
  only when someone gets it. Variables belong to the instance.
- Setup needs one root element, the one attributes fall through to. When
  the root is another component, `el` is the `<lv-c>` around it, which has
  no box: `el.firstElementChild` is the element drawn.
- Imports at the top of setup are hoisted into the module. Without Vite,
  relative imports of `.js` files resolve beside the template and are
  served under `/_live/f/`; a package name needs an import map in the
  layout. The plugin's `views` option (`resources/views`) is where it
  looks for templates.
- A patch leaves the attributes a script set on its root element. Mark
  the root `lv-ignore` when the script owns its children too.
- A script with `src`, a non-JavaScript `type`, or `inline` stays in the
  HTML. Scripts in page templates and the layout are not moved.
- A component has at most one `<script setup>` and one plain `<script>`.

## Observability

Each event logs through `slog` at Debug (in development, as a line at Info):
page, handler, time and the reply's bytes. For metrics, set `Config.Observer`; `liveotel` (its own
module) reports to OpenTelemetry:

```go
live.Config{Observer: liveotel.New(otel.GetMeterProvider())}
```

- An `Observer` has one method, `Event(ctx, live.EventStats)`, with the
  session, page, component, handler, duration, bytes and error text.
- In development, mount the debug page as pprof is mounted:
  `http.Handle("/_live/debug/", lv.Debug())`. It lists the sessions, and
  for each its fields, live components and recent events, as a page or as
  JSON. It answers only with `Config.Dev`. A go.laravel.com app has it at
  `/_live/debug` already (see [Debugging](#debugging)).

## Debugging

Most mistakes show before the app runs, and the rest show in the terminal.
Both work the same for a person and for a coding agent.

**Before it runs.** `live vet ./...` (`laravel live:vet`) checks every
template against your Go code, then runs `go vet`:

```text
products.html:24:15: Products has no field or method Row (did you mean Rows?)
products.html:28:15: Button has no prop "varient" and <button> takes no such attribute (did you mean variant?)
products.html:29:49: Delete takes 1 arguments, the template passes 0
```

- It lists every mistake at once and exits 1 when there is one, so run it
  in CI. A `hint:` is advice, and doesn't fail it.
- `live vet -json ./...` prints one object a line: `file`, `line`, `column`,
  `severity` (`error` or `warning`) and `message`.
- The editor shows the same as you type.

**While it runs**, with `APP_DEBUG=true` (`Config.Dev`), each event is a
line in the app's log, beside its requests:

```text
LIVE    200  /products Products.Delete  3.1ms
LIVE    422  /products ProductForm.Save [name price]  1.7ms
```

That is the page, the handler, and for a 422 the fields that failed. An
error a script throws in the browser is logged there too, with its stack:
`browser: products edit: Cannot read properties of undefined`.

**The state of the open pages** is at `/_live/debug` in a go.laravel.com
app with `APP_ENV=local` and `APP_DEBUG=true`. It lists the sessions, and
for each the page's fields, its live components and theirs, and the last
events. As JSON:

```sh
curl -H 'Accept: application/json' http://localhost:8000/_live/debug
curl -H 'Accept: application/json' 'http://localhost:8000/_live/debug?s=SESSION'
```

Fields named for a password, secret or token are hidden. Elsewhere mount it
yourself (see [Observability](#observability)); it answers only with
`Config.Dev`.

**A failed test** says what the page's error was, with the template's line:
`GET /products: status 500: live: products.html:27: …`.

**Coding agents.** In an app with `.agents/skills`, `live install` and
`live upgrade` add `.agents/skills/live-pages/SKILL.md` and list it in
`AGENTS.md`. It says where the installed version's docs are, and to use the
commands above. It is written once and is yours to change.

## Performance

Nothing here needs setting up. One line in your own table component, a
few `id`s and small habits in the templates get the most out of it.

One cell of a 1,000-row table changes:

| | |
|---|---|
| Bytes sent | about 70 |
| Server time per event | 0.9 ms |
| Memory per open tab | about 190 KB, of which 44 KB is the rows' own data |

A page with the `ui` kit's `DataTable`, 50 rows:

| | |
|---|---|
| First page, new rows | 2.4 ms |
| First page, rows drawn before for anyone | 0.4 ms |
| A click elsewhere on the page | 0.07 ms on the server, about 1 ms in the browser |

They were measured on an Apple M1 Pro.

### Making a page fast

- **Give rows an `id`** (or a `key`) on their first element. A reordered
  list then moves its items, and the browser changes one row alone.
- **Embed `live.Pure` in your own table component**, when its methods read
  only its fields and arguments. The `ui` kit's `DataTable` has it.

  ```go
  type DataTable struct {
  	live.LiveComponent
  	live.Pure
  	Rows    any
  	Columns []Column
  }
  ```

  A click elsewhere on the page then leaves the table alone, and its rows
  are drawn once for all visitors. If its template calls a method of
  another type, such as `{{ column.Classes }}`, embed it in that type too.
- **Embed it in a row's type** whose methods the cells call
  (`{{ row.FullName }}`), and in the small components they draw, when those
  read only their fields.
- **Leave it out where a method reads something else**: the clock, a
  package variable, the database. `Expired()`, which compares with
  `time.Now()`, is one. It would keep its old answer. Tests fail when a
  page shows one whose answer changed.
- **Give functions values, not rows**: `{{ Label(row.Status) }}` is used
  again for other visitors, `{{ Label(row) }}` is drawn for each.
- **Use a [`ref`](#page-scripts)** for what needs no server:
  opening a dialog, switching a tab. It changes at once.

`Engine.Untracked()` says what can't be skipped, and why; with
`Config.ReportUntracked` it is logged as the app starts.

### How it works

- **Patches.** Templates render to trees. The static markup is sent once
  per connection, then only the values that changed. Loops send keep,
  skip, move and new-item steps. Long strings are sent once and then
  referred to by id, or patched by tokens when they change a little. Each
  live component has its own tree, so an event in one sends nothing for
  the others.
- **Compiled templates.** The first time a template is drawn it is turned
  into Go functions, which draw it about 2.5 times as fast as
  `html/template` does. What it writes, and its errors, are the same.
  Nothing has to be built or generated. `LIVE_COMPILE=0` has
  `html/template` draw everything, to compare.
- **Skipped parts.** Each `if`, `with` and `range`, and each item of a
  range, is skipped on an event when the fields it reads haven't changed.
  A part that calls a method, a template or one of your functions (unless
  it is in `Config.PureFuncs`) always runs. A part that draws a component
  is skipped too, while the props and slot contents it passes stay the
  same, when the component is pure: stateless, no `Init`, no deferred
  method, no field besides its props, slots and `Attrs`, and a template
  that reads only its fields and calls only pure functions and pure
  components. Tests, and runs with `LIVE_VERIFY=1`, render in full after
  each event and fail if a skip was wrong. `Config.NoTracking` turns
  skipping off.
  A part that only asks whether two plain values are equal depends on the
  answer: with `{{ r.ID == Selected ? "sel" : "" }}` in each row, choosing
  another draws the two rows whose answer changed, not the whole table.
- **Held live components.** When a parent draws again, a live child whose
  template reads only its fields (no method, no impure function, no other
  live component) isn't drawn again while those fields and its
  attributes hold what the browser last got. Its own events still draw
  it as usual.
- **`live.Pure` components.** One that embeds `live.Pure` is held like
  those, also when its template calls its methods and it takes
  `live.Slot[T]` columns, as a table does. What the columns read of the
  page is checked before each draw: its fields, what its methods answer,
  and context functions such as `can`. When a cell calls a method of a
  type without `live.Pure`, the table is drawn each time, as the method
  may read the clock.
- **Drawn once for everyone.** What a table's cells, a `live.Pure`
  component and a list item with components in it drew is kept the second
  time it is drawn, and then used for every visitor for whom everything it
  was drawn from is the same.
  - What differs between visitors is a drawing of its own. The page's
    methods and context functions such as `can` are called again for each
    visitor, so nobody sees a button meant for someone else.
  - A cell that calls a method of a type without `live.Pure` is drawn each
    time. Named strings (`type Status string`), and types of the standard
    library such as `time.Time`, need nothing.
  - All visitors share one store of `Config.DrawingMemory` bytes, 32 MiB
    unless you set it; a negative number keeps none. What no one asked
    for in ten minutes goes.
  - Tests, and runs with `LIVE_VERIFY=1`, draw each such part again and
    fail when it differs.
- **Memory.** For each open tab the server keeps the page's Go values, and
  hashes of what the browser shows. The page's HTML is kept only until the
  browser has joined. The static markup, and the drawings used again, are
  kept once for the process.
- **What always runs.** `Engine.Untracked()` lists the parts that can't
  be skipped, each as `file:line:col: why`, such as `draws <RowMenu>,
  which has an Init hook` or `calls icon, which isn't pure`, and the live
  components that draw again with their parent, such as `<Clock>: draws
  again with its parent: it calls its method Now`. With
  `Config.ReportUntracked` the list is logged at load and whenever it
  changes; it is off by default.

## Browser and reconnects

- On a first visit the page's script is fetched with `live.js`, and over
  HTTP a click made while the page is joining is sent at once, without
  waiting for the join's reply.
- `live.js` is served minified (about 29 KB compressed), and as written
  with `Config.Dev`. After changing `client/live.js`, run `go generate .`
  to write `client/live.min.js`; a test fails until you do.
- The browser works only on what changed. Of a component whose tree
  changed it parses the part around the change, and leaves the nodes of
  the rest alone: a counter above a table of 200 rows takes about 1 ms.
  When a script or the user changed something there since (an attribute, a
  typed value that isn't bound), the component is drawn whole that once,
  which puts it back to what the server has. What a component's own script
  changed in its markup stays when the patch is elsewhere: an open menu
  stays open.
- When a patch changes only some items of a loop (up to 250), and each
  item is one element with an `id`, the browser morphs those elements
  alone. Give long tables' rows an `id`. Don't change the DOM inside a
  live page from other JavaScript, except under an element marked
  `lv-ignore`.
- When the socket drops, the client joins again with backoff, HTTP
  carrying the page meanwhile (see [Transports](#transports)). The server
  keeps the session for `Config.SessionTTL` and sends every tree as it now
  is. The first join takes the page's first render when nothing changed
  since, and leaves the page as it is. Events made while offline are sent
  after the client rejoins. If the session is gone, after a deploy or a long sleep for example, the page
  mounts again in place: it is fetched and its root swapped, without a
  reload, so the scroll position and `live:"url"` fields stay. When the
  page's owner changed, or its scripts and styles did, it reloads.
- What the user typed survives that: bound fields come back
  through `bind:`, and each `@submit` form's inputs are filled again
  (and checked again where the form has `validate`). Passwords, files
  and hidden inputs are not kept.
- State the form implies, such as rows the user added, comes back
  through a `Recover` method taking the form's type. It is checked when
  the page is registered, like `Mount`. The values bind as the form's
  `@submit` would: fields tagged `live:"-"` or `json:"-"` stay empty, a
  form with rules is validated and isn't recovered when it fails, and
  under `StrictHandlers` the handler must be one the browser may call:

  ```go
  func (p *OrderEdit) Recover(ctx context.Context, f OrderForm) error {
  	p.Form = f // the rows come back with the values
  	return nil
  }
  ```

## Transports

Every transport carries the same messages and the same diffs; the server
keeps what the browser holds, and versions on each patch let the browser
ask for every tree again if a reply went missing.

| The page has | Transport |
|---|---|
| live components | websocket, with HTTP POST and SSE standing in whenever it isn't up |
| a `Connected` hook | SSE for what the server sends unasked, HTTP POST for events |
| neither | HTTP POST: each event's reply carries its diff |

- **When the websocket isn't up**, events go over HTTP and what the
  server sends unasked comes over server-sent events. That is so while it
  first connects (after a second, or at once when the user does
  something), when it can't open, when it opens and nothing comes
  through, and when it drops. The page keeps its state and doesn't
  reload, and a websocket that comes up later takes over between two
  messages.
- **When a connection dies without the server hearing of it** (a laptop
  that slept, another network), the page takes its session back at once.
  Only that load of the page can: a copy of it in another tab gets a
  session of its own.
- **With no network at all**, what the user does waits and is sent when
  the network is back. Nothing reloads meanwhile.
- `Config.Transport` pins the first choice. A proxy that holds back server-sent events
  falls back to long polling.
- Messages go one at a time. A POST that fails is sent again with its
  ref, and the server answers it from its last reply instead of running
  the handler twice.
- POSTs need a same-origin `Origin` and a JSON body, and pass the same
  owner check as the socket. Same origin means the host and, where the
  server knows it, the scheme: `https` on a TLS connection, else a
  proxy's `X-Forwarded-Proto`; an `http://` page can't post to an
  `https://` one. The socket and the event stream check it too. The client sends the `XSRF-TOKEN` cookie as
  `X-XSRF-TOKEN`, as Axios does.
- A session belongs to the browser that rendered its page: knowing its
  id (`data-lv-session`) is not enough to join it. With no
  `Config.Owner`, the first page sets a random cookie, named after
  `Prefix` (`_live_owner`), HttpOnly, SameSite=Lax, `Path=/`, and Secure
  over TLS or behind a proxy that sends `X-Forwarded-Proto: https`. Every
  POST, upload, event stream and websocket join must carry it.
  `Config.Owner` names the owner instead, such as a session id and a
  user id; livelaravel does.
- A websocket or event stream stays open on the request it opened with,
  so `Owner` can't see a sign-out after that. `Config.OwnerValid` can:
  it is asked before each websocket message and every minute, and on
  false the browser is told to reload (`why: "owner"`), the socket
  closes and the session ends.

  ```go
  live.Config{
  	Owner: func(r *http.Request) string { return shop.SessionID(r) },
  	OwnerValid: func(r *http.Request, owner string) bool {
  		return shop.SessionActive(r.Context(), owner) // not signed out since
  	},
  }
  ```
- Runtime serves them under `Prefix`: `POST /s/{id}`, `GET /s/{id}/events`
  and `GET /s/{id}/poll`.
