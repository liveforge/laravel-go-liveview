// Package laraveldocs runs the examples of the framework's templates guide
// (https://laravel.com/go/docs/templates) in a live component.
package laraveldocs

import (
	"context"
	"fmt"
	"html/template"
	"regexp"
	"sort"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"go.laravel.com"
	"go.laravel.com/auth"
	"go.laravel.com/config"
	"go.laravel.com/laraveltest"
	"go.laravel.com/pagination"
	"go.laravel.com/routing"
	"go.laravel.com/str"
	"go.laravel.com/view"
	"go.laravel.com/web"

	live "github.com/liveforge/laravel-go-liveview"
	livelaravel "github.com/liveforge/laravel-go-liveview/laravel"
	"github.com/liveforge/laravel-go-liveview/laravel/livetest"
)

type user struct {
	ID       string
	Name     string
	Email    string
	Verified bool
}

func (u user) AuthIdentifier() string    { return u.ID }
func (u user) AuthPassword() string      { return "" }
func (u user) AuthRememberToken() string { return "" }

type order struct {
	ID     int
	Number string
	Status string
	Total  int
	Items  []string
}

// Guide is a live component with the data the guide's examples read.
type Guide struct {
	live.Component
	Title    string                        `live:"-"`
	Votes    int                           `live:"-"`
	User     *user                         `live:"-"`
	Guest    *user                         `live:"-"`
	Users    []user                        `live:"-"`
	Orders   []order                       `live:"-"`
	Tags     []string                      `live:"-"`
	Bio      *string                       `live:"-"`
	Settings map[string]string             `live:"-"`
	Scores   map[string]int                `live:"-"`
	PlacedAt time.Time                     `live:"-"`
	Never    time.Time                     `live:"-"`
	Average  float64                       `live:"-"`
	Chart    map[string]any                `live:"-"`
	Posts    *pagination.Paginator[string] `live:"-"`
	Clicks   int                           `live:"-"`
	Markup   template.HTML                 `live:"-"`
}

func (g *Guide) Mount() {
	g.Title, g.Votes, g.Average = `Ship <it>`, 3, 4.256
	g.User = &user{ID: "1", Name: "asha", Email: "asha@example.test", Verified: true}
	g.Users = []user{{Name: "Neema", Email: "n@example.test"}, {Name: "Ali", Email: "a@example.test"}}
	g.Orders = []order{{1, "A1", "paid", 10, []string{"x"}}, {2, "A2", "open", 5, nil}, {3, "A3", "paid", 7, []string{"y", "z"}}}
	g.Tags = []string{"go", "web", "go"}
	g.Settings = map[string]string{"theme": "dark", "first-name": "Asha"}
	g.Scores = map[string]int{"b": 2, "a": 1}
	g.PlacedAt = time.Date(2026, 3, 4, 15, 5, 0, 0, time.UTC)
	g.Chart = map[string]any{"a": 1}
	g.Markup = "<b>ok</b>"
	g.Posts = pagination.New([]string{"p"}, 40, pagination.Page{Number: 2, Size: 10})
}

func (g *Guide) Click() { g.Clicks++ }

func (g *Guide) Greeting(name string) string { return "Hi " + name }

var _ = live.Register[Guide]()

type Home struct{ live.Component }

func app(t *testing.T, component string, extra map[string]string) (*laraveltest.Client, error) {
	t.Helper()
	files := fstest.MapFS{
		"home.html":             {Data: []byte("<script setup>import Guide from \"./components/guide\"</script><main><Guide /></main>")},
		"components/guide.html": {Data: []byte(`<section id="guide"><button id="click" @click="Click">{{ .Clicks }}</button>` + component + `</section>`)},
	}
	for name, src := range extra {
		files[name] = &fstest.MapFile{Data: []byte(src)}
	}
	lv := livelaravel.New(livelaravel.Config{Templates: files, ContextFuncs: appFuncs})
	return laraveltest.New(t, laravel.Options{
		Config: laraveltest.Config(), Env: config.NewEnv(nil), Packages: []laravel.Package{lv},
		Views: fstest.MapFS{"posts/card.html": {Data: []byte(`<article>{{.Name}} {{limit .Email 4}} {{if auth}}in{{end}}</article>`)}},
		Routes: laravel.Routes{Web: func(route *routing.Router, _ *config.Config) {
			route.Middleware(web.MiddlewareFunc(func(r *web.Request, next web.Next) *web.Response {
				return next(r.WithContext(context.WithValue(r.Context(), hostKey{}, "from ctx")))
			})).Get("/", livelaravel.Page(&Home{})).Name("home")
			route.Put("/x", func(*web.Request) *web.Response { return web.NoContent() }).Name("x")
			route.Get("/posts/{post}", func(*web.Request) *web.Response { return web.NoContent() }).Name("posts.show")
		}},
	}), nil
}

type hostKey struct{}

func appFuncs(ctx context.Context) template.FuncMap {
	return template.FuncMap{
		"limit":   str.Limit,
		"ownHost": func() string { return ctx.Value(hostKey{}).(string) },
		"mayEdit": func(o order) auth.Ability[user] {
			return func(_ context.Context, u *user) error { return auth.Allow(o.ID == 1) }
		},
	}
}

var space = regexp.MustCompile(`\s+`)

var examples = []struct{ name, src, want string }{
	{"value", `<h1>{{.Title}}</h1><p>{{.Votes}} votes</p>`, `<h1>Ship &lt;it&gt;</h1><p>3 votes</p>`},
	{"pipeline", `{{.User.Name | upper}} has {{len .Orders}}`, `ASHA has 3`},
	{"attribute", `<img src="/a.png" alt="{{.User.Name}}">`, `<img src="/a.png" alt="asha">`},
	{"config", `{{config.App.Name}}`, `Laravel`},
	{"bool attribute", `<i aria-expanded="{{.User.Verified}}"></i>`, `<i aria-expanded="true"></i>`},
	{"join", `{{.Tags | join ", "}}`, `go, web, go`},
	{"trusted markup", `{{.Markup}}`, `<b>ok</b>`},
	{"with and else", `{{with .Guest}}Hello, {{.Name}}{{else}}Hello, guest{{end}}`, `Hello, guest`},
	{"default", `{{.Bio | default "No bio yet."}}`, `No bio yet.`},
	{"json attribute", `<div x-data="{{json .Chart}}"></div>`, `<div x-data="{&#34;a&#34;:1}"></div>`},
	{"literal braces", "<i>{{`{{ message }} from {{ sender }}`}}</i>", `<i>{{ message }} from {{ sender }}</i>`},
	{"template comment", `a{{/* a note */}}b`, `ab`},
	{"literals", "{{\"Hello\"}} {{`C:\\Reports`}} {{42}} {{3.14}} {{true}}", `Hello C:\Reports 42 3.14 true`},
	{"list and dict", `{{$z := list "UTC" "EAT"}}{{$s := dict "small" 12}}{{index $z 1}} {{$s.small}}`, `EAT 12`},
	{"index and slice", `{{.Settings.theme}} {{index .Settings "first-name"}} {{(index .Orders 0).Number}} {{(last .Orders).Number}} {{slice .Tags 0 2 | join ","}}`, `dark Asha A1 A3 go,web`},
	{"method with arguments", `{{.PlacedAt.Format "January 2, 2006"}} {{.Greeting "you"}}`, `March 4, 2026 Hi you`},
	{"comparisons", `{{if eq (index .Orders 0).Status "paid" "refunded"}}yes{{end}}{{if and .Guest .Guest.Verified}}no{{end}}{{print "Order #" .Votes}} {{printf "%.2f" .Average}}`, `yesOrder #3 4.26`},
	{"else if", `{{if eq (len .Orders) 1}}one{{else if .Orders}}{{len .Orders}} orders{{else}}none{{end}}`, `3 orders`},
	{"range with a name", `{{range $u := .Users}}<li>{{$u.Name}} of {{$.User.Name}}</li>{{else}}none{{end}}`, `<li>Neema of asha</li><li>Ali of asha</li>`},
	{"range over a map", `{{range $n, $s := .Scores}}{{$n}}: {{$s}};{{end}}`, `a: 1;b: 2;`},
	{"range over a number", `{{range 3}}{{.}}{{end}}`, `012`},
	{"continue and break", `{{range .Orders}}{{if eq .Status "open"}}{{continue}}{{end}}{{.Number}}{{if eq .ID 3}}{{break}}{{end}}{{end}}`, `A1A3`},
	{"loop index", `{{range $i, $t := .Tags}}{{if $i}}, {{end}}{{$t}}{{end}}`, `go, web, go`},
	{"variables kept by a loop", `{{$s := ""}}{{range .Orders}}{{if ne .Status $s}}[{{title .Status}}]{{$s = .Status}}{{end}}{{.Number}}{{end}}`, `[Paid]A1[Open]A2[Paid]A3`},
	{"sum", `{{$total := sum "Total" .Orders}}{{$total}}`, `22`},
	{"include a view", `{{template "row" (dict "Name" .User.Name "Bold" true)}}`, `<b>asha</b>`},
	{"render a block", `{{template "card" (dict "Title" "Orders" "Content" (render "inside" .))}}{{define "inside"}}<p>{{len .Orders}} this week</p>{{end}}`, `<h2>Orders</h2><p>3 this week</p>`},
	{"merge", `<button {{merge (dict "class" "mr-2" "disabled" true) (dict "type" "button" "class" "btn")}}>x</button>`, `<button class="btn mr-2" disabled type="button">x</button>`},
	{"route", `<a href="{{route "posts.show" "post" 7}}">x</a>`, `/posts/7">x</a>`},
	{"route with a query", `<a href="{{route "home" "page" 2}}">x</a>`, `?page=2">x</a>`},
	{"url", `<a href="{{url "/about"}}">x</a>`, `/about">x</a>`},
	{"pagination links", `{{template "pagination::links" .Posts}}`, `aria-current="page"`},
	{"csrf and method", `<form method="POST" action="/x">{{csrfField}}{{methodField "PUT"}}</form>{{if csrfToken}}token{{end}}`, `name="_method" value="PUT"`},
	{"old", `<input name="title" value="{{old "title" .Title}}">`, `value="Ship &lt;it&gt;"`},
	{"selected", `<option value="3"{{if selected "rating" 3 .Votes}} selected{{end}}>3</option>`, `<option value="3" selected>`},
	{"checked", `{{range list "go" "php"}}<input type="checkbox" value="{{.}}"{{if checked "tags" . $.Tags}} checked{{end}}>{{end}}`, `value="go" checked><input type="checkbox" value="php">`},
	{"error and errors", `{{with error "title"}}bad{{else}}fine{{end}}{{with errors}}{{range .}}{{range .Messages}}{{.}}{{end}}{{end}}{{end}}`, `fine`},
	{"users", `{{if auth}}in{{end}}{{if guest}}out{{end}}{{with user}}{{.Name}}{{end}}`, `inasha`},
	{"can", `{{range .Orders}}{{if can (mayEdit .)}}<i>edit {{.Number}}</i>{{end}}{{if cannot (mayEdit .)}}-{{end}}{{end}}`, `<i>edit A1</i>--`},
	{"session", `{{with session "status"}}{{.}}{{else}}no status{{end}}`, `no status`},
	{"shared", `{{with shared "team"}}{{.}}{{else}}no team{{end}}`, `no team`},
	{"formatting", `{{title "a nice title"}} {{lower "ABC"}} {{date "Jan 2, 15:04" .PlacedAt}} {{round 2 .Average}}[{{date "Jan" .Never}}]`, `A Nice Title abc Mar 4, 15:05 4.26[]`},
	{"date in a zone", `{{date "15:04" "Africa/Nairobi" .PlacedAt}}`, `18:05`},
	{"relative time", `{{with forHumans .PlacedAt}}some{{end}}{{with compactForHumans .PlacedAt}}time{{end}}{{if now}}now{{end}}`, `sometimenow`},
	{"lists", `{{range sort "Name" .Users}}{{.Name}} {{end}}{{first .Tags}} {{unique .Tags | join "+"}} {{reverse .Tags | join "+"}} {{pluck "Email" .Users | join ","}}`, `Ali Neema go go&#43;web go&#43;web&#43;go n@example.test,a@example.test`},
	{"groups", `{{range groupBy "Status" .Orders}}{{title .Key}} ({{len .Items}}) {{sum "Total" .Items | round 2}};{{end}}`, `Paid (2) 17;Open (1) 5;`},
	{"batch and seq", `{{range batch 2 .Orders}}[{{len .}}]{{end}}{{range seq 1 3}}{{.}}{{end}} {{min "Total" .Orders}} {{max "Total" .Orders}}`, `[2][1]123 5 10`},
	{"functions of the app", `{{limit .User.Email 4}} {{ownHost}}`, `asha... from ctx`},
	{"whitespace", "<ul>\n  {{- range .Tags}}\n  <li>{{.}}</li>\n  {{- end}}\n</ul>", `<ul> <li>go</li> <li>web</li> <li>go</li> </ul>`},
	{"translations", `{{__ "Hello :name" "name" .User.Name}}`, `Hello asha`},
	{"block", `{{block "side" .}}<nav>{{.User.Name}}</nav>{{end}}`, `<nav>asha</nav>`},
	{"a view of the app", `{{range .Users}}{{template "posts.card" .}}{{end}}`, `<article>Neema n@ex... in</article><article>Ali a@ex... in</article>`},
	{"a block that needs the render", `{{template "card" (dict "Title" "x" "Content" (render "who" .))}}{{define "who"}}{{with user}}{{.Name}}{{end}} {{route "home"}}{{end}}`, `<h2>x</h2>asha http`},
	{"simple pagination", `{{template "pagination::simple" .Posts}}`, `rel="next"`},
	{"Go syntax", `{{ render("shout", User) }} {{ upper(User.Name) }} {{ limit(User.Email, 4) }} {{ auth() && !guest() ? "in" : "out" }}{{define "shout"}}<b>{{upper .Name}}</b>{{end}}`, `<b>ASHA</b> ASHA asha... in`},
	{"translations in Go syntax", `{{ __("Hello :name", "name", User.Name) }}`, `Hello asha`},
	{"nonce", `<i>{{cspNonce}}</i>`, `<i></i>`},
}

func TestTheGuidesExamplesInALiveComponent(t *testing.T) {
	partials := map[string]string{
		"row.html":  `{{if .Bold}}<b>{{.Name}}</b>{{end}}`,
		"card.html": `<h2>{{.Title}}</h2>{{.Content}}`,
	}
	helpers := view.Funcs(context.Background())
	for _, ex := range examples {
		t.Run(ex.name, func(t *testing.T) {
			if strings.Contains(ex.src, "__") && helpers["__"] == nil {
				t.Skip("this version of the framework has no translations")
			}
			client, err := app(t, ex.src, partials)
			if err != nil {
				t.Fatal(err)
			}
			page := livetest.Visit(t, client.ActingAs(&user{ID: "1", Name: "asha"}).Client, "/")
			has := func(when string) {
				t.Helper()
				if html := space.ReplaceAllString(page.HTML(), " "); !strings.Contains(html, space.ReplaceAllString(ex.want, " ")) {
					t.Errorf("%s:\n%s\nwant %s", when, html, ex.want)
				}
			}
			has("on opening")
			page.Find("#click").Click().AssertOK().AssertSee(">1</button>")
			has("after an event")
		})
	}
}

// Every helper the framework gives its views works in a live template, or
// is live's own of the same name: one a later version adds included.
func TestEveryHelperOfTheFrameworkIsThere(t *testing.T) {
	var names []string
	for name := range view.Funcs(context.Background()) {
		names = append(names, name)
	}
	sort.Strings(names)
	files := fstest.MapFS{}
	for _, name := range names {
		// Never run: the template only has to load.
		files["f_"+strings.ToLower(name)+".html"] = &fstest.MapFile{Data: []byte("{{if false}}{{" + name + "}}{{end}}")}
	}
	p := livelaravel.New(livelaravel.Config{Templates: files})
	if _, err := p.Engine(); err != nil {
		t.Fatal(err)
	}
}

func TestAnUnknownFunctionSaysWhereItGoes(t *testing.T) {
	e, err := live.New(live.Config{Templates: fstest.MapFS{"home.html": {Data: []byte("{{limit .X 4}}")}}})
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if msg := fmt.Sprint(recover()); !strings.Contains(msg, `"limit" not defined`) || !strings.Contains(msg, "ContextFuncs gives it to every view") {
			t.Errorf("got %s", msg)
		}
	}()
	e.Page(live.Proto(&Home{}))
}

type First struct{ live.Component }
type Second struct{ live.Component }
type Third struct{ live.Component }

// Two pages extending one layout each fill its blocks for themselves.
func TestBlocksBelongToTheirPage(t *testing.T) {
	files := fstest.MapFS{
		"shell.html":  {Data: []byte(`<header>{{block "side" .}}default{{end}}</header><main>{{block "content" .}}{{end}}</main>`)},
		"first.html":  {Data: []byte(`{{template "shell" .}}{{define "content"}}one{{end}}{{define "side"}}mine{{end}}`)},
		"second.html": {Data: []byte(`{{template "shell" .}}{{define "content"}}two{{end}}`)},
		// A layout that extends a layout.
		"adminshell.html": {Data: []byte(`{{template "shell" .}}{{define "content"}}admin menu {{block "admin" .}}{{end}}{{end}}`)},
		"third.html":      {Data: []byte(`{{template "adminshell" .}}{{define "admin"}}three{{end}}`)},
	}
	client := laraveltest.New(t, laravel.Options{
		Config: laraveltest.Config(), Env: config.NewEnv(nil), Packages: []laravel.Package{livelaravel.New(livelaravel.Config{Templates: files})},
		Routes: laravel.Routes{Web: func(route *routing.Router, _ *config.Config) {
			livelaravel.Live("/first", &First{})
			livelaravel.Live("/second", &Second{})
			livelaravel.Live("/third", &Third{})
		}},
	})
	client.Get("/first").AssertOK().AssertSee("mine").AssertSee("one")
	client.Get("/second").AssertOK().AssertSee("default").AssertSee("two").AssertDontSee("mine")
	client.Get("/first").AssertDontSee("two").AssertDontSee("default")
	client.Get("/third").AssertOK().AssertSee("default").AssertSee("admin menu").AssertSee("three").AssertDontSee("two")
}
