# Without Laravel

Liveview also works without the framework. You'll build a task list that
checks its input, updates without a page reload and stays the same in
every open tab. You need Go 1.27 or newer, and to know Go structs and
HTML. You don't need Node or any JavaScript.

This guide is for an app on plain `net/http`, or a router built on it. In
a Laravel for Go app, follow [Getting started](getting-started.md).

## Create the project

```sh
mkdir tasks && cd tasks
go mod init tasks
go get github.com/liveforge/laravel-go-liveview
go install github.com/liveforge/laravel-go-liveview/cmd/live@latest
mkdir -p views/components
```

The last install gives you the `live` command. It builds your app and
restarts it when you save.

## Write a live page

A live page is a struct and a template. Start with a counter, the
smallest one there is. Its field is its state, and its method handles a
click.

```go
// main.go
package main

import (
	"context"
	"log"
	"net/http"
	"os"

	live "github.com/liveforge/laravel-go-liveview"
)

type Counter struct{ Count int }

func (c *Counter) Add(ctx context.Context, n int) error {
	c.Count += n
	return nil
}

func main() {
	lv, err := live.New(live.Config{Templates: os.DirFS("views")})
	if err != nil {
		log.Fatal(err)
	}
	http.Handle("/", lv.Page(func() any { return &Counter{} }))
	http.Handle("/_live/", lv.Runtime()) // the client script and its transports
	log.Println("http://localhost:8080")
	log.Fatal(http.ListenAndServe("localhost:8080", nil))
}
```

```html
<!-- views/counter.html -->
<h1>Count: {{ Count }}</h1>
<button @click="Add(1)">+1</button>
```

The template's name comes from the struct's: `Counter` is
`counter.html`, and `OrderList` is `order_list.html`.

## Run it

```sh
live dev
```

Open <http://localhost:8080> and click the button. Each click calls `Add`
on the server, which sends back only the new number.

If you misspell the handler, say `@click="Ad(1)"`, the app doesn't start.
The error names the file and the line, and suggests `Add`.

## Keep a list

Now the real page. Put this in a new file. A slice stands in for your
database.

```go
// tasks.go
package main

import (
	"context"
	"strings"
	"sync"

	live "github.com/liveforge/laravel-go-liveview"
)

type Task struct {
	ID    int
	Title string
	Done  bool
}

// store stands in for your database.
var store struct {
	sync.Mutex
	last  int
	tasks []Task
}

type Tasks struct {
	Tasks []Task
}

func (p *Tasks) Title() string { return "Tasks" }

// Mount runs before the page is first drawn.
func (p *Tasks) Mount() { p.load() }

func (p *Tasks) load() {
	store.Lock()
	defer store.Unlock()
	p.Tasks = append([]Task(nil), store.tasks...)
}

// Left is a method the template shows.
func (p *Tasks) Left() int {
	n := 0
	for _, t := range p.Tasks {
		if !t.Done {
			n++
		}
	}
	return n
}

// Add takes the form's fields by name.
func (p *Tasks) Add(ctx context.Context, f struct{ Title string }) error {
	title := strings.TrimSpace(f.Title)
	if title == "" {
		return live.Invalid("title", "Give the task a title.")
	}
	store.Lock()
	store.last++
	store.tasks = append(store.tasks, Task{ID: store.last, Title: title})
	store.Unlock()
	p.changed(ctx)
	return nil
}

func (p *Tasks) Toggle(ctx context.Context, id int) error {
	store.Lock()
	for i := range store.tasks {
		if store.tasks[i].ID == id {
			store.tasks[i].Done = !store.tasks[i].Done
		}
	}
	store.Unlock()
	p.changed(ctx)
	return nil
}

func (p *Tasks) changed(ctx context.Context) {
	p.load()
}
```

- `Mount`, `Title` and a few others are
  [lifecycle methods](reference.md#how-it-works). All are optional.
- `live.Invalid` puts a message on one field. The template shows it with
  `{{ error("title") }}`. A form can also have [rules](reference.md#forms)
  that run before the handler.

## Add a component and a layout

A component is a struct whose fields are its props. `Children` is what
goes inside its tag, and `Footer` is a named slot. A layout is the
component around the whole page.

```go
// components.go
package main

import live "github.com/liveforge/laravel-go-liveview"

type Layout struct {
	live.Layout
	Title    string `default:"Tasks"`
	Children live.Node
}

type Card struct {
	live.Component
	Title    string `live:",required"`
	Children live.Node
	Footer   live.Node
}

var (
	_ = live.Register[Layout]()
	_ = live.Register[Card]()
)
```

```html
<!-- views/layout.html -->
<!doctype html>
<html lang="en">
<head>
  <meta charset="utf-8">
  <meta name="viewport" content="width=device-width, initial-scale=1">
  <title>{{ Title }}</title>
</head>
<body>{{ Children }}</body>
</html>
```

```html
<!-- views/components/card.html -->
<section class="card">
  <h1>{{ Title }}</h1>
  {{ Children }}
  <footer :if='Footer != ""'>{{ Footer }}</footer>
</section>
```

The page imports the card and uses it as a tag:

```html
<!-- views/tasks.html -->
<script setup>
  import Card from "./components/card"
</script>

<Card title="Tasks">
  <form @submit="Add">
    <input name="title" placeholder="What needs doing?" aria-label="Task">
    {{ error("title") }}
    <button>Add</button>
  </form>

  <p :if="len(Tasks) == 0">Nothing to do.</p>
  <ul :else>
    <li :for="_, t := range Tasks" id="task-{{ t.ID }}">
      <button @click="Toggle(t.ID)">{{ t.Done ? "Undo" : "Done" }}</button>
      {{ t.Title }}
    </li>
  </ul>

  <slot:footer>{{ Left }} left</slot:footer>
</Card>
```

`:if` and `:else` draw one tag or the other, and `:for` repeats a tag. Their
values are Go expressions. See
[conditions on tags](reference.md#conditions-on-tags).

Give each item of a list an `id`, as here. A list that changes order then
moves its items and doesn't send them again.

Serve the new page. The `app` function is there so that a test can use it
too. Replace all of `main.go`, which also removes the counter; delete
`views/counter.html`.

```go
// main.go
package main

import (
	"log"
	"net/http"
	"os"

	live "github.com/liveforge/laravel-go-liveview"
)

func app() http.Handler {
	lv, err := live.New(live.Config{Templates: os.DirFS("views")})
	if err != nil {
		log.Fatal(err)
	}
	mux := http.NewServeMux()
	mux.Handle("/", lv.Page(func() any { return &Tasks{} }))
	mux.Handle("/_live/", lv.Runtime())
	return mux
}

func main() {
	log.Println("http://localhost:8080")
	log.Fatal(http.ListenAndServe("localhost:8080", app()))
}
```

Add a task, then try to add an empty one.

## Update every open tab

A page can listen for messages, and any code on the server can publish
one. In `tasks.go`, replace `changed` with this:

```go
type TasksChanged struct{}

func (p *Tasks) changed(ctx context.Context) {
	p.load()
	live.Publish(ctx, "tasks", TasksChanged{})
}

// Connected runs once the browser has joined the page.
func (p *Tasks) Connected(ctx context.Context) error {
	live.Listen(ctx, "tasks", func(ctx context.Context, _ TasksChanged) error {
		p.load()
		return nil
	})
	return nil
}
```

Open the page in two tabs and add a task in one. It appears in the other.
Messages stay in one process unless you set a bus; with several servers,
see [updates from the server](reference.md#updates-from-the-server).

## Test it

`livetest` drives the page as a browser would, without one:

```go
// tasks_test.go
package main

import (
	"net/url"
	"testing"

	"github.com/liveforge/laravel-go-liveview/livetest"
)

func TestTasks(t *testing.T) {
	c := livetest.New(t, app())
	page := c.Visit("/")
	other := c.Visit("/")

	page.Submit("Add", url.Values{"title": {""}}).AssertInvalid("title")
	page.Submit("Add", url.Values{"title": {"Buy milk"}}).AssertSee("Buy milk")
	other.Receive().AssertSee("Buy milk") // the second tab

	c.Visit("/").Find("#task-1 button").Click().AssertSee("0 left")
}
```

```sh
go test ./...
```

To ship one binary, embed the templates: add `//go:embed views` above
`var files embed.FS`, and pass `fs.Sub(files, "views")` as `Templates`.

## Where to go next

- [Events](reference.md#events): what a handler can take and return.
- [Forms](reference.md#forms): rules, `v-model` and forms in dialogs.
- [Components](reference.md#components): props, slots and imports.
- [Go syntax in templates](reference.md#go-syntax-in-templates):
  expressions, bound attributes, `:if` and `:for`.
- [Editor support](reference.md#editor-support-vs-code): completion, and
  the startup errors as you type.
