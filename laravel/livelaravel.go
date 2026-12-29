// Package livelaravel installs live pages in a go.laravel.com app: added
// once in Options.Packages, it serves the live runtime under /_live,
// takes Debug from the app's config, runs every page and event through
// the web middleware (sessions, auth, services on the context) and binds
// each page's socket to the browser session that rendered it.
//
//	laravel.Run(laravel.Options{
//		Packages: []laravel.Package{livelaravel.New()}, // templates in resources/views
//		Routes: laravel.Routes{Web: func(route *routing.Router, cfg *config.Config) {
//			livelaravel.Live("/counter", &Counter{})
//		}},
//	})
package livelaravel

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"html/template"
	"net/http"
	"os"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"unicode"

	live "github.com/liveforge/laravel-go-liveview"
	"github.com/liveforge/laravel-go-liveview/internal/devtool"
	"github.com/liveforge/laravel-go-liveview/internal/requestfield"
	"github.com/liveforge/laravel-go-liveview/internal/watchhook"
	"go.laravel.com"
	"go.laravel.com/broadcast"
	"go.laravel.com/config"
	"go.laravel.com/console"
	"go.laravel.com/routing"
	"go.laravel.com/vite"
	"go.laravel.com/web"
)

// Config is the engine's configuration. Prefix defaults to "/_live";
// Dev follows the app's Debug setting unless set; Owner defaults to the
// framework session's id plus the signed-in user's id, and OwnerValid
// then to checking the session store still holds that session with that
// user, so an open websocket ends at a sign-out. ContextFuncs are
// the app's own template helpers, as laravel.Options.ViewFuncs: they are
// registered for the app's plain views too, so both kinds of view share
// one set. Read the request from ctx inside each helper, not before
// returning the map: it is also called without one.
type Config = live.Config

// Package is the live pages package of a go.laravel.com app.
type Package struct {
	cfg Config

	once   sync.Once
	engine *live.Engine
	err    error
	web    *routing.Router
	dev    bool // this process runs live:dev

	mw       *laravel.Middleware // the app's, for its global middleware
	appCfg   *config.Config
	shown    sync.Map // error pages' errors, reported already
	disp     dispatcher
	services []func(ctx context.Context) any
	// viewFuncs are the app's Config.ContextFuncs, registered for its
	// plain views too.
	viewFuncs func(ctx context.Context) template.FuncMap
	plans     sync.Map // reflect.Type -> []injection
	pub       *publicDir
}

// New returns the package; Templates default to resources/views.
// Templates are parsed when the app registers it. The package New made
// last is the one Live and Page use.
func New(cfg ...Config) *Package {
	p := &Package{}
	if len(cfg) > 0 {
		p.cfg = cfg[0]
	}
	if p.cfg.Templates == nil {
		p.cfg.Templates = os.DirFS("resources/views")
	}
	pub := &publicDir{fsys: p.cfg.Public}
	p.pub = pub
	p.cfg.Funcs = withVite(p.cfg.Funcs, pub)
	if p.cfg.IslandAssets == nil {
		a := &islandAssets{public: pub.dir}
		p.cfg.IslandAssets = a.files
	}
	p.cfg.PureFuncs = withFuncs(pureFuncs(), p.cfg.PureFuncs)
	// A Guarded page or component has every event checked for its
	// permission before the app's own middleware.
	p.cfg.Middleware = append([]func(live.HandlerFunc) live.HandlerFunc{permissions}, p.cfg.Middleware...)
	appCtx := p.cfg.ContextFuncs
	p.viewFuncs = appCtx
	p.cfg.ContextFuncs = func(ctx context.Context) template.FuncMap {
		if appCtx == nil {
			return contextFuncs(ctx)
		}
		return withFuncs(contextFuncs(ctx), appCtx(ctx))
	}
	current.Store(p)
	return p
}

var current atomic.Pointer[Package]

// withFuncs is base with own over it.
func withFuncs(base, own template.FuncMap) template.FuncMap {
	for k, v := range own {
		base[k] = v
	}
	return base
}

// withVite adds the framework's {{vite "resources/js/app.js"}} to the
// live templates, for a layout that loads the app's scripts (and with
// them the islands the Vite plugin registers). Funcs of the app's own
// win.
func withVite(funcs template.FuncMap, pub *publicDir) template.FuncMap {
	if _, ok := funcs["vite"]; ok {
		return funcs
	}
	out := template.FuncMap{}
	for k, v := range funcs {
		out[k] = v
	}
	var mu sync.Mutex
	byDir := map[string]*vite.Vite{} // one per directory, which caches its manifest
	out["vite"] = func(entries ...string) (template.HTML, error) {
		dir := pub.dir()
		mu.Lock()
		assets := byDir[dir]
		if assets == nil {
			assets = vite.New(dir)
			byDir[dir] = assets
		}
		mu.Unlock()
		tags, err := assets.Tags(context.Background(), entries...)
		if errors.Is(err, vite.ErrNoManifest) {
			// As the framework's own views do: pages render without
			// assets, as in tests, until npm run build or npm run dev.
			return "<!-- Vite manifest not found -->", nil
		}
		return tags, err
	}
	return out
}

// Live routes a live page on the app's web routes, as route.Get would:
//
//	livelaravel.Live("/orders/{order}", &OrderShow{}).Name("orders.show")
//
// page is a pointer to the page's struct, copied for each visitor. The
// route is named after the struct (OrderShow is "order-show"). Live
// routes at the top of the web routes; inside a route.Prefix or
// route.Group, use route.Get(path, livelaravel.Page(&OrderShow{})).
func Live(path string, page any) *routing.Route {
	p := current.Load()
	if p == nil || p.web == nil {
		panic(fmt.Sprintf("livelaravel: Live(%q): add livelaravel.New() to Options.Packages, and call Live in Routes.Web", path))
	}
	return p.Routes(p.web).Get(path, page)
}

// idle answers pages in a process that serves none, such as live:dev.
func idle(*web.Request) *web.Response {
	return web.Text("live:dev serves no pages").WithStatus(http.StatusServiceUnavailable)
}

// Page is the handler of a live page, for route.Get and friends.
func Page(page any) web.Handler {
	p := current.Load()
	if p == nil {
		panic("livelaravel: Page: add livelaravel.New() to Options.Packages")
	}
	watchhook.Watch(reflect.TypeOf(page))
	if p.dev {
		return idle
	}
	engine, err := p.Engine()
	if err != nil && p.web != nil { // Register reported err
		return idle
	}
	if err != nil {
		panic(fmt.Sprintf("livelaravel: Page(%T): %v", page, err))
	}
	return p.pageHandler(engine.Page(live.Proto(page)))
}

type requestKey = requestfield.Key

// Request is the framework's request of a page's Mount or event context:
// its session, its user, its route parameters.
func Request(ctx context.Context) *web.Request {
	r, _ := ctx.Value(requestKey{}).(*web.Request)
	return r
}

// Register implements laravel.Package.
func (p *Package) Register(r *laravel.Registrar) error {
	if c := r.Config(); c != nil && c.App.Debug {
		p.cfg.Dev = true
	}
	if p.cfg.Owner == nil {
		p.cfg.Owner = owner
		if p.cfg.OwnerValid == nil {
			p.cfg.OwnerValid = p.ownerValid
		}
	}
	p.appCfg = r.Config()
	if c := r.Config(); c != nil && p.cfg.FormKey == nil {
		p.cfg.FormKey = formKey(c.App.Key)
	}
	if c := r.Config(); c != nil {
		// Where the framework reads the manifest too: a binary deployed
		// without public/ gets the embedded one there.
		p.pub.base = c.App.PublicPath()
		if err := p.pub.materialize(); err != nil {
			return fmt.Errorf("livelaravel: the embedded Vite manifest: %w", err)
		}
	}
	r.Middleware(func(m *laravel.Middleware) {
		p.mw = m
		// The app's plain views read their request as live ones do.
		m.Web.Append(web.MiddlewareFunc(viewRequest))
		// A live form's answer comes back signed.
		m.Web.Append(web.MiddlewareFunc(p.formReceipt))
	})
	// One set of helpers for live templates and the app's other views:
	// request and string abilities, then the app's own.
	r.ViewFuncs(plainFuncs)
	r.ViewFuncs(p.viewFuncs)
	if p.cfg.Within == nil {
		p.cfg.Within = p.within
	}
	if p.cfg.Go == nil {
		p.cfg.Go = goBackground
	}
	if p.cfg.Inject == nil {
		p.cfg.Inject = p.inject
	}
	if p.cfg.WatchReads == nil {
		p.cfg.WatchReads = shareReads
	}
	if p.cfg.Guard == nil {
		p.cfg.Guard = guardLoad
	}
	if p.cfg.Validate == nil {
		p.cfg.Validate = validateForm
	}
	if p.cfg.FieldErrors == nil {
		p.cfg.FieldErrors = fieldErrors
	}
	if p.cfg.Failure == nil {
		p.cfg.Failure = p.failure
	}
	if p.cfg.Answer == nil {
		p.cfg.Answer = p.answer
	}
	if p.cfg.PageError == nil {
		p.cfg.PageError = pageError
	}
	// The framework's SecurityHeaders middleware sets a page's headers,
	// and a route leaves them out with Without(SecurityHeaders{}).
	p.cfg.NoSecurityHeaders = true
	if p.cfg.Nonce == nil {
		p.cfg.Nonce = cspNonce
	}
	r.Errors(web.Errors{Ignore: p.reported, Respond: p.debugSource})
	r.Commands(devCommand{}, &buildCommand{}, upgradeCommand{}, initCommand{}, installCommand{}, doctorCommand{}, syncCommand{}, addCommand{}, &makeCommand{}, &makeLayoutCommand{}, &makeComponentCommand{}, fmtCommand{}, registerCommand{}, vetCommand{})
	// A broadcast event reaches the live pages listening on its channels'
	// names too (live.Listen), as it reaches Echo's.
	r.Listeners(laravel.Listen(func(ctx context.Context, e broadcast.Event) error {
		for _, ch := range e.BroadcastOn() {
			live.Publish(ctx, ch.Name(), e)
		}
		return nil
	}))
	r.Listeners(laravel.Listen(modelChanged)) // for live.Watch
	// Only serve loads templates. Another command (live:dev, make:page,
	// migrate) runs without the overlay, so its components aren't
	// registered and loading them could only fail; it serves no pages.
	p.dev = !serving()
	var err error
	if !p.dev {
		_, err = p.Engine()
	} else if p.cfg.Bus != nil {
		watchhook.SetBus(p.cfg.Bus) // a queue worker's changes reach the servers
	}
	prefix := cmpOr(p.cfg.Prefix, "/_live")
	r.Web(func(route *routing.Router, _ *config.Config) {
		p.web = route // the web routes, for Live
		if p.dev || err != nil {
			return
		}
		// No timeout: the socket is a long-lived stream, and the
		// timeout's cleanup would flush the hijacked connection. No body
		// limit: the engine caps its messages, and an upload by its
		// field's max.
		if c := p.appCfg; c != nil && c.App.Debug && c.App.Env == config.Local {
			// It shows every visitor's page state, so never beyond a
			// developer's own machine.
			route.Get(strings.TrimSuffix(prefix, "/")+"/debug", p.handler(p.engine.Debug())).Name("live.debug")
		}
		route.Get(strings.TrimSuffix(prefix, "/")+"/s/{id}/error/{n}", p.errorPage).Name("live.error")
		route.Any(strings.TrimSuffix(prefix, "/")+"/{path...}", p.handler(p.engine.Runtime())).
			Name("live.runtime").Timeout(0).Limits(web.Limits{Body: web.NoLimit})
	})
	// The framework registers bare routes after all web and API routes.
	// Checking earlier would reject actions declared after their page.
	r.Bare(func(router *routing.Router, _ *config.Config) {
		if p.dev || err != nil {
			return
		}
		paths := map[string][]string{}
		for _, route := range router.Routes() {
			if route.URI == "" {
				continue
			}
			methods, exists := paths[route.URI]
			if exists && len(methods) == 0 {
				continue
			}
			if len(route.Methods) == 0 {
				paths[route.URI] = nil
			} else {
				paths[route.URI] = append(methods, route.Methods...)
			}
		}
		if problem := p.engine.SetFormRoutes(paths); problem != nil {
			panic(problem)
		}
	})
	if err != nil && strings.Contains(err.Error(), "no component") {
		err = fmt.Errorf("%w (start the app with laravel live:dev, or build it with laravel live:build: both register components)", err)
	}
	return err
}

// serving reports whether this process serves the app: the framework
// runs serve when the arguments name no command.
func serving() bool {
	for _, a := range os.Args[1:] {
		if !strings.HasPrefix(a, "-") {
			return a == "serve"
		}
	}
	return true
}

// Engine is the package's live engine, for mounting pages outside the
// framework's router or in tests.
func (p *Package) Engine() (*live.Engine, error) {
	p.once.Do(func() { p.engine, p.err = live.New(p.cfg) })
	return p.engine, p.err
}

// handler serves h as a framework handler: the framework's request goes
// on the context, and h writes straight to the connection, so the
// socket can upgrade.
func (p *Package) handler(h http.Handler) web.Handler {
	wrapped := web.WrapHandler(h)
	return func(r *web.Request) *web.Response {
		if r.HasSession() {
			// The transport carries the page's request, which is the one
			// that reads what the last event flashed.
			r.Session().Reflash()
		}
		ctx := context.WithValue(r.Context(), requestKey{}, r)
		return wrapped(r.WithContext(context.WithValue(ctx, transportKey{}, r)))
	}
}

// pageHandler serves a live page. An Inertia visit to it (a <Link>, or
// a redirect after an Inertia form, such as a sign-in) gets a 409 with
// X-Inertia-Location, so the browser loads the page in full instead of
// Inertia showing its HTML in a dialog.
//
// The page renders before its response goes out, so a failed render
// answers with the framework's error response.
func (p *Package) pageHandler(h http.Handler) web.Handler {
	return func(r *web.Request) *web.Response {
		if runMessage(r) {
			return web.NoContent()
		}
		if r.Header.Get("X-Inertia") != "" {
			return web.NoContent().Then(func(_ *web.Request, res *web.Response) error {
				res.Status = http.StatusConflict
				res.Header.Set("X-Inertia-Location", r.URL.RequestURI())
				return nil
			})
		}
		failed := new(error)
		ctx := context.WithValue(context.WithValue(r.Context(), requestKey{}, r), pageFailKey{}, failed)
		out := &buffered{header: http.Header{}}
		h.ServeHTTP(out, r.WithContext(ctx).Request)
		if *failed != nil {
			return web.Fail(framed(*failed))
		}
		return web.WrapHandler(out)(r)
	}
}

// cspNonce is the default Config.Nonce: the one the app's middleware
// set with vite.WithCSPNonce, which its views read as cspNonce.
func cspNonce(r *http.Request) string { return vite.CSPNonce(r.Context()) }

// Routes registers live pages on a framework router.
type Routes struct {
	pkg    *Package
	router *routing.Router
}

// Routes returns the live page routes of router; Prefix, Name and
// Middleware set on router apply to the pages.
func (p *Package) Routes(router *routing.Router) *Routes {
	return &Routes{pkg: p, router: router}
}

// Get routes a live page. page is a pointer to the page's struct, copied
// for each visitor. The route is named after the struct (Counter is
// "counter", OrderEdit "order-edit"); Name on the returned route
// replaces it.
func (r *Routes) Get(path string, page any) *routing.Route {
	watchhook.Watch(reflect.TypeOf(page))
	if r.pkg.dev {
		return r.router.Get(path, idle).Name(routeName(page))
	}
	engine, err := r.pkg.Engine()
	if err != nil && r.pkg.web != nil { // Register reported err
		return r.router.Get(path, idle).Name(routeName(page))
	}
	if err != nil {
		panic(fmt.Sprintf("livelaravel: GET %s: %v", path, err))
	}
	return r.router.Get(path, r.pkg.pageHandler(engine.Page(live.Proto(page)))).Name(routeName(page))
}

func routeName(page any) string {
	t := reflect.TypeOf(page)
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	var b strings.Builder
	rs := []rune(t.Name())
	for i, c := range rs {
		if unicode.IsUpper(c) && i > 0 && (unicode.IsLower(rs[i-1]) || i+1 < len(rs) && unicode.IsLower(rs[i+1])) {
			b.WriteByte('-')
		}
		b.WriteRune(unicode.ToLower(c))
	}
	return b.String()
}

func cmpOr(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

// devCommand is laravel live:dev: laravel dev with every component
// registered through the live build overlay, kept current on save.
type devCommand struct{}

func (devCommand) Name() string { return "live:dev" }

func (devCommand) Description() string {
	return "Run laravel dev with live components registered"
}

func (devCommand) Run(ctx context.Context, c *console.Console) error {
	return devtool.Run("dev", nil)
}

// makeCommand is laravel make:live Orders [dir] [-model Order]: a page's
// .go, .html and test, as the live command's live new page writes them.
type makeCommand struct{ model string }

func (*makeCommand) Name() string { return "make:live" }

func (*makeCommand) Description() string {
	return "Create a live page: its struct, template and test"
}

func (*makeCommand) Arguments() []laravel.Argument {
	return []laravel.Argument{
		{Name: "name", Description: "The page's Go type, such as OrderList", Required: true},
		{Name: "dir", Description: "The folder to write to; the current one when omitted"},
	}
}

func (m *makeCommand) Flags(flags *flag.FlagSet) {
	flags.StringVar(&m.model, "model", "", "list, add, edit and delete this model's rows, such as Order")
}

func (m *makeCommand) Run(ctx context.Context, c *console.Console) error {
	args := append([]string{"page"}, c.Args...)
	if m.model != "" {
		args = append(args, "--model="+m.model)
	}
	return devtool.Generate(args)
}

// makeLayoutCommand is laravel make:live-layout AdminLayout [dir]
// [-live]: a document layout's .go and .html.
type makeLayoutCommand struct{ live bool }

func (*makeLayoutCommand) Name() string { return "make:live-layout" }

func (*makeLayoutCommand) Description() string {
	return "Create a document layout component and its template"
}

func (*makeLayoutCommand) Arguments() []laravel.Argument {
	return []laravel.Argument{
		{Name: "name", Description: "The layout’s Go type, such as AdminLayout", Required: true},
		{Name: "dir", Description: "The folder to write to, defaulting to ./layouts"},
	}
}

func (m *makeLayoutCommand) Flags(flags *flag.FlagSet) {
	flags.BoolVar(&m.live, "live", false, "with state and events of its own, kept from page to page")
}

func (m *makeLayoutCommand) Run(ctx context.Context, c *console.Console) error {
	args := append([]string{"layout"}, c.Args...)
	if m.live {
		args = append(args, "--live")
	}
	return devtool.Generate(args)
}

// makeComponentCommand is laravel make:component Card [dir]
// [-island vue]: a component's .go, .html and test, or an island file.
type makeComponentCommand struct{ island string }

func (*makeComponentCommand) Name() string { return "make:component" }

func (*makeComponentCommand) Description() string {
	return "Create a live component (or, with -island, a Vue, React or Svelte island)"
}

func (*makeComponentCommand) Arguments() []laravel.Argument {
	return []laravel.Argument{
		{Name: "name", Description: "The component's Go type, such as Card", Required: true},
		{Name: "dir", Description: "The folder to write to; ./components when omitted"},
	}
}

func (m *makeComponentCommand) Flags(flags *flag.FlagSet) {
	flags.StringVar(&m.island, "island", "", "write an island instead: `vue`, react or svelte")
}

func (m *makeComponentCommand) Run(ctx context.Context, c *console.Console) error {
	args := append([]string{"component"}, c.Args...)
	if m.island != "" {
		args = append(args, "--island="+m.island)
	}
	return devtool.Generate(args)
}

// fmtCommand is laravel live:fmt [paths]: the templates formatted in
// place, as the live command's live fmt does.
type fmtCommand struct{}

func (fmtCommand) Name() string { return "live:fmt" }

func (fmtCommand) Description() string { return "Format the live templates (.html) in place" }

func (fmtCommand) Run(ctx context.Context, c *console.Console) error {
	return devtool.Run("fmt", c.Args)
}

// vetCommand is laravel live:vet: go vet, and the templates' mistakes,
// without running the app.
type vetCommand struct{}

func (vetCommand) Name() string { return "live:vet" }

func (vetCommand) Description() string {
	return "Check the live templates and the Go code without running the app: every mistake with its file and line"
}

func (vetCommand) Run(ctx context.Context, c *console.Console) error {
	return devtool.Run("vet", c.Args)
}

// registerCommand is laravel live:register: the components'
// registrations written into the packages, to commit, so plain go build
// and go test register them without the overlay.
type registerCommand struct{}

func (registerCommand) Name() string { return "live:register" }

func (registerCommand) Description() string {
	return "Write the component registrations into the packages, for plain go build and go test"
}

func (registerCommand) Run(ctx context.Context, c *console.Console) error {
	return devtool.Run("register", c.Args)
}

// upgradeCommand is laravel live:upgrade [version]: the live modules
// the app requires, its laravel-go-liveview npm package and the live
// command, at one version (the latest when none is given).
type upgradeCommand struct{}

func (upgradeCommand) Name() string { return "live:upgrade" }

func (upgradeCommand) Description() string {
	return "Upgrade every liveview dependency (Go modules, npm package, live command) to one version, with component kits such as liveui (liveui@version pins one), then run live:init"
}

func (upgradeCommand) Arguments() []laravel.Argument {
	return []laravel.Argument{{Name: "version", Description: "The version to move to, such as v0.1.1; the latest when omitted"}}
}

func (upgradeCommand) Run(ctx context.Context, c *console.Console) error {
	return devtool.Run("upgrade", c.Args)
}

// initCommand is laravel live:init: the app's setup for live pages,
// once: the npm package, the Vite plugin and entry, air's rebuilds and
// .gitignore, and what to add to the Go code and the layout.
type initCommand struct{}

func (initCommand) Name() string { return "live:init" }

func (initCommand) Description() string {
	return "Set up live pages: npm package, Vite plugin and entry, air.toml and .gitignore (safe to run again)"
}

func (initCommand) Run(ctx context.Context, c *console.Console) error {
	return devtool.Run("init", c.Args)
}

// installCommand is laravel live:install: finishes a liveview setup
// left part done (the first install is live install, which needs no
// registration to run).
type installCommand struct{}

func (installCommand) Name() string { return "live:install" }

func (installCommand) Description() string {
	return "Install liveview, or finish its setup: only what is missing is added (--dry-run shows it)"
}

func (installCommand) Run(ctx context.Context, c *console.Console) error {
	return devtool.Run("install", append([]string{}, c.Args...))
}

// addCommand is laravel live:add: copies a component kit's components
// into the app, to change as its own.
type addCommand struct{}

func (addCommand) Name() string { return "live:add" }

func (addCommand) Description() string {
	return "Copy components from a kit (liveui by default) into the app: live:add dialog menu, --list, --dry-run, --force"
}

func (addCommand) Run(ctx context.Context, c *console.Console) error {
	return devtool.Run("add", c.Args)
}

// doctorCommand is laravel live:doctor: the setup checked, nothing
// changed.
type doctorCommand struct{}

func (doctorCommand) Name() string { return "live:doctor" }

func (doctorCommand) Description() string {
	return "Check the liveview setup: the Go module, the npm package copied from it and the live command at one version, and nothing missing"
}

func (doctorCommand) Run(ctx context.Context, c *console.Console) error {
	return devtool.Run("doctor", c.Args)
}

// syncCommand is laravel live:sync: the npm package copied from the Go
// module into .live/npm, for a build that runs npm ci before any other
// live command.
type syncCommand struct{}

func (syncCommand) Name() string { return "live:sync" }

func (syncCommand) Description() string {
	return "Copy the npm package from the Go module into .live/npm (run before npm ci in CI or a Dockerfile)"
}

func (syncCommand) Run(ctx context.Context, c *console.Console) error {
	return devtool.Run("sync", c.Args)
}

// buildCommand is laravel live:build: go build with every component
// registered through the live build overlay, so a production binary
// needs no live.Register lines either.
type buildCommand struct {
	out      string
	noAssets bool
}

func (*buildCommand) Name() string { return "live:build" }

func (*buildCommand) Description() string {
	return "Build the app with live components registered"
}

func (b *buildCommand) Flags(flags *flag.FlagSet) {
	flags.StringVar(&b.out, "o", "", "write the binary to `file` (go build -o)")
	flags.BoolVar(&b.noAssets, "no-assets", false, "don't run npm run build first")
}

func (b *buildCommand) Run(ctx context.Context, c *console.Console) error {
	devtool.SkipAssets = b.noAssets
	return devtool.Run("build", buildArgs(b.out, c.Args))
}

// buildArgs are go build's arguments: -o when given, then the packages
// (the module's root when none).
func buildArgs(out string, rest []string) []string {
	var args []string
	if out != "" {
		args = append(args, "-o", out)
	}
	if len(rest) == 0 {
		rest = []string{"."}
	}
	return append(args, rest...)
}
