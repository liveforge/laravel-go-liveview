# laravel-go-liveview

Live, server-rendered pages for Go. A page is a Go struct and an HTML
template: a click calls a Go method, and the browser gets only what changed.
You write no API and no client code.

```go
type Counter struct{ Count int }

func (c *Counter) Add(ctx context.Context, n int) error {
	c.Count += n
	return nil
}
```

```html
<h1>Count: {{ Count }}</h1>
<button @click="Add(1)">+1</button>
```

**[Documentation](https://liveforge.github.io/laravel-go-liveview/)**

## Install

In a [Laravel for Go](https://laravel.com/go/docs) app:

```sh
go run github.com/liveforge/laravel-go-liveview/cmd/live@latest install
laravel make:live Counter handlers/pages
laravel live:dev
```

In any other Go app, run `go get github.com/liveforge/laravel-go-liveview`
and follow [Without Laravel](docs/without-laravel.md).

## What you get

- Forms with your validation rules, and routes, middleware and permissions
  that work as on any other page
- Components, slots and layouts, checked when the app starts
- A [UI kit](ui/README.md): buttons, fields, dialogs, tables
- Pages that update when someone else changes the data
- Vue and React components where you need them
- Tests without a browser, and completion in your editor

## Learn more

- [Getting started](docs/getting-started.md): build a products page, from
  install to test
- [Reference](docs/reference.md): every option and rule
- [Examples](examples): run one with `go run ./examples/counter`

To upgrade an app, run `laravel live:upgrade`. Open pages are kept in the
memory of the server that drew them.
