package live

import (
	"bytes"
	"context"
	"encoding/base64"
	"fmt"
	"html/template"
	"io/fs"
	"path"
	"reflect"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"text/template/parse"

	"github.com/liveforge/laravel-go-liveview/internal/tmplcheck"
)

// Components are Go structs with a template each, used as tags by the
// templates that import them (see imports.go):
//
//	<script setup>import Card from "./card"</script>
//	<Card title="Orders" class="wide">…</Card>
//
// card.html is the template of the Card struct: beside it, in any folder,
// or under components/.
//
// The struct's fields are props, its Node fields slots (Children for the tag's children); the caller's
// other attributes merge onto the template's root element (or the
// element marked attrs).

// templateSet is the engine's parsed templates and the funcs that need them.
type templateSet struct {
	t     *template.Template
	comps map[string]*componentType
	// ctxFuncs is Config.ContextFuncs; bg its funcs for a render
	// without a context.
	ctxFuncs func(context.Context) template.FuncMap
	bgOnce   sync.Once
	bg       template.FuncMap
	// hold is, per live component that can be held, the fields its
	// render reads (trackCtx.holdFields).
	hold map[string][][]int
	// holdPure are the live components that are Pure (pure.go), and
	// slotReads what each Slot[T]'s content reads of its caller, by its
	// template; one that can't be told has none.
	holdPure  map[string]bool
	slotReads map[string][]read
	// lazy are the components whose slots are drawn when read.
	lazy map[string]bool
	// needs are the templates that find the render through $.
	needs     map[string]bool
	ownRender bool // render is live's, not the app's
	// id tells these templates from those of another engine, or of the
	// files before they changed; spoiled are the parts that turned out to
	// draw something else each time (reuse.go).
	id      string
	spoiled sync.Map
}

var setCount atomic.Int64

// componentFile is what the compiler knows of a component's template.
type componentFile struct {
	document bool
	ct       *componentType
	rootTag  string // the element extra attributes land on; "" if none
	// inner is the component its template's root is, "" for an element:
	// extra attributes go on to it, and falls is each component they
	// pass through, in order (componentroot.go).
	inner string
	falls []*componentFile
	// wrapLine is where its root starts, when that is wrapped in <lv-c>.
	wrapLine int
	// handles are the handlers its lv-handles names.
	handles []handlerUse
}

// loadTemplates reads the templates of registered components
// (<name>.html anywhere) and pages (the other *.html, in any folder but a
// components one, named by their base name), compiles component tags
// and @event attributes, and parses the result.
func loadTemplates(fsys fs.FS, tracking, vite bool, fo funcOptions) (*template.Template, map[string][]handlerUse, []*componentScript, map[string]error, error) {
	handlers := map[string][]handlerUse{}
	typed := map[string][]slotCheck{}  // typed slot props' reads, by file key
	byPage := map[string]*pageScript{} // the pages' browser scripts, by page name
	// A page that doesn't load and imports nothing is kept out, with its
	// error: the folder may hold another package's views. Using it as a
	// page (Engine.Page) reports it.
	broken := map[string]error{}
	comps := registered()
	set := &templateSet{id: fmt.Sprintf("%d\x00", setCount.Add(1)), comps: comps, ctxFuncs: fo.context}
	t, called := template.New(""), map[string]reflect.Value{}
	give := func(all ...template.FuncMap) {
		for _, fns := range all {
			t = t.Funcs(fns)
			for n, fn := range fns {
				called[n] = reflect.ValueOf(fn)
			}
		}
	}
	give(builtinFuncs, skipFuncs, partialFuncs, set.funcs())
	give(template.FuncMap{"dump": func(v any) template.HTML {
		// A value as Go writes it, in Config.Dev only.
		if !fo.dev {
			return ""
		}
		return template.HTML(`<pre class="dump">` + template.HTMLEscapeString(fmt.Sprintf("%#v", v)) + `</pre>`)
	}})
	if fo.islandAssets != nil {
		give(islandFuncs(fo.islandAssets))
	}
	pure, ctxNames := fo.names()
	if fo.funcs["render"] == nil && !ctxNames["render"] {
		ctxNames["render"], set.ownRender = true, true // see renderBlock
		give(template.FuncMap{"render": func(string, any) (template.HTML, error) { return "", nil }})
	}
	give(fo.pure)
	if fo.context != nil {
		give(fo.context(context.Background()))
	}
	give(fo.funcs, goSyntaxFuncs, helperFuncs())
	// The function names, for Go syntax to tell a call from a field.
	goFuncs := map[string]bool{"dump": true}
	for _, m := range []map[string]any{builtinFuncs, skipFuncs, partialFuncs, set.funcs(), fo.pure, fo.funcs, goSyntaxFuncs} {
		for n := range m {
			goFuncs[n] = true
		}
	}
	if fo.islandAssets != nil {
		for n := range islandFuncs(fo.islandAssets) {
			goFuncs[n] = true
		}
	}
	for n := range ctxNames {
		goFuncs[n] = true
	}
	for _, n := range templateBuiltins {
		goFuncs[n] = true
	}

	type file struct {
		name, src, tag string
		defs           string // a component's {{define}}s, kept out of its own template
		script         *componentScript
		names          map[string]string // internal tag → the file's name for it
		copy           bool              // a co-located component's page
	}
	var files []file
	var scripts []*componentScript
	files2 := map[string]*componentFile{}
	r := &importResolver{fsys: fsys, comps: comps, paths: map[string]string{}, files: map[string]string{}, vite: vite, app: appModule()}
	// A template named after a component struct (data.html for Data)
	// is that component's, wherever it sits. Other templates are pages,
	// except in a components folder, where they wait for a struct.
	var pages []string
	pageAt := map[string]string{} // base name → path
	islands := map[string]*islandFile{}
	copies := map[string]bool{} // co-located components, parsed as pages too
	if err := fs.WalkDir(fsys, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if _, ok := islandKinds[path.Ext(p)]; ok && !d.IsDir() {
			tag := islandTag(p)
			if prev := islands[tag]; prev != nil {
				return fmt.Errorf("%s and %s are both <island:%s>; rename one", prev.path, p, tag)
			}
			src, err := fs.ReadFile(fsys, p)
			if err != nil {
				return err
			}
			islands[tag] = readIslandFile(p, string(src))
			return nil
		}
		if d.IsDir() || path.Ext(p) != ".html" {
			return nil
		}
		// Folders only organize: the tag is the file's base name.
		tag := strings.ReplaceAll(strings.TrimSuffix(path.Base(p), ".html"), "_", "-")
		kit := false
		if pkg := mountOf(p, fo.pkgs); pkg != "" && kitPrefix(pkg) != "" {
			tag, kit = kitPrefix(pkg)+tag, true
		}
		ct, ok := comps[tag]
		if kit || appColocated(fo.pkgs) { // a kit's files are beside their structs in any app
			if err := checkColocated(p, tag, ct, fo.pkgs); err != nil {
				return err
			}
			if mountOf(p, fo.pkgs) != "" && ok && !ct.layout && !kit { // a kit's components aren't the app's pages
				// A page is a component too: Engine.Page renders it.
				if prev, dup := pageAt[path.Base(p)]; dup {
					return fmt.Errorf("%s and %s are both the page %s; rename one", prev, p, strings.TrimSuffix(path.Base(p), ".html"))
				}
				pageAt[path.Base(p)] = p
				pages = append(pages, p)
				copies[p] = true
			}
		}
		inComponents := strings.HasPrefix(p, "components/") || strings.Contains(p, "/components/")
		switch {
		case !ok && !inComponents:
			base := path.Base(p)
			if prev, dup := pageAt[base]; dup {
				return fmt.Errorf("%s and %s are both the page %s; rename one", prev, p, strings.TrimSuffix(base, ".html"))
			}
			pageAt[base] = p
			pages = append(pages, p)
			return nil
		case !ok:
			return nil // imported, it says to define the struct
		}
		if prev, dup := r.paths[tag]; dup {
			return fmt.Errorf("%s and %s are both the template of %s; rename one", prev, p, comps[tag].typ.Name())
		}
		r.paths[tag], r.files[p] = p, tag
		return nil
	}); err != nil {
		return nil, nil, nil, nil, fmt.Errorf("live: %w", err)
	}
	if err := checkPlaced(comps, r.paths, fo.pkgs); err != nil {
		return nil, nil, nil, nil, fmt.Errorf("live: %w", err)
	}
	if ct, ok := comps["suspense"]; ok {
		return nil, nil, nil, nil, fmt.Errorf("live: <Suspense> is built in; rename %s", typeName(ct.typ))
	}
	comps["suspense"] = suspenseCT // the set's own map: xnew finds it
	files2["suspense"] = &componentFile{ct: suspenseCT}
	if _, err := t.New("x-suspense").Parse(`{{define "x-suspense"}}{{.Children}}{{end}}`); err != nil {
		return nil, nil, nil, nil, err
	}
	tags := make([]string, 0, len(r.paths))
	for tag := range r.paths {
		tags = append(tags, tag)
	}
	sort.Strings(tags)
	pageOnly := map[string]reflect.Type{} // co-located pages with a browser script or document, by file
	for _, tag := range tags {
		p := r.paths[tag]
		src, err := fs.ReadFile(fsys, p)
		if err != nil {
			return nil, nil, nil, nil, fmt.Errorf("live: %w", err)
		}
		if fo.dev {
			warnPadded(p, string(src))
		}
		if copies[p] && hasPageScript(string(src)) {
			// A co-located page whose setup is a browser script (refs,
			// functions its template calls) is a page only: its script
			// is read when it is parsed as one.
			pageOnly[p] = comps[tag].typ
			continue
		}
		text, script, names, err := extractScripts(p, tag, dropComments(string(src)), r)
		if err != nil {
			return nil, nil, nil, nil, fmt.Errorf("live: %w", err)
		}
		if err := checkBuiltins(p, text); err != nil {
			return nil, nil, nil, nil, fmt.Errorf("live: %w", err)
		}
		text = expandSuspense(text)
		text, css, err := takeScopedStyle(p, tag, text)
		if err != nil {
			return nil, nil, nil, nil, fmt.Errorf("live: %w", err)
		}
		if css != "" && fo.styles != nil {
			fo.styles[tag] = css
		}
		if script != nil && script.setupSrc != "" {
			// Read for the load-time checks; the module imports it.
			b, err := fs.ReadFile(fsys, script.setupSrc)
			if err != nil {
				return nil, nil, nil, nil, fmt.Errorf("live: %s: <script setup src>: %s is not in the templates", p, script.setupSrc)
			}
			script.setup = string(b)
		}
		text, defs := splitDefines(text)
		files = append(files, file{p, text, tag, defs, script, names, false})
		files2[tag] = &componentFile{ct: comps[tag], document: !comps[tag].layout && isDocument(text)}
	}
	// A co-located page using a document has no component root of its
	// own. Compile it only as a page, just as for a page setup script.
	keep := files[:0]
	for _, f := range files {
		if copies[f.name] && !files2[f.tag].document {
			if _, d, err := unwrapDocument(f.name, f.src, files2); err != nil {
				return nil, nil, nil, nil, err
			} else if d.layout != nil {
				pageOnly[f.name] = files2[f.tag].ct.typ
				delete(files2, f.tag)
				continue
			}
		}
		keep = append(keep, f)
	}
	files = keep
	// Find each component's root element first: call sites check extra
	// attributes against it.
	translated := map[string]reflect.Type{} // a component file translated, against its struct
	for i, f := range files {
		cf := files2[f.tag]
		if b := cf.ct.base; b != nil {
			if files2[b.tag] == nil {
				return nil, nil, nil, nil, fmt.Errorf("live: %s: %s embeds %s, whose template isn't among the templates", f.name, cf.ct.typ.Name(), b.typ.Name())
			}
			if f.script.hasScript() {
				return nil, nil, nil, nil, fmt.Errorf("live: %s: %s embeds %s, which wraps it: put its scripts in a component it uses", f.name, cf.ct.typ.Name(), b.typ.Name())
			}
			if why := becomesLive(cf.ct, f.src, f.script, nil); why != "" && !copies[f.name] {
				return nil, nil, nil, nil, fmt.Errorf("live: %s: %s would be live because of %s, but it embeds %s, which wraps it and only draws: use <%s> as a tag instead", f.name, cf.ct.typ.Name(), why, b.typ.Name(), b.typ.Name())
			}
			if files2[b.tag].ct.why != "" {
				return nil, nil, nil, nil, fmt.Errorf("live: %s embeds %s, a live component%s: use it as a tag", cf.ct.typ.Name(), b.typ.Name(), because(files2[b.tag].ct))
			}
			continue // the embedded component's root takes the attributes
		}
		setup := ""
		if f.script.hasScript() {
			setup = f.tag
		}
		// Go syntax first: injectRoot moves the root tag's attributes into
		// a template-language action, where it would no longer be read.
		goSrc, err := translateTemplate(f.name, f.src, cf.ct.typ, goFuncs, f.script.importedHelpers(), fo.dev && !cf.document)
		if err != nil {
			return nil, nil, nil, nil, fmt.Errorf("live: %w", err)
		}
		translated[f.name] = cf.ct.typ
		goSrc, handled := takeHandles(f.name, goSrc)
		cf.handles = handled
		inferred := false
		if !cf.ct.live {
			if why := becomesLive(cf.ct, goSrc, f.script, handled); why != "" {
				live := *cf.ct
				live.live, live.why, inferred = true, why, true
				cf.ct, comps[f.tag] = &live, &live
			}
		}
		if !cf.document {
			filled, forms, form, err := formOf(cf.ct, comps, f.name, goSrc)
			if err != nil {
				return nil, nil, nil, nil, fmt.Errorf("live: %w", err)
			}
			if len(forms) > 0 {
				own := *cf.ct
				own.forms, own.shown, own.secret = forms, form.shown, form.secret
				cf.ct, comps[f.tag], goSrc = &own, &own, filled
			}
		}
		if cf.document {
			if err := checkLiveLayout(cf.ct); err != nil {
				return nil, nil, nil, nil, err
			}
			files[i].src = goSrc
			continue
		}
		props := ""
		if setup != "" && f.script.hasSetup {
			props = "(lvProps $"
			for _, k := range f.script.propsRead() {
				props += " " + strconv.Quote(k)
			}
			props += ")"
		}
		src, rt, err := injectRoot(f.name, goSrc, cf.ct.live, setup, props)
		if inferred && copies[f.name] && (err != nil || !rt.found()) {
			// A page's template may have several roots; as a tag it can't.
			plain := *cf.ct
			plain.live = false
			cf.ct, comps[f.tag] = &plain, &plain
			src, rt, err = injectRoot(f.name, goSrc, false, setup, props)
		}
		if err != nil {
			return nil, nil, nil, nil, fmt.Errorf("live: %w", err)
		}
		if setup != "" && !rt.found() {
			which, ln := "<script setup>", f.script.setupLine
			if !f.script.hasSetup {
				which, ln = "<script>", f.script.plainLine
			}
			return nil, nil, nil, nil, fmt.Errorf("live: %s:%d: a component's %s loads with its root element, and the template has several; wrap them in one element, or mark one with attrs", f.name, ln, which)
		}
		if f.script.hasScript() {
			scripts = append(scripts, f.script)
		}
		if cf.ct.live && !rt.found() {
			return nil, nil, nil, nil, fmt.Errorf("live: %s: %s is a live component%s, so its template is one element (the one its updates replace); wrap it in one", f.name, cf.ct.typ.Name(), because(cf.ct))
		}
		files[i].src, cf.rootTag, cf.inner, cf.wrapLine = src, rt.tag, rt.inner, rt.wrapLine
	}
	if err := resolveRoots(files2, func(tag string) string { return r.paths[tag] }); err != nil {
		return nil, nil, nil, nil, fmt.Errorf("live: %w", err)
	}

	structs := map[string]map[string]bool{} // folder → its Go structs, lowercased
	for _, p := range pages {
		if cf := files2[r.files[p]]; cf != nil && cf.document {
			continue
		}
		src, err := fs.ReadFile(fsys, p)
		if err != nil {
			return nil, nil, nil, nil, err
		}
		if fo.dev {
			warnPadded(p, string(src))
		}
		// Beside Go files, a page is the template of one of their
		// structs (counter.html of Counter); another .html there is not
		// live's, unless it defines templates, as a layout does.
		dir := path.Dir(p)
		if structs[dir] == nil {
			structs[dir] = goStructs(fsys, dir)
		}
		if st := structs[dir]; len(st) > 0 && !st[strings.ReplaceAll(pageName(p), "_", "")] && !hasDefine(string(src)) {
			continue
		}
		text, script, names, err := extractScripts(p, "", dropComments(string(src)), r)
		if err == nil {
			err = checkBuiltins(p, text)
		}
		text = expandSuspense(text)
		if err != nil && copies[p] {
			broken[pageName(p)] = fmt.Errorf("live: %w", err) // said when used as a page
			continue
		}
		if err != nil {
			return nil, nil, nil, nil, fmt.Errorf("live: %w", err)
		}
		text, doc, err := unwrapDocument(p, text, files2)
		if err != nil {
			return nil, nil, nil, nil, err
		}
		if doc.layout != nil && fo.documents != nil {
			fo.documents[pageName(p)] = doc
		}
		files = append(files, file{name: p, src: text, script: script, names: names, copy: copies[p]})
	}
	sort.Slice(files, func(i, j int) bool { return files[i].name < files[j].name })

	named, inside := opened{}, map[string][]string{} // the handlers each template names, and the components it uses
	var blocks []fileBlocks
	var pagesParsed []string // page files parsed as their page's template
	for _, f := range files {
		// A page that imports components is live's; another's errors
		// wait until it is used as a page.
		fail := func(err error) error {
			if f.tag != "" || len(f.names) > 0 && !f.copy {
				return err
			}
			broken[pageName(f.name)] = err
			return nil
		}
		if err := checkPascalTags(f.name, maskRawText(maskActions(f.src)), islands, r); err != nil {
			return nil, nil, nil, nil, fmt.Errorf("live: %w", err)
		}
		c := &compiler{marks: fo.dev, file: f.name, comps: files2, pages: pages, islands: islands,
			route: ctxNames["route"] || fo.funcs["route"] != nil, csrf: ctxNames["csrfToken"] || fo.funcs["csrfToken"] != nil}
		var root reflect.Type
		if f.tag != "" && files2[f.tag] != nil {
			root = files2[f.tag].ct.typ
		}
		src, err := f.src, error(nil)
		// A page's browser script: its template's bindings are marked and
		// its values read from the mirror (pagescripts.go).
		var ps *pageScript
		if f.tag == "" && f.script != nil && f.script.pageCode != "" {
			ps, err = f.script.pageScriptOf(f.name, f.src)
			if err == nil {
				src, err = ps.rewrite(src)
			}
			if err != nil {
				if err := fail(fmt.Errorf("live: %w", err)); err != nil {
					return nil, nil, nil, nil, err
				}
				continue
			}
		}
		// A co-located component's file is read again as a page: its
		// text here is the file's own, so it is translated again, read
		// against the component's struct.
		if f.copy && root == nil {
			root = translated[f.name]
			if pt := pageOnly[f.name]; pt != nil {
				root = pt
			}
		}
		if translated[f.name] == nil || f.copy {
			src, err = translateTemplate(f.name, src, root, goFuncs, f.script.importedHelpers(), fo.dev)
		}
		if ps != nil && err == nil {
			src = ps.postTranslate(src)
			c.script = ps
		}
		if err != nil {
			if err := fail(fmt.Errorf("live: %w", err)); err != nil {
				return nil, nil, nil, nil, err
			}
			continue
		}
		if f.defs != "" {
			f.defs, err = translateTemplate(f.name, f.defs, nil, goFuncs, f.script.importedHelpers(), fo.dev)
			if err != nil {
				return nil, nil, nil, nil, fmt.Errorf("live: %w", err)
			}
		}
		var handled []handlerUse
		if err == nil {
			src, handled = takeHandles(f.name, src)
			if f.tag != "" && files2[f.tag] != nil {
				handled = append(handled, files2[f.tag].handles...)
			}
		}
		out, err := c.compile(src)
		c.handlers = append(c.handlers, handled...)
		if ps != nil && err == nil {
			out = ps.marker() + out
			imports, code := hoistImports(f.script.pageCode)
			f.script.pageModule, f.script.tag = ps.module(imports, code), ps.tag
			scripts = append(scripts, f.script)
			pageInits.Store(ps.tag, ps.initial)
			byPage[pageName(f.name)] = ps
			c.handlers = append(c.handlers, ps.uses()...) // checked with the page's own
		}
		out2 := ""
		if err != nil {
			if err := fail(fmt.Errorf("live: %s", spellTags(err.Error(), f.names))); err != nil {
				return nil, nil, nil, nil, err
			}
			continue
		}
		if f.defs != "" {
			defs, err := c.compile(f.defs)
			if err != nil {
				return nil, nil, nil, nil, fmt.Errorf("live: %s", spellTags(err.Error(), f.names))
			}
			out2 = defs
		}
		key := f.name
		if f.tag == "" {
			key = path.Base(f.name) // a page's, by its template name
		}
		handlers[key] = c.handlers
		typed[key] = c.typed
		if f.script.hasScript() && f.tag != "" {
			uses := handlers[key]
			if err := f.script.check(files2[f.tag].ct, &uses); err != nil {
				return nil, nil, nil, nil, fmt.Errorf("live: %w", err)
			}
			handlers[key] = uses
		}
		for _, b := range c.binds {
			if b.nargs != bindFileUse && b.nargs != bindPathUse {
				b.nargs = bindUse
			}
			handlers[key] = append(handlers[key], b)
		}
		if f.tag != "" && files2[f.tag].ct.live {
			// A live component's events are its own: check them now.
			if err := checkUses(reflect.PointerTo(files2[f.tag].ct.typ), handlers[key]); err != nil {
				return nil, nil, nil, nil, err
			}
		}
		var body string
		switch {
		case f.tag != "" && files2[f.tag].ct.live && !files2[f.tag].document:
			// Its body is a template of its own, which lvBody skips when
			// the browser holds the component as it would render.
			body = `{{define "x-` + f.tag + `"}}{{lvC $ "` + f.tag + `"}}{{lvBody $ "` + f.tag + `"}}{{lvE}}{{end}}` +
				`{{define "x-` + f.tag + `:live"}}` + trimBody(out) + `{{end}}`
		case f.tag != "" && files2[f.tag].ct.base != nil:
			// Rendered first, then as the Children of the component it
			// embeds.
			body = `{{define "x-` + f.tag + `"}}{{template "x-` + files2[f.tag].ct.base.tag + `" (lvBase $ "` + f.tag + `")}}{{end}}` +
				`{{define "x-` + f.tag + `:own"}}` + trimBody(out) + `{{end}}`
		case f.tag != "":
			body = `{{define "x-` + f.tag + `"}}` + trimBody(out) + `{{end}}`
		case hasDefine(f.src):
			body = out
		default:
			body = `{{define "` + pageName(f.name) + `"}}` + out + `{{end}}`
		}
		body += out2 + c.slots.String()
		at := pageName(f.name)
		if f.tag != "" {
			at = "x-" + f.tag
		}
		named.add(at, handlers[key])
		for _, m := range tagUse.FindAllStringSubmatch(body, -1) {
			if m[1] != f.tag {
				inside[at] = append(inside[at], m[1])
			}
		}
		name := f.name
		if f.tag == "" && hasDefine(f.src) && !definesOnly(out) {
			// As html/template parses a file: the text outside its
			// {{define}}s is the page, named after the file (as a page
			// that renders a layout and defines its blocks).
			name = pageName(f.name)
		}
		if _, err := t.New(name).Parse(body); err != nil {
			if err := fail(fmt.Errorf("live: %s", parseProblem(f.name, body, hintFunc(spellTags(err.Error(), f.names))))); err != nil {
				return nil, nil, nil, nil, err
			}
			continue
		}
		main := pageName(f.name)
		if f.tag != "" {
			main = "x-" + f.tag
		}
		if fo.compiled != nil {
			fo.compiled[name], fo.compiled[f.name] = body, body
		}
		if fb, err := parseBlocks(main, f.name, body); err == nil {
			blocks = append(blocks, fb)
		}
		if cf := files2[f.tag]; cf != nil && cf.document {
			implicit, err := documentFields(cf.ct)
			if err != nil {
				return nil, nil, nil, nil, err
			}
			// Slots execute in the layout's scope, including inside other components.
			scope := []*template.Template{t.Lookup("x-" + f.tag)}
			for _, tt := range t.Templates() {
				if strings.HasPrefix(tt.Name(), "slot:"+f.name+":") {
					scope = append(scope, tt)
				}
			}
			rewriteTemplateReads(scope, implicit, "lvDocument", map[string]bool{})
		}
		if f.tag == "" && !f.copy && (!hasDefine(f.src) || name != f.name) {
			pagesParsed = append(pagesParsed, f.name)
		}
	}
	// A page in a folder also answers to its dotted path, as the
	// framework's views do: admin/orders/show.html is admin.orders.show.
	for _, p := range pagesParsed {
		dotted := strings.ReplaceAll(strings.TrimSuffix(p, ".html"), "/", ".")
		if dotted == pageName(p) || t.Lookup(dotted) != nil {
			continue
		}
		if d, ok := fo.documents[pageName(p)]; ok {
			fo.documents[dotted] = d
		}
		if _, err := t.New(dotted).Parse(`{{define "` + dotted + `"}}{{template "` + pageName(p) + `" .}}{{end}}`); err != nil {
			return nil, nil, nil, nil, err
		}
	}
	for name, err := range broken {
		delete(handlers, name+".html")
		// Rendering it anyway says why it isn't there.
		stub := `{{define "` + name + `"}}{{lvBroken ` + strconv.Quote(err.Error()) + `}}{{end}}`
		if _, err := t.New(name + ".broken").Parse(stub); err != nil {
			return nil, nil, nil, nil, err
		}
	}
	named.through(inside, comps, fo.opened)
	if err := isolateBlocks(t, blocks); err != nil {
		return nil, nil, nil, nil, fmt.Errorf("live: %w", err)
	}
	dnames := deferredNames(comps)
	for n := range fo.deferNames {
		dnames[n] = true
	}
	passDefer(t, dnames)
	slotChecks.Store(t, typed)
	pageScripts.Store(t, byPage)
	for _, f := range files {
		if f.tag == "" || files2[f.tag] == nil || files2[f.tag].ct.base != nil {
			continue
		}
		if err := fieldProblem(checkSlotTypes(t, f.name, reflect.PointerTo(files2[f.tag].ct.typ)), fo.dev); err != nil {
			return nil, nil, nil, nil, err
		}
		name := "x-" + f.tag
		if files2[f.tag].ct.live && !files2[f.tag].document {
			name += ":live"
		}
		if tt := t.Lookup(name); tt != nil && tt.Tree != nil {
			if err := fieldProblem(checkFields(tt.Tree, reflect.PointerTo(files2[f.tag].ct.typ)), fo.dev); err != nil {
				return nil, nil, nil, nil, err
			}
		}
	}
	snames := stateNamesOf(comps)
	for n := range fo.stateNames {
		snames[n] = true
	}
	passState(t, snames)
	lazy, slotNames := lazySlots(t, comps)
	set.lazy = lazy
	if len(slotNames) > 0 {
		rewriteReads(t, slotNames, "lvSlot", map[string]bool{})
	}
	if ctxNames[viewFunc] {
		if err := borrowViews(t); err != nil {
			return nil, nil, nil, nil, fmt.Errorf("live: %w", err)
		}
	}
	passContext(t, ctxNames)
	set.needs = passRender(t)
	passCalls(t)
	cx, err := prepare(t, tracking, pure, comps, called)
	if err != nil {
		return nil, nil, nil, nil, fmt.Errorf("live: %w", err)
	}
	if cx != nil {
		set.hold, set.holdPure, set.slotReads = map[string][][]int{}, map[string]bool{}, map[string][]read{}
		for name, root := range cx.orig {
			if !isArgSlot(root) {
				continue
			}
			if reads, why := cx.slotDeps(name); why == "" {
				set.slotReads[name] = reads
			} else if fo.untracked != nil {
				cx.report = append(cx.report, strings.TrimPrefix(name, "slot:")+": a slot that keeps its table drawing: it "+why)
			}
		}
		for tag, ct := range comps {
			if !ct.live {
				continue
			}
			if isPure(ct.typ) {
				if why := cx.purelyHeld(tag); why == "" {
					set.holdPure[tag] = true
				} else if fo.untracked != nil && why != "has no template" {
					cx.report = append(cx.report, "<"+ct.typ.Name()+">: draws again with its parent: it "+why)
				}
				continue
			}
			fields, why := cx.holdFields(tag)
			if why == "" {
				set.hold[tag] = fields
			} else if fo.untracked != nil && why != "has no template" {
				cx.report = append(cx.report, "<"+ct.typ.Name()+">: draws again with its parent: it "+why)
			}
		}
	}
	if cx != nil && fo.untracked != nil {
		*fo.untracked = cx.report
	}
	set.t = t
	if known, ok := dispatched.Load(t); ok {
		known.(*compiledSet).of = set
	}
	return t, handlers, scripts, broken, nil
}

var goStruct = regexp.MustCompile(`(?m)^type\s+([A-Za-z_]\w*)\s+struct\b|^\s+([A-Za-z_]\w*)\s+struct\s*\{`)

// goStructs is the lowercased names of the structs the Go files in dir
// declare; empty when it has none (as in an embedded tree of templates).
func goStructs(fsys fs.FS, dir string) map[string]bool {
	out := map[string]bool{}
	entries, _ := fs.ReadDir(fsys, dir)
	for _, e := range entries {
		if e.IsDir() || path.Ext(e.Name()) != ".go" || strings.HasSuffix(e.Name(), "_test.go") {
			continue
		}
		b, err := fs.ReadFile(fsys, path.Join(dir, e.Name()))
		if err != nil {
			continue
		}
		for _, m := range goStruct.FindAllStringSubmatch(string(b), -1) {
			out[strings.ToLower(m[1]+m[2])] = true
		}
	}
	return out
}

// defineAction is a {{define}}, spelled as html/template allows it.
var defineAction = regexp.MustCompile(`\{\{-?\s*define\s`)

func hasDefine(src string) bool { return defineAction.MatchString(src) }

// definesOnly reports whether src has nothing outside its {{define}}s,
// as a file of layouts or partials: such a file is no page of its own.
func definesOnly(src string) bool {
	tr := parse.New("")
	tr.Mode = parse.SkipFuncCheck
	if _, err := tr.Parse(src, "{{", "}}", map[string]*parse.Tree{}); err != nil {
		return false // parsing it again reports the error
	}
	return isBlank(tr.Root)
}

// pageName is a page's template name: live/counter.html is counter.
func pageName(p string) string { return strings.TrimSuffix(path.Base(p), ".html") }

// injectRoot rewrites a component template's root element (the element
// marked attrs, else the first element) so the caller's extra attributes
// merge into it, and returns that root. With several root elements and no
// attrs marker, it finds none: the component takes no extra attributes. A
// root that is a component gets them handed on (componentRoot).
func injectRoot(file, src string, sole bool, setup string, props string) (string, templateRoot, error) {
	none := templateRoot{}
	at, tag := -1, (*tagToken)(nil)
	// An element marked attrs wins, unless the root must be the sole one.
	for i := 0; i < len(src) && !sole; i++ {
		if strings.HasPrefix(src[i:], "{{") {
			if k := actionClose(src[i:]); k >= 0 {
				i += k + 1
			}
			continue
		}
		if src[i] == '<' && i+1 < len(src) && isLetter(src[i+1]) {
			t, err := readTag(src, i)
			if err != nil {
				continue
			}
			if hasAttrNamed(t, "attrs") {
				at, tag = i, t
				break
			}
		}
	}
	if tag == nil {
		// The first element, if it is the only one at the top level.
		i := 0
		for i < len(src) {
			switch {
			case isSpace(src[i]):
				i++
			case strings.HasPrefix(src[i:], "<!--"):
				k := strings.Index(src[i:], "-->")
				if k < 0 {
					return src, none, nil
				}
				i += k + 3
			case strings.HasPrefix(src[i:], "{{/*"):
				k := strings.Index(src[i:], "*/}}")
				if k < 0 {
					return src, none, nil
				}
				i += k + 4
			default:
				goto found
			}
		}
	found:
		if i >= len(src) || src[i] != '<' || i+1 >= len(src) || !isLetter(src[i+1]) {
			return src, none, nil
		}
		t, err := readTag(src, i)
		if err != nil {
			return "", none, fmt.Errorf("%s:%d: %v", file, line(src, i), err)
		}
		end := t.end
		if !t.selfClosing && !voidElements[strings.ToLower(t.name)] {
			_, after, err := findClose(src, t.end, t.name)
			if err != nil {
				return "", none, fmt.Errorf("%s:%d: <%s>: %v", file, line(src, i), t.name, err)
			}
			end = after
		}
		if strings.Contains(stripActions(src[end:]), "<") {
			return src, none, nil // several roots: no fallthrough without attrs
		}
		at, tag = i, t
	}
	if strings.HasPrefix(tag.name, "island:") || strings.HasPrefix(tag.name, "x-slot:") {
		hint := ", or mark one with attrs"
		if sole {
			hint = "" // a live component's root is its one element
		}
		return "", none, fmt.Errorf("%s:%d: the root element is <%s>; wrap it in an element%s", file, line(src, at), tag.name, hint)
	}
	var args []string
	if setup != "" {
		args = append(args, `"data-lv-setup"`, strconv.Quote(setup))
	}
	if props != "" {
		args = append(args, `"data-lv-props"`, props)
	}
	if strings.HasPrefix(tag.name, "x-") {
		return componentRoot(file, src, at, tag, sole, args)
	}
	var verbatim []string
	for _, a := range tag.attrs {
		switch {
		case a.name == "attrs" && !sole:
		case strings.Contains(a.name, "{{"):
			verbatim = append(verbatim, rawAttr(a))
		case isEventAttr(a.name) || strings.HasPrefix(a.name, "bind:"):
			// Compiled later with the tag; keep them on it.
			verbatim = append(verbatim, rawAttr(a))
		case !a.hasValue:
			args = append(args, strconv.Quote(a.name), "true")
		case strings.Contains(a.value, "{{") && !simpleActions(a.value):
			if a.name == "class" {
				a.value += "{{$.LiveClass}}" // the caller's classes still append
			}
			verbatim = append(verbatim, rawAttr(a))
			args = append(args, strconv.Quote("$own:"+a.name), "true")
		default:
			args = append(args, strconv.Quote(a.name), interpolate(a.value))
		}
	}
	open := "<" + tag.name + "{{$.LiveAttrs " + strings.Join(args, " ") + "}}"
	if len(verbatim) > 0 {
		open += " " + strings.Join(verbatim, " ")
	}
	if tag.selfClosing {
		open += " />"
	} else {
		open += ">"
	}
	// The lines after it keep their numbers.
	if n := strings.Count(src[at:tag.end], "\n") - strings.Count(open, "\n"); n > 0 {
		open += "{{/*" + strings.Repeat("\n", n) + "*/}}"
	}
	return src[:at] + open + src[tag.end:], templateRoot{tag: strings.ToLower(tag.name)}, nil
}

func rawAttr(a tagAttr) string {
	if !a.hasValue {
		return a.name
	}
	q := `"`
	if strings.Contains(a.value, `"`) && !strings.Contains(a.value, "{{") {
		q = "'"
	}
	return a.name + "=" + q + a.value + q
}

// simpleActions reports whether every action in v is a plain value, as
// interpolate needs ({{.ID}}, not {{if}}).
func simpleActions(v string) bool {
	for {
		i := strings.Index(v, "{{")
		if i < 0 {
			return true
		}
		j := actionClose(v[i:])
		if j < 0 {
			return false
		}
		word := strings.Fields(strings.Trim(v[i+2:i+j], "- "))
		if len(word) > 0 {
			switch word[0] {
			case "if", "else", "end", "range", "with", "define", "block", "template", "break", "continue":
				return false
			}
		}
		v = v[i+j+2:]
	}
}

func stripActions(s string) string {
	var b strings.Builder
	for {
		i := strings.Index(s, "{{")
		if i < 0 {
			b.WriteString(s)
			return b.String()
		}
		b.WriteString(s[:i])
		j := actionClose(s[i:])
		if j < 0 {
			return b.String()
		}
		s = s[i+j+2:]
	}
}

var voidElements = map[string]bool{"area": true, "base": true, "br": true, "col": true, "embed": true, "hr": true, "img": true, "input": true, "link": true, "meta": true, "source": true, "track": true, "wbr": true}

// compiler rewrites one file's component tags into template calls.
type compiler struct {
	marks    bool // say in the output which line it comes from
	file     string
	comps    map[string]*componentFile
	pages    []string // page templates, for the hint on an unknown tag
	handlers []handlerUse
	binds    []handlerUse // bound fields, checked like handlers
	slots    bytes.Buffer // {{define}}s of the file's slot contents
	n        int
	blocks   []string // open {{range}}/{{if}}/… at this point of the file
	inSlot   int      // >0 while compiling slot contents
	islands  map[string]*islandFile
	// callExprs are the :props of the component tag whose slots are
	// being compiled, by name: what a typed slot prop (of:"Rows") is
	// the elements of. typed are those props' reads, checked once the
	// owner's type is known (checkSlotTypes).
	callExprs map[string]string
	typed     []slotCheck
	script    *pageScript // a page's browser script: its names in events
	// route and csrf: the set has the functions route and csrfToken,
	// which an lv-action form uses.
	route, csrf bool
	forms       int // live forms so far, for their keys
}

// tagText is a tag's attributes as written, for what reads them whole.
func (c *compiler) tagText(t *tagToken) string {
	var b strings.Builder
	for _, a := range t.attrs {
		b.WriteString(" " + a.name + "=" + a.value + " " + a.raw)
	}
	return b.String()
}

// inRange reports whether the compiler is inside a {{range}}.
func (c *compiler) inRange() bool {
	for _, b := range c.blocks {
		if b == "range" {
			return true
		}
	}
	return false
}

// track follows block actions, to know when a tag sits in a {{range}}.
func (c *compiler) track(action string) {
	words := strings.Fields(strings.Trim(strings.TrimSpace(strings.TrimSuffix(strings.TrimPrefix(action, "{{"), "}}")), "- "))
	if len(words) == 0 {
		return
	}
	switch words[0] {
	case "range", "if", "with", "block", "define":
		c.blocks = append(c.blocks, words[0])
	case "end":
		if len(c.blocks) > 0 {
			c.blocks = c.blocks[:len(c.blocks)-1]
		}
	}
}

func line(src string, i int) int { return strings.Count(src[:i], "\n") + 1 }

// compile rewrites src; offset is src's position in the file, for line
// numbers.
func (c *compiler) compile(src string) (string, error) { return c.compileAt(src, src, 0) }

var capitalTag = regexp.MustCompile(`<(/?)([A-Z]\w*)[^<>]*?(/?)>`)

// lastOpenComponent is the capitalized tag src leaves open, "" for none.
func lastOpenComponent(src string) string {
	var open []string
	for _, m := range capitalTag.FindAllStringSubmatch(src, -1) {
		switch {
		case m[1] == "" && m[3] == "":
			open = append(open, m[2])
		case m[1] == "/" && len(open) > 0:
			open = open[:len(open)-1]
		}
	}
	if len(open) == 0 {
		return ""
	}
	return open[len(open)-1]
}

func (c *compiler) compileAt(file, src string, offset int) (string, error) {
	var out strings.Builder
	at, from := 0, 0 // the file's line at the last mark, and where that is in out
	mark := func(i int) {
		if !c.marks {
			return
		}
		if n := line(file, offset+i); at == 0 || n != at+strings.Count(out.String()[from:], "\n") {
			out.WriteString(markLine(n))
			at, from = n, out.Len()
		}
	}
	mark(0)
	for i, seen := 0, 0; i < len(src); {
		if i > seen+1 {
			mark(i) // past a tag or an action, which may have changed its lines
		}
		seen = i
		switch {
		case strings.HasPrefix(src[i:], "{{"):
			k := actionClose(src[i:])
			if k < 0 {
				return "", fmt.Errorf("%s:%d: unclosed action", c.file, line(file, offset+i))
			}
			c.track(src[i : i+k+2])
			out.WriteString(src[i : i+k+2])
			i += k + 2
		case strings.HasPrefix(src[i:], "<island:"):
			tag, err := readTag(src, i)
			if err != nil {
				return "", fmt.Errorf("%s:%d: %v", c.file, line(file, offset+i), err)
			}
			if !tag.selfClosing {
				// The children are the fallback shown until it mounts.
				if _, _, err := findClose(src, tag.end, tag.name); err != nil {
					return "", fmt.Errorf("%s:%d: <%s>: %v", c.file, line(file, offset+i), tag.name, err)
				}
			}
			call, err := c.islandCall(tag, line(file, offset+i))
			if err != nil {
				return "", err
			}
			if !tag.selfClosing {
				call = strings.Replace(call, "{{island ", "{{lvIsland ", 1)
			}
			out.WriteString(call)
			i = tag.end
		case strings.HasPrefix(src[i:], "</island:"):
			k := strings.IndexByte(src[i:], '>')
			if k < 0 {
				return "", fmt.Errorf("%s:%d: unclosed </island:…>", c.file, line(file, offset+i))
			}
			out.WriteString("</div>")
			i += k + 1
		case strings.HasPrefix(src[i:], "<x-"):
			tag, err := readTag(src, i)
			if err != nil {
				return "", fmt.Errorf("%s:%d: %v", c.file, line(file, offset+i), err)
			}
			if strings.HasPrefix(tag.name, "x-slot:") {
				msg := fmt.Sprintf("<%s> belongs directly inside a component tag", strings.TrimPrefix(tag.name, "x-"))
				if around := lastOpenComponent(src[:i]); around != "" {
					msg += fmt.Sprintf(", and <%s> isn't one here: import %s in <script setup>", around, around)
				}
				return "", fmt.Errorf("%s:%d: %s", c.file, line(file, offset+i), msg)
			}
			end := tag.end
			var children string
			childAt := end
			if !tag.selfClosing {
				close, after, err := findClose(src, end, tag.name)
				if err != nil {
					return "", fmt.Errorf("%s:%d: <%s>: %v", c.file, line(file, offset+i), tag.name, err)
				}
				children, end = src[tag.end:close], after
			}
			call, err := c.call(file, tag, children, offset+childAt, line(file, offset+i))
			if err != nil {
				return "", err
			}
			out.WriteString(call)
			i = end
		case src[i] == '<' && i+1 < len(src) && isLetter(src[i+1]):
			tag, err := readTag(src, i)
			if err != nil {
				out.WriteByte(src[i]) // not a tag after all, as in a<b
				i++
				continue
			}
			lower := strings.ToLower(tag.name)
			if lower == "script" || lower == "style" {
				end := strings.Index(strings.ToLower(src[tag.end:]), "</"+lower)
				if end < 0 {
					end = len(src) - tag.end
				}
				out.WriteString(src[i : tag.end+end])
				i = tag.end + end
				continue
			}
			if err := c.checkNavigate(tag, line(file, offset+i)); err != nil {
				return "", err
			}
			if !hasEventAttr(tag) {
				out.WriteString(src[i:tag.end])
				i = tag.end
				continue
			}
			attrs, err := c.compileAttrs(tag, line(file, offset+i))
			if err != nil {
				return "", err
			}
			if c.inSlot > 0 {
				// Slot contents sit in the component's DOM but belong to
				// the caller: their events go to the caller's scope.
				attrs = append(attrs, tagAttr{raw: "{{liveScopeAttr $}}"})
			}
			post := componentPost(tag, attrs)
			if post != "" {
				fmt.Fprintf(&out, "{{ $lvPost := liveHTTPForm $ %q %q }}", post, fmt.Sprintf("%s#%d", file, offset+i))
				attrs = append(attrs, tagAttr{raw: `data-lv-http action="{{$lvPost.Action}}"`})
			}
			out.WriteString("<" + tag.name)
			for _, a := range attrs {
				if a.name == "lv-csrf" {
					continue // the token field, after the tag
				}
				if a.raw != "" {
					out.WriteString(" " + a.raw)
					continue
				}
				out.WriteString(" " + a.name)
				if a.hasValue {
					q := `"`
					if strings.Contains(a.value, `"`) && !strings.Contains(a.value, "{{") {
						q = "'"
					}
					out.WriteString("=" + q + a.value + q)
				}
			}
			if tag.selfClosing {
				out.WriteString(" />")
			} else {
				out.WriteString(">")
			}
			if post != "" {
				out.WriteString(`<input type="hidden" name="_lv_token" value="{{$lvPost.Token}}">`)
			}
			if c.csrf && strings.EqualFold(tag.name, "form") && (post != "" || hasAttr(tag, "lv-csrf")) {
				field := `<input type="hidden" name="_token" value="{{csrfToken}}">`
				for _, a := range tag.attrs {
					if a.name == "lv-csrf" && a.value != "" {
						// :method: when it renders as a post.
						e, _ := base64.RawURLEncoding.DecodeString(a.value)
						field = `{{if ne (lvFormMethod (` + string(e) + `)) "get"}}` + field + `{{end}}`
					}
				}
				out.WriteString(field)
			}
			i = tag.end
		default:
			out.WriteByte(src[i])
			i++
		}
	}
	return out.String(), nil
}

func isLetter(b byte) bool { return 'a' <= b && b <= 'z' || 'A' <= b && b <= 'Z' }

func hasEventAttr(t *tagToken) bool {
	for _, a := range t.attrs {
		if isEventAttr(a.name) || strings.HasPrefix(a.name, "bind:") || a.name == "lv-loading" || a.name == "lv-action" || a.name == "lv-form" || a.name == "lv-csrf" {
			return true
		}
	}
	return false
}

// checkNavigate refuses an lv-navigate value the client doesn't know.
func (c *compiler) checkNavigate(t *tagToken, ln int) error {
	for _, a := range t.attrs {
		if a.name != "lv-navigate" {
			continue
		}
		if v := a.value; v != "" && v != "replace" && v != "off" && !strings.Contains(v, "{{") {
			return fmt.Errorf("%s:%d: lv-navigate=%q: its value is empty, \"replace\" or \"off\"%s", c.file, ln, v, didYouMean(v, []string{"replace", "off"}))
		}
	}
	return nil
}

// loadingModified reports whether a tag's lv-loading changes a class,
// an attribute or hides it (lv-loading.class, .attr, .remove), not shows it.
func loadingModified(t *tagToken) bool {
	for _, a := range t.attrs {
		if a.name == "hidden" || strings.HasPrefix(a.name, "lv-loading.") {
			return true
		}
	}
	return false
}

func hasAttr(t *tagToken, name string) bool {
	for _, a := range t.attrs {
		if a.name == name {
			return true
		}
	}
	return false
}

// actionAttrs are an lv-action form's: it posts to the named route, also
// without JavaScript.
func (c *compiler) actionAttrs(t *tagToken, a tagAttr, ln int) ([]tagAttr, error) {
	name := strings.TrimSpace(a.value)
	switch {
	case !strings.EqualFold(t.name, "form"):
		return nil, fmt.Errorf("%s:%d: lv-action goes on a <form>, not a <%s>", c.file, ln, t.name)
	case name == "" || strings.ContainsAny(name, "{}\"\x27 "):
		return nil, fmt.Errorf("%s:%d: lv-action=%q: its value is a route's name, such as \"orders.store\"", c.file, ln, a.value)
	case !c.route:
		return nil, fmt.Errorf("%s:%d: lv-action needs a route function (Config.Funcs or ContextFuncs; livelaravel has one)", c.file, ln)
	}
	out := []tagAttr{{name: "lv-action", value: name, hasValue: true}}
	if !hasAttr(t, "action") {
		out = append(out, tagAttr{name: "action", value: `{{route "` + name + `"}}`, hasValue: true})
	}
	if !hasAttr(t, "method") {
		out = append(out, tagAttr{name: "method", value: "post", hasValue: true})
	}
	return out, nil
}

// confirmAttrs reads confirm, confirm-label and confirm-tone on a tag that
// does something (an @event, or a form that posts) as the client's
// lv-confirm ones. A component with a prop of that name keeps it.
func confirmAttrs(t *tagToken, props map[string]propField) {
	acts := strings.EqualFold(t.name, "form")
	for _, a := range t.attrs {
		acts = acts || isEventAttr(a.name)
	}
	if !acts {
		return
	}
	for i, a := range t.attrs {
		name := strings.TrimPrefix(a.name, ":")
		if _, prop := props[name]; prop {
			continue
		}
		switch name {
		case "confirm", "confirm-label", "confirm-tone":
			t.attrs[i].name = strings.TrimSuffix(a.name, name) + "lv-" + name
		}
	}
}

// compileAttrs replaces a tag's @event attributes with lv-* ones.
func (c *compiler) compileAttrs(t *tagToken, ln int) ([]tagAttr, error) {
	var out []tagAttr
	var props map[string]propField
	if cf := c.comps[strings.TrimPrefix(t.name, "x-")]; cf != nil && cf.ct != nil {
		props = cf.ct.props
	}
	confirmAttrs(t, props)
	for _, a := range t.attrs {
		if a.name == "lv-loading" {
			// Shown only while its events run: hidden until then, from
			// the first paint, unless it changes another way.
			out = append(out, a)
			if !loadingModified(t) {
				out = append(out, tagAttr{name: "hidden"})
			}
			continue
		}
		if a.name == "lv-action" {
			act, err := c.actionAttrs(t, a, ln)
			if err != nil {
				return nil, err
			}
			out = append(out, act...)
			continue
		}
		if a.name == "lv-form" {
			// A live form: its key, and the handlers its receipt runs.
			key := fmt.Sprintf("%s#%d", c.file, c.forms)
			c.forms++
			out = append(out, tagAttr{name: "lv-form", value: key, hasValue: true})
			use := handlerUse{nargs: formUse, form: key, route: formRoute(t, c.tagText(t)), file: c.file, line: ln}
			use.method = "POST"
			if a.value == "dynamic" {
				use.method = ""
			} else if a.value != "" {
				use.method = strings.ToUpper(a.value)
			}
			for _, b := range t.attrs {
				switch b.name {
				case "action":
					use.action = literalFormPath(b.value)
				case "lv-success":
					use.success = strings.TrimSpace(b.value)
				case "lv-error":
					use.fail = strings.TrimSpace(b.value)
				}
			}
			for _, h := range []string{use.success, use.fail} {
				if h == "" {
					continue
				}
				if strings.Contains(h, "{{") || strings.ContainsAny(h, "() ") {
					return nil, fmt.Errorf("%s:%d: lv-success and lv-error name a handler, such as \"Saved\", with no arguments: it takes the route's answer (a live.Response) or nothing", c.file, ln)
				}
				c.handlers = append(c.handlers, handlerUse{name: h, nargs: receiptUse, file: c.file, line: ln})
			}
			c.handlers = append(c.handlers, use)
			continue
		}
		if strings.HasPrefix(a.name, "bind:") {
			b, err := c.bindAttrs(t, a, ln)
			if err != nil {
				return nil, err
			}
			out = append(out, b...)
			continue
		}
		if !isEventAttr(a.name) {
			out = append(out, a)
			continue
		}
		ev, err := c.eventAttrs(a, ln)
		if err != nil {
			return nil, err
		}
		out = append(out, ev...)
	}
	return out, nil
}

// call is the template call of one component tag.
func (c *compiler) call(file string, tag *tagToken, children string, childOffset, ln int) (string, error) {
	name := strings.TrimPrefix(tag.name, "x-")
	cf, ok := c.comps[name]
	if !ok {
		names := make([]string, 0, len(c.comps))
		for n := range c.comps {
			names = append(names, "x-"+n)
		}
		hint := didYouMean(tag.name, names)
		if slices.Contains(c.pages, name+".html") || slices.Contains(c.pages, strings.ReplaceAll(name, "-", "_")+".html") {
			hint = fmt.Sprintf(" (%s.html has no component struct: define a struct %s embedding live.Component in Go, and run the app with laravel live:dev or the live command, or add var _ = live.Register[%s]())", name, pascal(name), pascal(name))
		}
		return "", fmt.Errorf("%s:%d: <%s>: no component %q%s", c.file, ln, tag.name, name, hint)
	}
	if cf.document {
		return "", fmt.Errorf("%s:%d: document layout <%s> must be the only page root", file, ln, cf.ct.typ.Name())
	}
	ct := cf.ct
	tag, fall := takeFall(tag)
	prevExprs := c.callExprs
	c.callExprs = map[string]string{}
	defer func() { c.callExprs = prevExprs }()
	for _, a := range tag.attrs {
		if strings.HasPrefix(a.name, ":") {
			c.callExprs[strings.TrimPrefix(a.name, ":")] = strings.TrimSpace(a.value)
		}
	}
	// The variables its slots read from around the tag ({{range $r := …}}
	// <Card>{{$r.Name}}</Card>), which the call hands them.
	vars := freeVars(children, len(ct.argSlots) > 0)

	// Named slots are <x-slot:name> children; the rest is the default slot.
	slots := map[string]string{} // slot → its value in the call: a template's name, quoted, or a choice of them
	var argSlots []string        // "$aslot:name" (lvSlotEntry …) pairs, in order
	argEntries := map[string]int{}
	var def strings.Builder
	// An :if chain of slot tags (<slot:title :if="…">, <slot:title :else>)
	// is one value, chosen as the call is made: the first true branch's
	// (or (and C1 "t1") (and C2 "t2") "t3"), or none when no branch is.
	// and and or stop at the first that decides, so a branch's condition
	// is read only when the ones before were false.
	var chain *slotChain
	var preamble strings.Builder // the rows of slot tags with a :for, gathered before the call
	flush := func() {
		if chain == nil {
			return
		}
		v := "(or " + strings.Join(chain.parts, " ") + ")"
		if chain.arg {
			argSlots = append(argSlots, strconv.Quote("$aslot:"+chain.slot), v)
		} else {
			slots[chain.slot] = v
		}
		chain = nil
	}
	for i := 0; i < len(children); {
		// A slot's tag leaves a hole of its size, so what comes after it
		// keeps its place in the file.
		def.WriteString(holeFor(children[def.Len():i]))
		j, err := nextSlotTag(children, i)
		if err != nil {
			return "", fmt.Errorf("%s:%d: %v", c.file, line(file, childOffset+i+j), err)
		}
		if j < 0 {
			flush()
			def.WriteString(children[i:])
			break
		}
		pre := children[i : i+j]
		i += j
		st, err := readTag(children, i)
		if err != nil {
			return "", fmt.Errorf("%s:%d: %v", c.file, line(file, childOffset+i), err)
		}
		slot := strings.TrimPrefix(st.name, "x-slot:")
		kind, cond, err := directive(c.file, file, st, childOffset+i)
		if err != nil {
			return "", err
		}
		// A {{range}} around the slot tag alone, as a :for writes it: a
		// slot row per item.
		if lp := slotLoopAt(children, pre, i, st); lp != nil {
			as := ct.argSlots[slot]
			switch {
			case as == nil || !as.repeated:
				return "", fmt.Errorf("%s:%d: <%s>: a :for repeats a slot whose field is a slice of rows, and %s isn't one", c.file, line(file, childOffset+i), st.name, slot)
			case kind != "":
				return "", fmt.Errorf("%s:%d: <%s :%s>: a slot tag takes :for or :%s, not both", c.file, line(file, childOffset+i), st.name, kind, kind)
			case len(lp.vars) == 0:
				return "", fmt.Errorf("%s:%d: <%s>: name the :for's item, as :for=\"_, c := range Columns\"", c.file, line(file, childOffset+i), st.name)
			}
			flush()
			def.WriteString(pre[:len(pre)-len(lp.open)])
			close, _, err := slotClose(children, st)
			if err != nil {
				return "", fmt.Errorf("%s:%d: <%s>: %v", c.file, line(file, childOffset+i), st.name, err)
			}
			entry, err := c.argSlotEntry(file, ct, slot, as, st, children[st.end:close], childOffset+st.end, line(file, childOffset+i), vars, lp.vars...)
			if err != nil {
				return "", err
			}
			c.n++
			list := fmt.Sprintf("$lvSlots%d", c.n)
			preamble.WriteString("{{" + list + " := lvSlotList}}" + lp.action + "{{" + list + " = lvSlotAppend " + list + " " + entry + "}}{{end}}")
			argSlots = append(argSlots, strconv.Quote("$aslots:"+slot), list)
			i = lp.end
			continue
		}
		if kind == "else-if" || kind == "else" {
			switch {
			case chain == nil || blankHTML(pre) != "":
				return "", fmt.Errorf("%s:%d: <%s :%s>: no :if before it; :%s goes on the slot tag right after an :if's or :else-if's", c.file, line(file, childOffset+i), st.name, kind, kind)
			case chain.slot != slot:
				return "", fmt.Errorf("%s:%d: <%s :%s>: the chain is <%s>'s; its tags are one slot's", c.file, line(file, childOffset+i), st.name, kind, "x-slot:"+chain.slot)
			}
			// Spaces and comments between branches aren't content.
		} else {
			flush()
			def.WriteString(pre)
		}
		// branch is a slot value as this tag's branch of its chain.
		branch := func(v string) string {
			if kind == "else" {
				return v
			}
			return "(and (" + oneLine(cond.value) + ") " + v + ")"
		}
		if kind == "if" {
			chain = &slotChain{slot: slot}
		}
		if as := ct.argSlots[slot]; as != nil {
			close, after, err := slotClose(children, st)
			if err != nil {
				return "", fmt.Errorf("%s:%d: <%s>: %v", c.file, line(file, childOffset+i), st.name, err)
			}
			entry, err := c.argSlotEntry(file, ct, slot, as, st, children[st.end:close], childOffset+st.end, line(file, childOffset+i), vars)
			if err != nil {
				return "", err
			}
			if kind == "" || kind == "if" {
				if !as.repeated && argEntries[slot] > 0 {
					return "", fmt.Errorf("%s:%d: <%s>: %s takes one; make it a slice of rows to repeat it", c.file, line(file, childOffset+i), st.name, slot)
				}
				argEntries[slot]++
			}
			if kind == "" {
				argSlots = append(argSlots, strconv.Quote("$aslot:"+slot), entry)
			} else {
				chain.arg = true
				chain.parts = append(chain.parts, branch(entry))
			}
			i = after
			if kind == "else" {
				flush()
			}
			continue
		}
		if _, ok := ct.slots[slot]; !ok {
			var names []string
			for n := range ct.slots {
				if n != "" {
					names = append(names, n)
				}
			}
			for n := range ct.argSlots {
				names = append(names, n)
			}
			return "", fmt.Errorf("%s:%d: <%s>: %s has no slot %q (add a live.Node field %s)%s", c.file, line(file, childOffset+i), st.name, ct.typ.Name(), slot, pascal(slot), didYouMean(slot, names))
		}
		if hasAttr(st, "v-slot") {
			return "", fmt.Errorf("%s:%d: <%s v-slot>: %s's %s slot passes no value (a live.Node); v-slot takes the props of a live.Slot[T]", c.file, line(file, childOffset+i), st.name, ct.typ.Name(), slot)
		}
		var name string
		if st.selfClosing {
			i = st.end // nothing to put in the slot
			if kind == "" {
				continue
			}
			name = c.define("", vars) // given, empty
		} else {
			close, after, err := findClose(children, st.end, st.name)
			if err != nil {
				return "", fmt.Errorf("%s:%d: <%s>: %v", c.file, line(file, childOffset+i), st.name, err)
			}
			c.inSlot++
			body, err := c.compileAt(file, children[st.end:close], childOffset+st.end)
			c.inSlot--
			if err != nil {
				return "", err
			}
			name = c.define(body, vars)
			i = after
		}
		if kind == "" {
			slots[slot] = strconv.Quote(name)
			continue
		}
		chain.parts = append(chain.parts, branch(strconv.Quote(name)))
		if kind == "else" {
			flush()
		}
	}
	if body := def.String(); strings.TrimSpace(hole.ReplaceAllString(body, "")) != "" {
		if _, ok := ct.slots[""]; !ok {
			return "", fmt.Errorf("%s:%d: <%s> has children, but %s has no Children live.Node field to put them in", c.file, ln, tag.name, ct.typ.Name())
		}
		c.inSlot++
		compiled, err := c.compileAt(file, body, childOffset)
		c.inSlot--
		if err != nil {
			return "", err
		}
		slots[""] = strconv.Quote(c.define(compiled, vars))
	}

	var on []string // "$on:event" "Handler" pairs: events the component emits
	if ct.live {
		kept := tag.attrs[:0:0]
		for _, a := range tag.attrs {
			if !isEventAttr(a.name) {
				kept = append(kept, a)
				continue
			}
			event := strings.TrimPrefix(strings.TrimPrefix(a.name, "@"), "lv:")
			if domEvents[strings.Split(event, ".")[0]] {
				return "", fmt.Errorf("%s:%d: <%s %s>: %s is a live component, so its DOM events are its own: handle them in its template (or live.Emit a named event)", c.file, ln, tag.name, a.name, ct.typ.Name())
			}
			h := strings.TrimSpace(a.value)
			if !isExportedIdent(h) {
				return "", fmt.Errorf("%s:%d: <%s %s=%q>: name a handler, as @%s=\"Drop\"; it gets the emitted values", c.file, ln, tag.name, a.name, a.value, event)
			}
			c.handlers = append(c.handlers, handlerUse{name: h, nargs: -1, file: c.file, line: ln})
			on = append(on, strconv.Quote("$on:"+event), strconv.Quote(h))
		}
		tag = &tagToken{name: tag.name, attrs: kept, end: tag.end, selfClosing: tag.selfClosing}
	}
	if err := c.checkNavigate(tag, ln); err != nil {
		return "", err
	}
	if err := c.checkFallEvents(cf, tag, ln); err != nil {
		return "", err
	}
	attrs, err := c.compileAttrs(tag, ln)
	if err != nil {
		return "", err
	}
	seen := map[string]bool{}
	var args []string
	hasKey := false
	showExpr, showRef := "", ""
	if c.inSlot > 0 && hasEventAttr(tag) {
		args = append(args, strconv.Quote("$extra:lv-scope"), "(liveScope $)")
	}
	bound := false // v-bind gives props too
	for _, a := range attrs {
		key := a.name
		if key == "v-bind" {
			if strings.TrimSpace(a.value) == "" {
				return "", fmt.Errorf("%s:%d: <%s v-bind>: an expression is empty", c.file, ln, tag.name)
			}
			bound = true
			args = append(args, strconv.Quote("$bind"), "("+a.value+")")
			if m := refReadRe.FindStringSubmatch(strings.TrimSpace(a.value)); m != nil && ct.live {
				args = append(args, strconv.Quote("$from"), strconv.Quote(m[1]))
			}
			continue
		}
		dynamic := strings.HasPrefix(key, ":")
		key = strings.TrimPrefix(key, ":")
		var expr string
		switch {
		case dynamic:
			if strings.TrimSpace(a.value) == "" {
				return "", fmt.Errorf("%s:%d: <%s> %s: an expression is empty", c.file, ln, tag.name, a.name)
			}
			expr = "(" + a.value + ")"
		case !a.hasValue:
			expr = "true"
		default:
			expr = interpolate(a.value)
		}
		if p, isProp := ct.props[key]; isProp {
			seen[key] = true
			if m := refReadRe.FindStringSubmatch(strings.TrimSpace(a.value)); m != nil && isState(p.typ) {
				// A page script's ref for a State prop: shared, so the
				// component's set(prop, v) writes the ref.
				expr = "(lvRefProp $ `" + m[1] + "`)"
				if key == ct.show {
					showRef = m[1]
				}
			}
			if key == ct.show {
				showExpr = expr
			}
			if !dynamic && a.hasValue && !strings.Contains(a.value, "{{") {
				if _, err := convert(p.typ, a.value); err != nil {
					return "", fmt.Errorf("%s:%d: <%s %s=%q>: %v", c.file, ln, tag.name, key, a.value, err)
				}
			}
			if !a.hasValue && p.typ.Kind() != reflect.Bool {
				return "", fmt.Errorf("%s:%d: <%s %s>: give %s a value; it is a %s", c.file, ln, tag.name, key, key, p.typ)
			}
			args = append(args, strconv.Quote(key), expr)
			continue
		}
		if key == "v-slot" || strings.HasPrefix(key, "#") {
			return "", fmt.Errorf("%s:%d: <%s %s>: %s's children are a live.Node, which passes no value; v-slot goes on a <slot:…> tag of a live.Slot[T]", c.file, ln, tag.name, a.name, ct.typ.Name())
		}
		if key == "async" {
			// Its Mount runs in the background: see asyncmount.go.
			if why := asyncMounts(ct); why != "" {
				return "", fmt.Errorf("%s:%d: <%s async>: %s %s", c.file, ln, tag.name, ct.typ.Name(), why)
			}
			args = append(args, strconv.Quote("$async"), expr)
			continue
		}
		if key == "delay" && hasAsync(tag, ct) {
			if n, err := strconv.Atoi(a.value); !dynamic && !strings.Contains(a.value, "{{") && (err != nil || n < 0) {
				return "", fmt.Errorf("%s:%d: <%s delay=%q>: it is how many milliseconds to wait before what :if=\"Loading\" shows, such as delay=\"500\"", c.file, ln, tag.name, a.value)
			}
			args = append(args, strconv.Quote("$delay"), expr)
			continue
		}
		if key == waitAttr && cf.rootTag == "" && ct.attrs < 0 {
			continue // no one element to hold back: it shows at once
		}
		if key == "key" {
			hasKey = true
			args = append(args, strconv.Quote("$key"), expr)
			continue
		}
		if !validAttrName(key) {
			return "", fmt.Errorf("%s:%d: <%s %s>: not an attribute a component passes on (inline script); use @%s", c.file, ln, tag.name, a.name, strings.TrimPrefix(strings.ToLower(key), "on"))
		}
		if ok, err := cf.fallsTo(key, a, dynamic); err != nil {
			return "", fmt.Errorf("%s:%d: <%s %s>: %w", c.file, ln, tag.name, a.name, err)
		} else if ok {
			args = append(args, strconv.Quote("$extra:"+key), expr)
			continue
		}
		if cf.rootTag == "" && strings.HasPrefix(key, "lv-") && !strings.HasPrefix(key, "lv-scope") {
			event, _, _ := strings.Cut(strings.TrimPrefix(key, "lv-"), "-")
			return "", fmt.Errorf("%s:%d: <%s @%s>: %s's template has no single root element for the event to land on; wrap it in one element, or mark one with attrs", c.file, ln, tag.name, event, ct.typ.Name())
		}
		if ct.attrs < 0 && !tmplcheck.ExtraAllowed(key, cf.rootTag) {
			hint := ""
			if cf.rootTag == "" {
				hint = "; to let attributes through, mark an element in its template with attrs"
			}
			return "", fmt.Errorf("%s:%d: <%s %s>: %s has no prop %q and <%s> takes no such attribute%s%s", c.file, ln, tag.name, a.name, ct.typ.Name(), key, cmpOr(cf.rootTag, "?"), didYouMean(key, ct.order), hint)
		}
		args = append(args, strconv.Quote("$extra:"+key), expr)
	}
	for _, name := range ct.order {
		if ct.props[name].required && !seen[name] && !bound {
			return "", fmt.Errorf("%s:%d: <%s>: %s is required", c.file, ln, tag.name, name)
		}
	}
	if ct.live && !hasKey && c.inRange() {
		return "", fmt.Errorf("%s:%d: <%s> is a live component%s inside {{range}}: give it key=\"{{.ID}}\" (any value unique in the list) so each item keeps its state", c.file, ln, tag.name, because(ct))
	}
	for _, s := range sortedKeys(slots) {
		args = append(args, strconv.Quote("$slot:"+s), slots[s])
	}
	args = append(args, argSlots...)
	args = append(args, on...)
	if fall {
		args = append(args, strconv.Quote("$fall"), "$.LiveFall")
	}
	for _, v := range vars {
		args = append(args, strconv.Quote("$var:"+v), "$"+v)
	}
	c.n++
	site := fmt.Sprintf("%s:%d", c.file, c.n)
	call := `{{template "x-` + name + `" (xnew $ . "` + name + `" ` + strconv.Quote(site) + ` ` + strings.Join(args, " ") + `)}}`
	if showExpr != "" {
		// Its show State: drawn, and mounted, only while true.
		closed := ""
		if ct.ahead && showRef != "" {
			// Shown by the browser's ref: open there first.
			closed = `{{else}}{{lvAhead $ . ` + strconv.Quote(showRef) + ` "` + name + `" ` + strconv.Quote(site) + ` ` + strings.Join(args, " ") + `}}`
		}
		call = `{{if lvShown ` + showExpr + `}}` + call + closed + `{{end}}`
	}
	return preamble.String() + call, nil
}

func cmpOr(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

// argSlotEntry compiles one <slot:col label="ID" as="$o">…</slot:col>
// of a slot that takes a value: its content defined as a template that
// binds the value to as, and its attributes as the row's fields.
func (c *compiler) argSlotEntry(file string, ct *componentType, slot string, as *argSlot, st *tagToken, body string, offset, ln int, vars []string, loop ...string) (string, error) {
	name := "$it"
	var kv []string
	vslot, hasAs := "", false
	for _, a := range st.attrs {
		if a.name == ":if" || a.name == ":else-if" || a.name == ":else" {
			continue // the call's (call)
		}
		if a.name == "v-slot" {
			vslot = a.value
			continue
		}
		if a.name == "as" {
			name, hasAs = strings.TrimSpace(a.value), true
			if !validIndex(name) || !strings.HasPrefix(name, "$") {
				return "", fmt.Errorf("%s:%d: <%s as=%q>: name a variable, like as=\"$row\"", c.file, ln, st.name, a.value)
			}
			continue
		}
		key := strings.TrimPrefix(a.name, ":")
		if _, ok := as.attrs[key]; !ok || !as.repeated {
			return "", fmt.Errorf("%s:%d: <%s %s>: the slot's rows have no field %s%s", c.file, ln, st.name, a.name, pascal(key), didYouMean(key, as.order))
		}
		expr := interpolate(a.value)
		switch {
		case strings.HasPrefix(a.name, ":"):
			expr = "(" + a.value + ")"
		case !a.hasValue:
			expr = "true"
		}
		kv = append(kv, strconv.Quote(key), expr)
	}
	// A :for's variables: each entry carries its own, and the content
	// reads them as the caller's.
	for _, v := range loop {
		kv = append(kv, strconv.Quote("$var:"+v), "$"+v)
		if !slices.Contains(vars, v) {
			vars = append(vars, v)
		}
	}
	binding, typed, err := c.slotBinding(slot, as, &name, vslot, hasAs, body)
	if err != nil {
		return "", fmt.Errorf("%s:%d: <%s>: %v", c.file, ln, st.name, err)
	}
	c.inSlot++
	compiled, err := c.compileAt(file, body, offset)
	c.inSlot--
	if err != nil {
		return "", err
	}
	c.n++
	tmpl := fmt.Sprintf("slot:%s:%d", c.file, c.n)
	fmt.Fprintf(&c.slots, "{{define %q}}{{%s := slotArg $}}%s%s{{range slotDot $}}%s{{end}}{{end}}", tmpl, name, binding, slotPrelude(vars), compiled)
	for _, v := range typed {
		v.tmpl, v.file, v.line, v.tag = tmpl, c.file, ln, st.name
		c.typed = append(c.typed, v)
	}
	return "(lvSlotEntry " + strconv.Quote(tmpl) + " " + strings.Join(kv, " ") + ")", nil
}

// slotBinding is what a slot tag's content names the slot's value: the
// variables its v-slot takes from the value named *name, and the checks
// of what the content reads of them. as on a slot that names its props
// (deprecated) takes the first.
func (c *compiler) slotBinding(slot string, as *argSlot, name *string, vslot string, hasAs bool, body string) (string, []slotCheck, error) {
	var b strings.Builder
	var typed []slotCheck
	// typedRead notes that the content reads v (with path into it) as a
	// prop of:"Rows": an element of what the caller passes as :rows.
	typedRead := func(p *slotProp, v string, path ...string) {
		if p.of == "" {
			return
		}
		if expr, ok := c.callExprs[kebab(p.of)]; ok {
			typed = append(typed, slotCheck{v: v, path: path, expr: expr, prop: p.name})
		}
	}
	bind := func(p *slotProp, v string) error {
		if p.field == "" {
			fmt.Fprintf(&b, "{{%s := %s}}", v, *name)
		} else {
			fmt.Fprintf(&b, "{{%s := %s.%s}}", v, *name, p.field)
		}
		typedRead(p, v)
		return checkSlotReads(p.typ, v, body)
	}
	switch {
	case vslot != "" && hasAs:
		return "", nil, fmt.Errorf("as and v-slot both name the slot's value; keep v-slot")
	case vslot != "":
		whole, binds, err := parseVSlot(vslot)
		if err != nil {
			return "", nil, err
		}
		if whole != "" {
			*name = "$" + whole
			for i := range as.props {
				if p := &as.props[i]; p.field != "" {
					typedRead(p, *name, p.field)
				}
			}
			return "", typed, checkSlotReads(as.elem, *name, body)
		}
		if len(as.props) == 0 {
			return "", nil, fmt.Errorf("the %s slot names no props: take its value whole, as v-slot=\"value\", or name them with live tags on %s's fields", slot, as.elem)
		}
		var names []string
		for _, p := range as.props {
			names = append(names, p.name)
		}
		for _, bd := range binds {
			p := as.prop(bd.prop)
			if p == nil {
				return "", nil, fmt.Errorf("v-slot: the %s slot has no prop %s%s; it has %s", slot, bd.prop, didYouMean(bd.prop, names), strings.Join(names, ", "))
			}
			if err := bind(p, "$"+bd.name); err != nil {
				return "", nil, err
			}
		}
		return b.String(), typed, nil
	case hasAs && len(as.props) > 0 && as.props[0].field != "":
		v := *name
		*name = "$it"
		if v == "$it" {
			*name = "$lvSlotValue"
		}
		err := bind(&as.props[0], v)
		return b.String(), typed, err
	}
	return "", nil, checkSlotReads(as.elem, *name, body)
}

func (c *compiler) define(body string, vars []string) string {
	c.n++
	name := fmt.Sprintf("slot:%s:%d", c.file, c.n)
	fmt.Fprintf(&c.slots, "{{define %q}}%s{{range slotDot $}}%s{{end}}{{end}}", name, slotPrelude(vars), body)
	return name
}

// slotPrelude declares in a slot's template the caller's variables it
// reads, which the tag's call passed (slotVar).
func slotPrelude(vars []string) string {
	var b strings.Builder
	for _, v := range vars {
		fmt.Fprintf(&b, "{{$%s := slotVar $ %q}}", v, v)
	}
	return b.String()
}

var (
	slotActions = regexp.MustCompile(`(?s)\{\{.*?\}\}|\s[:@][\w:.-]*=(?:"[^"]*"|'[^']*')`)
	slotStrings = regexp.MustCompile("\"(?:[^\"\\\\]|\\\\.)*\"|`[^`]*`")
	slotVarUse  = regexp.MustCompile(`\$([A-Za-z_]\w*)`)
	vslotAttr   = regexp.MustCompile(`\sv-slot=(?:"([^"]*)"|'([^']*)')`)
	slotVarDecl = regexp.MustCompile(`\$([A-Za-z_]\w*)\s*(?:,\s*\$([A-Za-z_]\w*)\s*)?:=|\bas=["']\$([A-Za-z_]\w*)`)
)

// freeVars are the variables a tag's children read but don't declare,
// in its actions and its tags' :prop and @event values. $it, a value
// slot's own, is left out where the component has one.
func freeVars(children string, argSlots bool) []string {
	declared := map[string]bool{"lvd": true}
	if argSlots {
		declared["it"] = true
	}
	for _, m := range slotVarDecl.FindAllStringSubmatch(children, -1) {
		for _, v := range m[1:] {
			declared[v] = v != "" || declared[v]
		}
	}
	for _, m := range vslotAttr.FindAllStringSubmatch(children, -1) {
		for _, v := range vslotVars(m[1] + m[2]) {
			declared[v] = true
		}
	}
	seen := map[string]bool{}
	var out []string
	for _, part := range slotActions.FindAllString(children, -1) {
		if !strings.HasPrefix(part, "{{") {
			// A :prop or @event value is an expression inside quotes, not a string.
			_, v, _ := strings.Cut(part, "=")
			part = v[1 : len(v)-1]
		}
		part = slotStrings.ReplaceAllString(part, `""`)
		for _, m := range slotVarUse.FindAllStringSubmatch(part, -1) {
			if v := m[1]; !declared[v] && !seen[v] {
				seen[v] = true
				out = append(out, v)
			}
		}
	}
	sort.Strings(out)
	return out
}

// nextSlotTag is where the next of a component's own slot tags starts
// in its children, from i, as an offset from i; -1 when there is none.
// On an error, the offset is the tag's that has it.
// A slot tag is the nearest component's, as in Vue: a component tag in
// the children, with its slot tags, is passed over whole (it is default
// content, or a slot's), and so are actions and comments.
func nextSlotTag(children string, i int) (int, error) {
	for k := i; k < len(children); {
		switch {
		case strings.HasPrefix(children[k:], "{{"):
			e := actionClose(children[k:])
			if e < 0 {
				return -1, nil
			}
			k += e + 2
		case strings.HasPrefix(children[k:], "<!--"):
			e := strings.Index(children[k:], "-->")
			if e < 0 {
				return -1, nil
			}
			k += e + 3
		case strings.HasPrefix(children[k:], "<x-slot:"):
			return k - i, nil
		case strings.HasPrefix(children[k:], "<x-"):
			t, err := readTag(children, k)
			if err != nil {
				return k - i, err
			}
			if t.selfClosing {
				k = t.end
				continue
			}
			_, after, err := findClose(children, t.end, t.name)
			if err != nil {
				return k - i, fmt.Errorf("<%s>: %v", t.name, err)
			}
			k = after
		default:
			k++
		}
	}
	return -1, nil
}

// slotClose is where a slot tag's content ends and what follows its
// close: none for <slot:name … />.
func slotClose(src string, st *tagToken) (close, after int, err error) {
	if st.selfClosing {
		return st.end, st.end, nil
	}
	return findClose(src, st.end, st.name)
}

// interpolate turns an attribute value with {{actions}} into one
// template expression: "row-{{.ID}}" is (print "row-" .ID).
func interpolate(v string) string {
	if !strings.Contains(v, "{{") {
		return strconv.Quote(v)
	}
	// A lone action keeps its value's type: disabled="{{.Disabled}}" is a
	// boolean attribute.
	if strings.HasPrefix(v, "{{") && strings.HasSuffix(v, "}}") && strings.Count(v, "{{") == 1 {
		return "(" + strings.TrimSpace(strings.Trim(v[2:len(v)-2], "-")) + ")"
	}
	var parts []string
	for v != "" {
		i := strings.Index(v, "{{")
		if i < 0 {
			parts = append(parts, strconv.Quote(v))
			break
		}
		if i > 0 {
			parts = append(parts, strconv.Quote(v[:i]))
		}
		j := actionClose(v[i:])
		if j < 0 {
			parts = append(parts, strconv.Quote(v[i:]))
			break
		}
		parts = append(parts, "("+strings.TrimSpace(v[i+2:i+j])+")")
		v = v[i+j+2:]
	}
	return "(print " + strings.Join(parts, " ") + ")"
}

type tagAttr struct {
	name, value string
	hasValue    bool
	raw         string // written as is, in place of name="value"
	at, to      int    // where readTag read it: src[at:to]
}

type tagToken struct {
	name        string
	attrs       []tagAttr
	selfClosing bool
	end         int // index after '>'
}

// readTag reads the start tag at src[i] ('<'), whose attribute values
// may hold {{actions}}.
func readTag(src string, i int) (*tagToken, error) {
	j := i + 1
	for j < len(src) && !isSpace(src[j]) && src[j] != '>' && !strings.HasPrefix(src[j:], "/>") && !strings.HasPrefix(src[j:], "{{") {
		j++
	}
	t := &tagToken{name: src[i+1 : j]}
	for {
		for j < len(src) && isSpace(src[j]) {
			j++
		}
		if j >= len(src) {
			return nil, fmt.Errorf("<%s>: unclosed tag", t.name)
		}
		if src[j] == '>' {
			t.end = j + 1
			return t, nil
		}
		if strings.HasPrefix(src[j:], "/>") {
			t.selfClosing, t.end = true, j+2
			return t, nil
		}
		// A name may hold actions: {{if .Disabled}}disabled{{end}} reads
		// as two verbatim tokens.
		k := j
		for k < len(src) && !isSpace(src[k]) && src[k] != '=' && src[k] != '>' && !strings.HasPrefix(src[k:], "/>") {
			if strings.HasPrefix(src[k:], "{{") {
				e := actionClose(src[k:])
				if e < 0 {
					return nil, fmt.Errorf("<%s>: unclosed action", t.name)
				}
				k += e + 2
				continue
			}
			k++
		}
		a := tagAttr{name: src[j:k], at: j}
		j = k
		if j < len(src) && src[j] == '=' {
			j++
			if j >= len(src) || (src[j] != '"' && src[j] != '\'') {
				return nil, fmt.Errorf("<%s %s>: quote the value", t.name, a.name)
			}
			q := src[j]
			k = j + 1
			for k < len(src) && src[k] != q {
				if strings.HasPrefix(src[k:], "{{") {
					if e := actionClose(src[k:]); e >= 0 {
						k += e + 2
						continue
					}
				}
				k++
			}
			if k >= len(src) {
				return nil, fmt.Errorf("<%s %s>: unclosed value", t.name, a.name)
			}
			a.value, a.hasValue = src[j+1:k], true
			j = k + 1
		}
		a.to = j
		t.attrs = append(t.attrs, a)
	}
}

// findClose finds the </name> matching a start tag ending at from,
// counting nested tags of the same name.
func findClose(src string, from int, name string) (close, after int, err error) {
	depth := 1
	for i := from; i < len(src); {
		switch {
		case strings.HasPrefix(src[i:], "{{"):
			if k := actionClose(src[i:]); k >= 0 {
				i += k + 2
				continue
			}
			i++
		case strings.HasPrefix(src[i:], "</"+name+">"):
			depth--
			if depth == 0 {
				return i, i + len(name) + 3, nil
			}
			i += len(name) + 3
		case strings.HasPrefix(src[i:], "<"+name) && i+len(name)+1 < len(src) && (isSpace(src[i+len(name)+1]) || src[i+len(name)+1] == '>' || src[i+len(name)+1] == '/'):
			t, err := readTag(src, i)
			if err != nil {
				return 0, 0, err
			}
			if !t.selfClosing {
				depth++
			}
			i = t.end
		default:
			i++
		}
	}
	return 0, 0, fmt.Errorf("no </%s>", name)
}

func isSpace(b byte) bool { return b == ' ' || b == '\n' || b == '\t' || b == '\r' }

func sortedKeys(m map[string]string) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// didYouMean suggests the closest of names to s.
func didYouMean(s string, names []string) string {
	best, bestD := "", 3
	for _, n := range names {
		if d := distance(s, n); d < bestD {
			best, bestD = n, d
		}
	}
	if best == "" {
		return ""
	}
	return fmt.Sprintf(" (did you mean %s?)", best)
}

func distance(a, b string) int {
	prev := make([]int, len(b)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(a); i++ {
		cur := make([]int, len(b)+1)
		cur[0] = i
		for j := 1; j <= len(b); j++ {
			cost := 1
			if a[i-1] == b[j-1] {
				cost = 0
			}
			cur[j] = min(prev[j]+1, cur[j-1]+1, prev[j-1]+cost)
		}
		prev = cur
	}
	return prev[len(b)]
}

// funcs are the component runtime: xnew builds a component for one use.
// renderAttrs renders the caller's fallthrough attributes over the
// component's defaults, name and value pairs: class is appended to, the
// rest replace. A true value is a bare attribute; false and nil leave it
// out.
func renderAttrs(caller []attrKV, defaults []any) (template.HTMLAttr, error) {
	if len(defaults)%2 != 0 {
		return "", fmt.Errorf("live: attrs takes name, value pairs")
	}
	var few [12]attrKV
	all := few[:0]
	set := func(name string, v any) *attrKV {
		for i := range all {
			if all[i].name == name {
				return &all[i]
			}
		}
		all = append(all, attrKV{name, v})
		return nil
	}
	var own []string
	for i := 0; i < len(defaults); i += 2 {
		k, ok := defaults[i].(string)
		if !ok {
			return "", fmt.Errorf("live: attrs: name %v is not a string", defaults[i])
		}
		if name, ok := strings.CutPrefix(k, "$own:"); ok {
			own = append(own, name)
			continue
		}
		if had := set(k, defaults[i+1]); had != nil {
			had.value = defaults[i+1]
		}
	}
	for _, a := range caller {
		if slices.Contains(own, a.name) {
			continue // the element's own value is dynamic: it wins
		}
		had := set(a.name, a.value)
		switch {
		case had == nil:
		case a.name == "class":
			had.value = strings.TrimSpace(fmt.Sprint(had.value) + " " + fmt.Sprint(a.value))
		default:
			had.value = a.value
		}
	}
	var sb strings.Builder
	for _, a := range all {
		if !validAttrName(a.name) {
			return "", fmt.Errorf("live: attrs: %q is not an attribute name", a.name)
		}
		switch v := a.value.(type) {
		case nil:
		case bool:
			if v {
				sb.WriteByte(' ')
				sb.WriteString(a.name)
			}
		default:
			text, ok := v.(string)
			if !ok {
				text = fmt.Sprint(v)
			}
			switch lk := strings.ToLower(a.name); {
			case urlAttrs[lk] && !safeURL(text):
				text = "#ZgotmplZ" // as html/template writes an unsafe URL
			case lk == "srcdoc":
				return "", fmt.Errorf("live: attrs: srcdoc is HTML, which a component doesn't take as an attribute")
			}
			sb.WriteByte(' ')
			sb.WriteString(a.name)
			sb.WriteString(`="`)
			sb.WriteString(template.HTMLEscapeString(text))
			sb.WriteByte('"')
		}
	}
	return template.HTMLAttr(strings.TrimPrefix(sb.String(), " ")), nil
}

func validAttrName(k string) bool {
	if k == "" || strings.HasPrefix(strings.ToLower(k), "on") {
		return false // event handler attributes would run script
	}
	for _, r := range k {
		if !(r == '-' || r == '_' || r == ':' || r == '.' || r == '@' || '0' <= r && r <= '9' || 'a' <= r && r <= 'z' || 'A' <= r && r <= 'Z') {
			return false
		}
	}
	return true
}

func isExportedIdent(s string) bool {
	if s == "" || !('A' <= s[0] && s[0] <= 'Z') {
		return false
	}
	for i := 0; i < len(s); i++ {
		b := s[i]
		if !(b == '_' || '0' <= b && b <= '9' || isLetter(b)) {
			return false
		}
	}
	return true
}

// actionClose is the index of the "}}" that closes the action s starts
// with ("{{"), or -1: a "}}" inside a quoted string, a raw `string`, a
// 'c' rune or a /* comment */ doesn't close it.
func actionClose(s string) int {
	for i := 2; i < len(s); i++ {
		switch c := s[i]; {
		case c == '}' && strings.HasPrefix(s[i:], "}}"):
			return i
		case c == '"' || c == '\'':
			for i++; i < len(s) && s[i] != c && s[i] != '\n'; i++ {
				if s[i] == '\\' {
					i++
				}
			}
		case c == '`':
			if k := strings.IndexByte(s[i+1:], '`'); k >= 0 {
				i += k + 1
			} else {
				return -1
			}
		case c == '/' && strings.HasPrefix(s[i:], "/*"):
			if k := strings.Index(s[i+2:], "*/"); k >= 0 {
				i += k + 3
			} else {
				return -1
			}
		}
	}
	return -1
}

// maskActions blanks the actions of src, keeping its newlines, so a
// <Tag> in a {{/* comment */}} or a {{"string"}} is no tag.
func maskActions(src string) string {
	b := []byte(src)
	for i := 0; i < len(b); i++ {
		if b[i] == '{' && i+1 < len(b) && b[i+1] == '{' {
			k := actionClose(src[i:])
			if k < 0 {
				return string(b)
			}
			for j := i; j < i+k+2; j++ {
				if b[j] != '\n' {
					b[j] = ' '
				}
			}
			i += k + 1
		}
	}
	return string(b)
}

var rawTextElement = regexp.MustCompile(`(?is)<(script|style|textarea)\b[^>]*>.*?</(script|style|textarea)\s*>`)

// maskRawText blanks the insides of <script>, <style> and <textarea>,
// keeping newlines: "<Thing>" in a script's string is no tag.
func maskRawText(src string) string {
	return rawTextElement.ReplaceAllStringFunc(src, func(m string) string {
		open := strings.IndexByte(m, '>') + 1
		close := strings.LastIndex(m, "</")
		b := []byte(m)
		for j := open; j < close; j++ {
			if b[j] != '\n' {
				b[j] = ' '
			}
		}
		return string(b)
	})
}

// splitDefines takes a component template's top-level {{define}}s out
// of it: they are templates of their own. Both keep the file's lines.
func splitDefines(src string) (body, defs string) {
	if !hasDefine(src) {
		return src, ""
	}
	var b, d strings.Builder
	keepLines := func(w *strings.Builder, s string) {
		w.WriteString(strings.Repeat("\n", strings.Count(s, "\n")))
	}
	depth, start := 0, -1
	last := 0
	for i := 0; i < len(src); i++ {
		if !strings.HasPrefix(src[i:], "{{") {
			continue
		}
		k := actionClose(src[i:])
		if k < 0 {
			break
		}
		words := strings.Fields(strings.Trim(src[i+2:i+k], "- "))
		end := i + k + 2
		if len(words) > 0 {
			switch words[0] {
			case "define":
				if depth == 0 {
					start = i
					b.WriteString(src[last:i])
					keepLines(&d, src[last:i])
				}
				depth++
			case "if", "range", "for", "with", "block":
				depth++
			case "end":
				depth--
				if depth == 0 && start >= 0 {
					d.WriteString(src[start:end])
					keepLines(&b, src[start:end])
					start, last = -1, end
				}
			}
		}
		i = end - 1
	}
	b.WriteString(src[last:])
	return b.String(), d.String()
}
