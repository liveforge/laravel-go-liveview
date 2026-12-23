# ui

liveview's kit of components, its `ui` package. They're live components with their templates and styles, so a page uses them like its own.

| | |
|---|---|
| **Actions** | [Button](#button), [ButtonGroup](#buttongroup), [DropdownMenu](#dropdownmenu), [Tooltip](#tooltip), [Toast](#toast) |
| **Fields** | [Input](#input) (with addons), [DatePicker](#datepicker), [Textarea](#textarea), [Combobox](#combobox), [Checkbox and Switch](#checkbox-and-switch) |
| **Overlays and sections** | [Dialog](#dialog), [AlertDialog](#alertdialog), [Tabs](#tabs), [Collapsible](#collapsible) |
| **Display** | [Badge](#badge), [Card](#card), [Empty](#empty), [Separator](#separator), [Skeleton](#skeleton), [Heading and Typography](#heading-and-typography), [Table](#table), [DataTable](#datatable) |
| **Layout** | [Row and Col](#row-and-col) |

Options a prop takes from a fixed list (a variant, a size, a tone) are checked when the template loads: a misspelt one is an error, not a silent default. Tones are neutral, info, success, warning and danger throughout.

## Install

Nothing to install beyond liveview: the kit is in its Go module and its npm package (`laravel-go-liveview`), at the same version. In the app's stylesheet, after Tailwind:

```css
@import "tailwindcss";
@import "laravel-go-liveview/ui/css/theme.css"; /* default colours; leave out when the app has shadcn tokens */
@import "laravel-go-liveview/ui/css";
```

Import components in a template from `"live/ui"` (short for `github.com/liveforge/laravel-go-liveview/ui`), in braces as Vue writes it (or one per line: `import Button from "live/ui"`). The Laravel package brings the kit, so `livelaravel.New` in `bootstrap/app.go`'s `Packages` is the only Go import it needs:

```html
<script setup>
  import {
    Button,
    Input
  } from "live/ui"
</script>

<form @submit="Save">
  <Input label="Email" name="email" type="email" required help="We'll send the receipt here." />
  <Button type="submit">Save</Button>
</form>
```

```go
laravel.Options{Packages: []laravel.Package{livelaravel.New(livelaravel.Config{Vite: true})}}
```

Without Laravel, import the package once so it registers: `import _ "github.com/liveforge/laravel-go-liveview/ui"`.

To change a component as the app's own, copy it in: `laravel live:add button` (`--list`, `--dry-run`).

## Button

`variant` primary (default), secondary, outline, ghost, destructive, link · `size` sm, md, lg, icon · `type` button (default), submit, reset · `disabled` · `loading` · `<slot:icon>` before the label, `<slot:trailing>` after it · `pressed` true, false (a toggle button, `aria-pressed`). Other attributes (`@click`, `name`, `value`, `data-close`) land on the `<button>`.

A button shows a spinner by itself while its request runs (liveview marks it `aria-busy`), and a submit button while its form sends. `loading` holds the spinner for work the server tracks beyond the click.

## ButtonGroup

Buttons joined into one control: `orientation` horizontal (default), vertical. With Button's `pressed` (`:pressed="View == 'list' ? 'true' : 'false'"`) it is a toggle group.

## Tooltip

A hint on hover and focus: `text` or `<slot:content>` · `side` top (default), right, bottom, left · the element it describes as its children. It is linked to that element with `aria-describedby`.

## Toast

A handler sends one, and the layout's `Toaster` shows it:

```go
live.Send(ctx, components.Toast{Title: "Invoice sent", Description: "The customer will get it by email.", Tone: components.Success})
```

`Toaster`: `position` bottom-right (default), bottom-center, top-right, top-center · `duration` (5000 ms) · `flash` (a session flash, shown without JavaScript too: `:flash='session("status")'`) · `flash-tone`. Browser code shows one with `LiveUI.toast({ title, description, tone })`.

## Input

`label` · `name` · `type` (text, email, password, number, tel, url, search, date) · `value` · `placeholder` · `help` · `error` · `no-error` · `bag` · `required` · `disabled` · `read-only` · `prefix`, `suffix` (text inside the field's edges, such as `+1` or `USD`) · `id` (from `name` by default) · `<slot:start>`, `<slot:end>` (a button or select joined to the field's edge). Other attributes (`autocomplete`, `min`, `@input`) land on the `<input>`. The label, hint and error are linked to the input for screen readers; an error replaces the hint and marks the field invalid.

An Input shows the form's error for its `name` by itself, from validation or the handler's `live.Invalid`: no `error` to pass. `error="…"` sets one by hand and wins, `no-error` turns it off, and `bag="login"` reads a named form's errors. With liveview v0.20.0 or later, editing the field also clears its error until the next submit, and a failed submit focuses the first invalid field.

## DatePicker

`mode` date (default), datetime, time, month, year · `name` · `value` · `min`, `max` · `minute-step` (5) · `placeholder` · `required` · `disabled` · `read-only`. Input draws one for `type="date"`, `datetime`, `time`, `month` and `year`.

Without JavaScript it is the browser's own field. With it, it is a text box that takes what people type (`15/12/2026`, `15/12/2026 2:30 pm`, `14:30`, `Dec 2026`, `2026`) and opens a calendar, month, year or clock panel; arrows, PageUp/PageDown, Home/End and Escape work in the panel, and days outside `min`..`max` can't be picked. The form always sends ISO (`2026-12-15`, `2026-12-15T14:30`, `14:30`, `2026-12`, `2026`), and `value`, `min` and `max` are written the same way. Needs liveview v0.20.0 or later, which ships a kit's component scripts.

## Textarea

`label` · `name` · `value` · `placeholder` · `help` · `rows` (3) · `max-length` (with a counter under it) · `auto-grow` · `required` · `disabled` · `read-only`, and the form's error by itself, as Input.

## Combobox

A searchable select for a list from the database: `label` · `name` · `value` · `:options` (`[]components.Option{Value, Label, Hint}`) or `url` (searched on the server: it gets `?q=` and answers a JSON list of options, or `{data: […]}`) · `fetch` (`search`, the default, asks the server for each search; `once` loads the whole list and searches it in the browser) · `selected` (the label of the value, for a `url` list) · `waiting` · `placeholder` · `search` · `empty` · `clearable` · `help` · `required` · `disabled`, and the form's error by itself.

It is a `<select>` first, so a form sends it with or without JavaScript; the script adds the search box, keyboard and a panel that opens over dialogs. `@change="Pick"` runs a handler when the user picks an option, with the field's value as on any `<select>`.

A `url` can name other fields of the form as `{name}`, so one list follows another: it is asked with their values, shows `waiting` while one is empty, and empties itself when one changes.

```html
<Combobox label="Country" name="country" :options="Countries" />
<Combobox label="City" name="city" url='{{ route "cities.index" "country" "{country}" false }}' fetch="once"
  waiting="Choose the country first." />
```

## Checkbox and Switch

`label` (or the label as children) · `description` · `name` · `value` · `checked` · `required` · `disabled`, and the form's error by itself. Checkbox also takes `indeterminate`; Switch is a checkbox with `role="switch"`. `@change="Compact"` lands on the `<input>`, so a Switch can save a setting as it flips.

## Dialog

`:open` (a page script's `ref`, or a `live.State[bool]`: it shows while true) · `size` sm, md (default), lg, xl, full · `backdrop` static (default: a click outside only nudges it), close · `<slot:title>`, `<slot:description>`, the body as its children, buttons in `<slot:footer>`. Escape, its × and any `data-close` button set the State false where its owner holds it, so there is no close handler to write. `@close="Discard"` runs your handler when the user closes it that way, not when you set `:open` false yourself: to reset a form, or note that they cancelled. It won't close while a form in it is sending, and gives the focus back to what opened it. It is centred on every screen.

With a page script the dialog opens and closes in the browser, without a round trip; the form still goes to Go:

```html
<script setup>
  const editing = ref(false)
  async function save(ctx) {
    if (!(await Save(ctx))) editing.value = false   // stays open with the errors otherwise
  }
</script>

<Button @click="editing = true">Edit</Button>
<Dialog :open="editing">
  <slot:title>Edit order</slot:title>
  <form id="edit-order" @submit="save">…</form>
  <slot:footer><Button type="submit" form="edit-order">Save</Button></slot:footer>
</Dialog>
```

Held in Go instead, `:open="Editing"` takes a `live.State[bool]` field, and `@submit="Save"` sets it false.

`close-on-save` closes it once the handler of a form component in it succeeds, so the handler writes no `live.SetRef(r, "open", false)`.

## AlertDialog

A yes-or-no question before something that can't be undone: `:open` · `tone` neutral, danger (a red button) · `action` ("Continue") · `cancel` ("Cancel") · `<slot:title>` · the text as its children · `@confirm`. Its button runs `@confirm` with a spinner and closes it; Cancel and Escape close it, and run `@close` when given. Like Dialog's, `:open` takes a ref (`<MenuItem @click="deleting = true">`, `<AlertDialog :open="deleting">`), and closing writes it.

## DropdownMenu

`label` (the button's text) or `<slot:trigger>` · `variant`, `size` as Button's (outline by default) · `align` start, end. Its children are `MenuItem` (a button: `@click`, `tone` neutral or danger, `shortcut`, `disabled`, `<slot:icon>`), `MenuLink` (the same with `href`), `MenuLabel` and `MenuSeparator`. It opens over everything, dialogs included; arrows, Home/End, typing a letter and Escape work in it.

## Tabs

`:value` (a `live.State[string]`: the page hears which tab is open and can switch it) or a plain `value` · `variant` line (default), segment · `@select="LoadTab"`: your handler gets the tab's value (`func (p *Orders) LoadTab(ctx context.Context, tab string) error`) when the user switches tabs, not when you set `:value`. Its children are `TabPanel`s: `value`, `label`, `count`, `disabled`. Without JavaScript the panels show one under the other, each under its heading.

Needs liveview v0.20.0 or later: a plain `value` fills the State, and a kit's scripts are shipped.

## Collapsible

A section that opens and closes, a `<details>`: `title` or `<slot:trigger>` · `open` (the server can open or close it; what the user opened stays), or `:open` with a `live.State[bool]` or a page script's ref, which the user's opening writes · `@toggle="LoadHistory"`: your handler gets whether it is now open (`func (p *Orders) LoadHistory(ctx context.Context, open bool) error`), to load its content the first time · the content as children.

## Badge

`tone` · `variant` soft (default), solid, outline · `dot` · `<slot:icon>` · the text as children.

## Card

`title` · `description` · `<slot:header>` (in place of both) · `<slot:action>` (beside the title) · the body as children · `<slot:footer>` · `flush` (no padding, for a table inside).

## Empty

What a list shows with nothing in it: `title` · `description` · `<slot:icon>` · buttons as children.

## Separator

`orientation` horizontal (default), vertical · `label` (text in the line: "or").

## Skeleton

A placeholder while something loads, for `<Suspense>`'s fallback: `shape` line (default), circle, block · `lines`.

## Heading and Typography

`Heading` `level` 1–4 (2 by default). `Typography` `variant` body (default), lead, large, small, muted, quote, code.

## Table

A styled `<table>` for a short list: `caption` · `dense` · `striped` · `<thead>` and `<tbody>` as children.

## DataTable

The frame of a table searched, sorted and paged on the server: a search box, headers that sort, the pager, rows per page and the empty state. It loads one page by emitting `query`, and its owner answers with the rows:

```html
<DataTable :rows="Orders" :query="Query" :total="Total" noun="order" @query="Load">
  <slot:header>
    <div class="lu-card-heading">
      <h2 class="lu-card-title">Orders</h2>
      <p class="lu-card-description">Every order from the online store.</p>
    </div>
  </slot:header>
  <slot:toolbar>
    <Button variant="outline" size="sm">Export</Button>
    <Button size="sm" @click="New">New order</Button>
  </slot:toolbar>

  <slot:column key="customer" label="Customer" sortable v-slot="{ row: o }">
    <div class="font-medium">{{ o.Customer }}</div>
  </slot:column>
  <slot:column key="city" label="City" sortable></slot:column>
  <slot:column key="total" label="Total" sortable numeric v-slot="{ row: o }">{{ o.Amount() }}</slot:column>
  <slot:column label="Status" v-slot="{ row: o }"><Badge :tone="o.Tone()">{{ o.Status }}</Badge></slot:column>

  <slot:empty>
    <Empty title="No orders match" description="Try another customer, product or city." />
  </slot:empty>
</DataTable>
```

- **Columns** are `<slot:column>` tags: `key` (what `sortable` sorts by), `label`, `sortable`, `numeric` (right-aligned), `class`, and the cell as the content. The content takes what it needs of the cell with `v-slot`: `{ row }` (the row of `:rows`), `{ index }` (its place on the page, so `Query.Offset() + index + 1` numbers it) and `{ last }`, renamed as `{ row: o }`. `as="o"` still names the row, and is deprecated. A column left empty shows the row's field named by `key` (`unit_price` is `UnitPrice`). Columns can come from Go instead: `:columns` with a `[]components.Column{Key, Label, Sortable, Numeric}`.
- **Rows**: `:rows` is a slice the table draws a `<tr>` for each, from its columns. Without it, the owner draws the `<tr>`s as the default slot.
- **Slots**: `<slot:header>` holds the title (or pass `title` and `description` for the plain one), `<slot:toolbar>` the buttons beside it, `<slot:empty>` what shows with no rows (by default `empty-title` and `empty-text`), and `<slot:footer>` replaces the "Showing 1–10 of 57 orders" line; rows per page and the pager stay.
- **Props**: `:query` (`components.TableQuery`: search, sort, desc, page, per page) · `total` · `searchable` · `placeholder` · `noun` (made plural in the summary) · `sizes`. `components.QueryOf(url.Values)` and `query.Values()` keep it in the URL; the example's Tables page is the reference.
- **Rows from the request**: give `:rows` a `ui.Rows[T]` (a method `func (p *Orders) Orders(r *web.Request) (ui.Rows[Order], error)`) and leave out `:query`, `:total` and `@query`: the table moves the page's address and the method runs again.

## Row and Col

A grid of twelve columns, for a form's fields or a page's cards. A Col takes `span` of the twelve (all of them by default) and wraps to the next line when the row is full:

```html
<Row>
  <Col span="12" md="8" row-span="2"><Card title="Lines">…</Card></Col>
  <Col span="12" md="4"><Card title="Customer">…</Card></Col>
  <Col span="6" md="4"><Card title="Shipping">…</Card></Col>
  <Col span="6" md="4"><Card title="Invoice">…</Card></Col>
</Row>
```

`Row`: `gap` none, sm, md (default), lg · `align` stretch (default: a Card fills its column, so cards side by side line up), start, center, end. `Col`: `span` 1–12 · `md`, `lg` (the span from 768px and 1024px up, as Bootstrap's `col-md-N`) · `start` (the column it begins at) · `row-span` 1–6.

## Examples

`examples/ui/` (in the repository root) is a Laravel for Go app with a page for each component in each of its variants and states, and tests for them:

```sh
cd examples/ui
npm install && npm run build
go run . serve        # http://localhost:8000
go test ./tests/...
```

## Versions

The kit is released with liveview: one tag, `vX.Y.Z`, versions the engine, the kit and the npm package. `laravel live:upgrade` moves them together, and moves an app off the separate `liveui` module it came from.
