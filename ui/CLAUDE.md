# ui: liveview's component kit

The kit of reusable components that ships with liveview, as its `ui` package. Apps import them from `"live/ui"` (`import { Button } from "live/ui"`) or copy them in with `live add`.

## What it is for

liveview pages need the same parts again and again: buttons, fields, dialogs, menus, tables. Without a kit each app hand-builds them per page, and they drift apart in look, accessibility and behaviour. The ui package is that set built once, the way shadcn/ui is for React: server-rendered components that work without JavaScript first, with scripts adding the rest, styled with Tailwind and the app's own colour tokens, and copyable into an app (`live add`) when it needs its own version. An app should never have to write the markup of a common control itself.

It is part of liveview's one module, released with the engine at one version, in two halves:

- **The Go package** `github.com/liveforge/laravel-go-liveview/ui`: each component's struct and its `.html` template, registered when an app imports the package.
- **The npm package** `laravel-go-liveview`: the components' scripts (`ui/*.js`), styles (`ui/css/`) and the root `live-kit.json` (`"dir": "ui"`), which tells the Vite plugin where the kit is.

## Layout

- `ui/`: every component, in one package. A component is `<name>.go` and `<name>.html` side by side.
- `ui/internal/icon`: the SVG icons the components draw. Kit templates can't rely on an app's `icon` helper, so a component exposes a method returning `icon.SVG(...)`.
- `examples/ui/`: a Laravel for Go app (its own `go.mod`, liveview from `../..`, the npm package from `file:../..`) with one page per component showing each variant and state, and feature tests in `examples/ui/tests/feature`. Keep a component's page and tests in step with it.
- A component's script (when it needs one) is `ui/<name>.js`, loaded by relative path from its template's `<script setup src="./<name>.js">`.
- `ui/css/ui.css`: the components' classes. `ui/css/theme.css` supplies default colour tokens for apps without their own.

## Working on a component

Every change a user can see is checked by eye with the user, not only by tests:

1. Run the example app (`cd examples/ui && npm run build && go run . serve --port 8766`, or `laravel live:dev`) and open the component's page in the built-in browser (the Browser pane: `preview_start` with the page's URL), brought to the front so the user sees it.
2. Show the one component being worked on: its page, and the state that changed (click it into loading, submit the form so the error shows).
3. Ask the user how it feels and what to change (look, spacing, states, wording) before moving on to the next component or calling it done. Apply the feedback and show it again.

## Rules

- **See what exists before adding anything.** Before a new component, prop, option, script, class or helper, read what the kit already has: `ui/` (`ls ui/*.go`, and the README's list), `ui/css/components/*.css`, `ui/internal/icon`, the shared pieces (`tone.go`, `field.go`, Button's classes, `dialog.js`'s `openDialog`, the popover panels in `dropdown_menu.js` and `combobox.js`) and the example pages. Extend or reuse what is there (a prop on an existing component, an existing tone or option set, the same script pattern) rather than adding a near-copy; a new component is for something no existing one does. Also check what the engine itself already gives (`live.State`, `show`, `error`, `set`, `lv-ignore`, form errors) before writing it again in the kit.
- **Components follow liveview's rules.** Each is a struct embedding `live.Component` or `live.LiveComponent`, with `<name>.html` beside it in the same package.
- **Registration files:** `ui/zz_live_register.go` registers each component and embeds its templates and setup scripts. Run `go run ../cmd/live register` in `ui/` after adding one (it also writes `zz_live_register_imports.go` into the module's other mains: delete those, they aren't tracked), and `go run ../../cmd/live register` in `examples/ui/` for the app's own; never edit them by hand.
- **Template syntax:** write templates in liveview's Go syntax (`{{ Title }}`, `:open="Open"`). A condition or loop around a whole tag goes on the tag as a directive: `<p :if='Footer != ""'>`, `:else-if`, `:else`, `<li :for="_, x := range Items">`, and `<template :if>` / `<template :for>` for several tags. Keep `{{ if }}` for what isn't a tag (text, a slot's value, an attribute inside a tag) and `{{ with }}`. A slot that passes a value is a `live.Slot[T]` whose `T` names its props with `live:"name"` tags (DataTable's `Cell`: `row`, `index`, `last`), taken with `v-slot="{ row }"`, never `as`. A slot tag belongs to the nearest component around it, so components nest freely (a DropdownMenu in a column, a DataTable in a Card).
- **One root element.** A `<script setup>` (inline, or `src="./x.js"` for a long one) follows it. The script's `el` is the element marked `attrs` when there is one (Input's `<input>`, Combobox's `<select>`), else the root: write `el.matches("select") ? el : el.querySelector("select")` and reach the wrapper with `closest`.
- **Scripts and patches.** A patch morphs the server's markup into the page, so what a script does to it must survive that:
  - Never set an `id` on an element the server drew: the client pairs elements by id, and one it didn't send makes it draw the element (and the field around it) anew. Link elements for ARIA by element (`ariaLabelledByElements`, `ariaControlsElements`, `ariaDescribedByElements`), not by id.
  - Attributes a script sets stay only on its own root (and on elements marked `lv-ignore`); on other elements set them again in `onUpdate`.
  - Elements a script fills (a trigger, a panel, a note) are in the template marked `lv-ignore`, not created and appended: an extra child makes the client draw its parent anew.
  - A floating panel opens as a popover (`popover="manual"`, `showPopover()`), in the top layer, where a dialog's transform or overflow can't move or clip it; keep it inside the component (or the dialog) so it isn't inert behind a modal. DropdownMenu and Combobox are the references.
- **Imports:**
  - A kit template imports another kit component by its full Go package: `import Button from "github.com/liveforge/laravel-go-liveview/ui"`. Never use `@/` paths, which mean the app's root.
  - Scripts import each other by relative path. npm packages they need (sweetalert2) go in `package.json` `dependencies`.
- **Known options are option sets.** A prop that takes one of a fixed list (a variant, size, tone, type) has a named type with constants and a `Values()` method listing them, never a plain `string` with the list in a comment:

  ```go
  // InputType is the kind of value an Input takes.
  type InputType string

  const (
  	Text  InputType = "text"
  	Email InputType = "email" // checked for an @ by the browser
  )

  func (InputType) Values() []InputType { return []InputType{Text, Email} }
  ```

  liveview then refuses any other value when templates load, and the editor completes the values with each constant's comment, so write a comment where the choice needs explaining. Name the type after the component and prop (`ButtonVariant`, `ButtonSize`, `InputType`), keep it beside the component, and give the prop a `default` from the list. Free text (labels, placeholders) stays `string`.
- **Text is the caller's.** Labels, hints and other words a component shows are slots (`<slot:icon>`, children) or props, never strings built in Go.
- **State:** what holds a component open is a `live.State[bool]` passed as `:open`, tagged `live:",show"`. The component closes itself by setting it false (the script's `set("open", false)`), so callers write no Close handler.
- **Styling:**
  - Classes the kit defines start with `lu-` (`lu-button`, `lu-input`, `lu-field-error`), so they can't clash with an app's own.
  - Colours come from the shadcn tokens (`background`, `foreground`, `primary`, `muted`, `popover`, `border`, `ring`, `destructive` and their `-foreground` pairs), never hard-coded hex. A token a new style needs goes into `ui/css/theme.css` too.
  - Styles live in `ui/css/components/<group>.css` (button, input, date-picker, forms, display, actions, overlays, layout), each in `@layer components`; `ui/css/ui.css` imports them and names the package's files with `@source`, so Tailwind sees the classes its templates use. `TestEveryOptionHasItsStyle` checks each option set's classes exist.
- **No app concerns.** No feature flags, permissions, routes or Laravel types in the kit. The app decides whether to draw a component and passes URLs as props.
- **Form fields find their own error.** A component that is a form field (it takes a `Name`) shows the form's error for that name by itself, as Flux, Nuxt UI and shadcn's Form do: its template reads `error .Name .Bag`, an `Error` prop given by the caller wins, `NoError` turns it off and `Bag` picks a named form's errors. Never make the caller pass `:error='error("…")'`. The field marks itself `aria-invalid`, points `aria-describedby` at its message, gives the message `role="alert"`, and lets the error replace its hint; liveview clears all of that while the user edits the field (`data-lv-edited`, so style the invalid look with `:not(:has([data-lv-edited]))`) and focuses the first invalid field after a failed submit. Input is the reference.
- **Copyable.** `live add` copies a package with the packages it imports from the kit and the scripts its templates load, then rewrites the kit's import paths.
- **Examples and doc comments use a neutral subject: an online store** (orders, products, customers, suppliers, invoices, deliveries), with placeholder names like Northwind or Contoso and `example.com` addresses. Never recruitment or hiring (applicants, vacancies, employers, permits, interviews, salaries), and nothing tied to one country's government or IDs.
- **Comments:** keep them few, for a non-obvious why; doc comments on exported types say what the component is and show its use.

## Versions

The kit has no version of its own: a release of liveview (one tag, `vX.Y.Z`) ships the engine, the kit and the npm package together, so a component can use an engine change in the same pull request.

## Checks

```sh
gofmt -l ui
go vet ./ui/...
go test ./ui/...
cd examples/ui && go test ./tests/feature   # DATABASE_URL=postgres://…/laravel
npm pack --dry-run                          # in the repository root
```

The example app's feature tests render each component's page with `livetest`. A change to a style is checked in the browser as above.
