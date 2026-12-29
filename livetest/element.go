package livetest

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	live "github.com/liveforge/laravel-go-liveview"
	"github.com/liveforge/laravel-go-liveview/internal/testhook"
)

// Element is an element of the page Find found. Its actions do what
// the browser does with the element's wiring, so a test that clicks a
// button proves the button calls the handler:
//
//	page.Find("#row-3 button.delete").Click().AssertDontSee("Row 3")
type Element struct {
	p   *Page // nil on a Render fragment
	t   testing.TB
	n   *node
	sel string
}

// Find is the first element sel matches: tags, #id, .class,
// [attr=value] and spaces between ancestors and descendants. It fails
// the test when none does.
func (p *Page) Find(sel string) *Element {
	p.t.Helper()
	n := p.query(sel)
	if len(n) == 0 {
		p.t.Fatalf("livetest: no element matches %q\n\npage:\n%s", sel, clip(p.HTML()))
	}
	return &Element{p: p, t: p.t, n: n[0], sel: sel}
}

// Count is how many elements sel matches.
func (p *Page) Count(sel string) int {
	p.t.Helper()
	return len(p.query(sel))
}

func (p *Page) query(sel string) []*node {
	p.t.Helper()
	s, err := parseSelector(sel)
	if err != nil {
		p.t.Fatal(err)
	}
	if p.around() {
		if p.layout.dom == nil {
			p.layout.dom = parseHTML(p.HTML())
		}
		return s.find(p.layout.dom)
	}
	if p.dom == nil {
		p.dom = parseHTML(p.HTML())
	}
	return s.find(p.dom)
}

// Text is the element's text, as the browser's textContent.
func (e *Element) Text() string { return e.n.textContent() }

// Attr is the element's attribute name, "" when it has none.
func (e *Element) Attr(name string) string { return e.n.get(name) }

func (e *Element) page() *Page {
	e.t.Helper()
	if e.p == nil {
		e.t.Fatalf("livetest: %q is in a Render fragment, which has no session; Visit a page to act on it", e.sel)
	}
	return e.p
}

// Component is the page acting on the live component the element is in,
// as an event from the element would: page.Find("#users").Component().
func (e *Element) Component() *Page {
	e.t.Helper()
	return e.page().inScope(e.n)
}

// Click clicks the element: the @click on it or on its nearest
// ancestor that has one runs, or, for a submit button, its form's
// @submit. It fails the test when nothing would happen.
func (e *Element) Click() *Page {
	e.t.Helper()
	p := e.page()
	if el := e.n.closest(func(n *node) bool { _, ok := n.attr("lv-click"); return ok }); el != nil {
		return p.fire(el, "click", nil)
	}
	if btn := e.n.closest(func(n *node) bool { return n.tag == "button" || n.tag == "input" }); btn != nil {
		if typ := btn.get("type"); typ == "" && btn.tag == "button" || typ == "submit" {
			if form := btn.closest(func(n *node) bool { return n.tag == "form" }); form != nil {
				if _, ok := form.attr("lv-submit"); ok {
					return p.fire(form, "submit", nil)
				}
			}
		}
	}
	p.t.Fatalf("livetest: clicking %q does nothing: neither it nor its parents have an @click, and it submits no form with @submit", e.sel)
	return p
}

// Submit submits the element's form (the element, or the form around
// it) with its fields as they are, and what Fill typed into them. It
// fails the test unless the form has an @submit.
func (e *Element) Submit() *Page {
	e.t.Helper()
	p := e.page()
	form := e.n.closest(func(n *node) bool { return n.tag == "form" })
	if form == nil {
		p.t.Fatalf("livetest: %q is not in a form", e.sel)
	}
	if _, ok := form.attr("lv-form"); ok {
		return p.postForm(form)
	}
	if _, ok := form.attr("lv-submit"); !ok {
		p.t.Fatalf("livetest: the form of %q has no @submit and doesn't post (method=\"post\" and an action)", e.sel)
	}
	return p.fire(form, "submit", nil)
}

// SubmitForm fills the form at sel with values, by its fields' names, and
// submits it, as Fill and Submit do one by one:
//
//	page.SubmitForm("#product", url.Values{"name": {"Mug"}, "price": {"5"}})
//
// A field it doesn't name keeps what the form shows. A name the form has no
// field for fails the test. A checkbox is ticked by any value but "".
func (p *Page) SubmitForm(sel string, values url.Values) *Page {
	p.t.Helper()
	e := p.Find(sel)
	form := e.n.closest(func(n *node) bool { return n.tag == "form" })
	if form == nil {
		p.t.Fatalf("livetest: %q is not in a form", sel)
	}
	if p.filled == nil {
		p.filled = map[*node]string{}
	}
	for name, vs := range values {
		var fields []*node
		var names []string
		form.walk(func(n *node) {
			if n.tag != "input" && n.tag != "textarea" && n.tag != "select" || n.get("name") == "" {
				return
			}
			names = append(names, n.get("name"))
			if n.get("name") == name {
				fields = append(fields, n)
			}
		})
		if len(fields) == 0 {
			p.t.Fatalf("livetest: the form %q has no field %q; it has %s", sel, name, strings.Join(names, ", "))
		}
		for i, n := range fields {
			v := ""
			if i < len(vs) {
				v = vs[i]
			}
			switch n.get("type") {
			case "checkbox", "radio":
				v = ""
				for _, want := range vs {
					if want != "" && (want == n.get("value") || len(fields) == 1) {
						v = "on"
					}
				}
			}
			p.filled[n] = v
		}
	}
	return e.Submit()
}

// formAnswer is what a form's route answered, from its receipt.
type formAnswer struct {
	Status   int            `json:"status"`
	Redirect string         `json:"redirect"`
	Flash    map[string]any `json:"flash"`
}

// postForm posts a live form to its action, as the client does: in the
// background, with the page's session and the form's key. The app's
// middleware signs the answer; a redirect (without lv-success) renders
// its page into the session, anything else goes to the page with the
// receipt, as the browser sends it.
func (p *Page) postForm(form *node) *Page {
	p.t.Helper()
	if p.doH == nil {
		p.t.Fatalf("livetest: submitting a form needs the response's headers, for its receipt: drive the page with DriveHeaders (livetest.New and laravel/livetest do)")
	}
	target := form.get("action")
	base, err := url.Parse(p.path)
	if err != nil {
		p.t.Fatalf("livetest: invalid page URL %q: %v", p.path, err)
	}
	dest, err := base.Parse(target)
	if err != nil {
		p.t.Fatalf("livetest: invalid action %q: %v", target, err)
	}
	target = dest.String()
	enc := url.Values(p.formValues(form)).Encode()
	r := httptest.NewRequest(http.MethodPost, target, strings.NewReader(enc))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if p.sid == "" {
		r.Header.Set("Accept", "text/html")
		r.Header.Set("Referer", "http://"+r.Host+p.path) // the app takes only its own address
		status, h, body := p.doH(r)
		answer := &formAnswer{Status: status}
		if status >= 300 && status < 400 {
			answer.Redirect = h.Get("Location")
			u, err := r.URL.Parse(answer.Redirect)
			if err != nil || answer.Redirect == "" {
				p.t.Fatalf("livetest: invalid redirect %q", answer.Redirect)
			}
			target = u.RequestURI()
			status, body = p.do(httptest.NewRequest(http.MethodGet, target, nil))
		}
		if status != http.StatusOK && status != http.StatusUnprocessableEntity {
			p.t.Fatalf("livetest: form answered %d: %s", status, clip(body))
		}
		next := loadPage(p.t, p.do, p.doH, target, body)
		next.Body = p.Body
		next.answer = answer
		*p.state = *next.state
		return p
	}
	r.Header.Set("Accept", "application/json")
	r.Header.Set("X-Requested-With", "XMLHttpRequest")
	r.Header.Set(live.FormHeader, form.get("lv-form"))
	r.Header.Set("X-Live-Session", p.sid)
	status, header, body := p.doH(r)
	receipt := header.Get(live.ReceiptHeader)
	if receipt == "" {
		p.t.Fatalf("livetest: POST %s answered %d without a receipt: is the app's handler behind Engine.Forms (livelaravel signs on its web routes)? %s", target, status, clip(body))
	}
	payload, _, _ := strings.Cut(receipt, ".")
	raw, _ := base64.RawURLEncoding.DecodeString(payload)
	var a formAnswer
	if err := json.Unmarshal(raw, &a); err != nil {
		p.t.Fatalf("livetest: the receipt of POST %s: %v", target, err)
	}
	p.answer = &a
	if _, then := form.attr("lv-success"); a.Status < 400 && a.Redirect != "" && !then {
		return p.followForm(a.Redirect, receipt)
	}
	return p.inScope(form).event(live.ActionEvent, map[string]any{"receipt": receipt, "body": body, "bag": form.get("name")})
}

// followForm renders the page a form's redirect names into the session,
// as the browser's navigate does, the receipt bringing its flash.
func (p *Page) followForm(to, receipt string) *Page {
	p.t.Helper()
	u, err := url.Parse(to)
	if err != nil {
		p.t.Fatalf("livetest: the form redirected to %q: %v", to, err)
	}
	r := httptest.NewRequest(http.MethodGet, u.RequestURI(), nil)
	r.Header.Set("Accept", "application/vnd.live+json, text/html")
	r.Header.Set("X-Live-Navigate", "1")
	r.Header.Set("X-Live-Session", p.sid)
	r.Header.Set(live.ReceiptHeader, receipt)
	held := ""
	if p.layout != nil && p.layout.key != "" {
		held = p.layout.key
		r.Header.Set("X-Live-Layout", held)
	}
	status, body := p.do(r)
	var nav struct {
		Patch  *msg            `json:"patch"`
		Layout string          `json:"layout"`
		Ops    json.RawMessage `json:"ops"`
		Text   string          `json:"text"`
	}
	if status != http.StatusOK || json.Unmarshal([]byte(body), &nav) != nil || nav.Patch == nil {
		p.t.Fatalf("livetest: following the form's redirect to %s: status %d, not a live page this session could show: %s", to, status, clip(body))
	}
	p.path = u.RequestURI()
	if nav.Text != "" || p.layout != nil {
		p.change(nav.Layout, held, nav.Text, nav.Ops)
	}
	p.apply([]msg{*nav.Patch})
	return p
}

// AssertFlash fails unless the route of the form submitted last flashed
// want under key (back()->with("status", want)).
func (p *Page) AssertFlash(key string, want any) *Page {
	p.t.Helper()
	if p.answer == nil {
		p.fail("want the flash %s = %v; no form was submitted", key, want)
		return p
	}
	if got := p.answer.Flash[key]; fmt.Sprint(got) != fmt.Sprint(want) {
		p.fail("want the flash %s = %v; got %v (all: %v)", key, want, got, p.answer.Flash)
	}
	return p
}

// Fill types value into an input, textarea or select: a bound field
// (bind:value) is written; an @input or @change on the element runs; a
// plain field keeps the value for the form's Submit.
func (e *Element) Fill(value string) *Page {
	e.t.Helper()
	return e.fill(value)
}

// Check ticks a checkbox (or picks a radio button) as Fill does.
func (e *Element) Check() *Page { e.t.Helper(); return e.fill(true) }

// Uncheck clears a checkbox.
func (e *Element) Uncheck() *Page { e.t.Helper(); return e.fill(false) }

func (e *Element) fill(value any) *Page {
	e.t.Helper()
	p := e.page()
	n := e.n
	if n.tag != "input" && n.tag != "textarea" && n.tag != "select" {
		p.t.Fatalf("livetest: %q is a <%s>, not a field to fill", e.sel, n.tag)
	}
	choice := n.get("type") == "checkbox" || n.get("type") == "radio"
	if _, isBool := value.(bool); isBool != choice {
		if choice {
			p.t.Fatalf("livetest: %q is a %s: use Check or Uncheck", e.sel, n.get("type"))
		}
		p.t.Fatalf("livetest: %q is not a checkbox or radio button: use Fill", e.sel)
	}
	if p.filled == nil {
		p.filled = map[*node]string{}
	}
	text, _ := value.(string)
	if on, ok := value.(bool); ok {
		text = map[bool]string{true: "on", false: ""}[on]
		if n.get("type") == "radio" && on {
			for other := range p.filled {
				if other.get("type") == "radio" && other.get("name") == n.get("name") {
					p.filled[other] = ""
				}
			}
		}
	}
	p.filled[n] = text
	if field, ok := n.attr("lv-bind"); ok {
		v := value
		if n.get("type") == "radio" {
			v = n.get("value")
		}
		return p.inScope(n).event("$set", map[string]any{"field": field, "value": v})
	}
	for _, ev := range []string{"input", "change"} {
		if _, ok := n.attr("lv-" + ev); ok {
			key := n.get("name")
			if key == "" {
				key = "value"
			}
			return p.fire(n, ev, map[string]any{key: value})
		}
	}
	return p
}

// inScope is the page acting on the live component around n.
func (p *Page) inScope(n *node) *Page {
	s := n.closest(func(x *node) bool { _, a := x.attr("lv-scope"); _, b := x.attr("data-lv-c"); return a || b })
	c := ""
	if p.around() {
		c = layoutAttr.FindStringSubmatch(p.layout.text)[1]
	}
	if s != nil {
		if v, ok := s.attr("lv-scope"); ok {
			c = v
		} else {
			c = s.get("data-lv-c")
		}
	}
	return &Page{state: p.state, c: c}
}

// fire sends el's lv-<typ> event as the browser builds it: positional
// arguments, else the element's lv-value-* and, for a form, its fields.
func (p *Page) fire(el *node, typ string, extra map[string]any) *Page {
	p.t.Helper()
	name := el.get("lv-" + typ)
	if strings.HasPrefix(name, "$s:") || strings.HasPrefix(name, "$h:") {
		p.t.Fatalf("livetest: the @%s here runs in the browser (the page script's %s), which a test can't run: set what it sets with page.SetRef, and call Go handlers with Call or Submit", typ, map[bool]string{true: "function " + strings.TrimPrefix(name, "$s:"), false: "inline handler"}[strings.HasPrefix(name, "$s:")])
	}
	args := map[string]any{}
	if pos, ok := el.attr("lv-" + typ + "-args"); ok {
		var list []any
		if err := jsonUnmarshal(pos, &list); err != nil {
			p.t.Fatalf("livetest: lv-%s-args %q: %v", typ, pos, err)
		}
		args["$args"] = list
	} else {
		for _, a := range el.attrs {
			if strings.HasPrefix(a[0], "lv-value-") {
				args[strings.TrimPrefix(a[0], "lv-value-")] = a[1]
			}
		}
		if typ == "submit" {
			for k, v := range formMap(p.formValues(el)) {
				args[k] = v
			}
		}
		for k, v := range extra {
			args[k] = v
		}
	}
	return p.inScope(el).event(name, args)
}

// formValues are a form's fields as the browser's FormData has them.
func (p *Page) formValues(form *node) map[string][]string {
	out := map[string][]string{}
	val := func(n *node, dflt string) string {
		if v, ok := p.filled[n]; ok {
			return v
		}
		return dflt
	}
	form.walk(func(n *node) {
		name := n.get("name")
		if name == "" {
			return
		}
		if _, off := n.attr("disabled"); off {
			return
		}
		switch n.tag {
		case "input":
			switch n.get("type") {
			case "file", "submit", "button", "reset", "image":
				return
			case "checkbox", "radio":
				_, checked := n.attr("checked")
				if v, ok := p.filled[n]; ok {
					checked = v != ""
				}
				if checked {
					v := n.get("value")
					if _, has := n.attr("value"); !has {
						v = "on"
					}
					out[name] = append(out[name], v)
				}
				return
			}
			out[name] = append(out[name], val(n, n.get("value")))
		case "textarea":
			out[name] = append(out[name], val(n, n.textContent()))
		case "select":
			if v, ok := p.filled[n]; ok {
				out[name] = append(out[name], v)
				return
			}
			var first, picked []string
			n.walk(func(o *node) {
				if o.tag != "option" {
					return
				}
				v, ok := o.attr("value")
				if !ok {
					v = strings.TrimSpace(o.textContent())
				}
				if first == nil {
					first = []string{v}
				}
				if _, sel := o.attr("selected"); sel {
					picked = append(picked, v)
				}
			})
			if picked == nil {
				picked = first
			}
			out[name] = append(out[name], picked...)
		}
	})
	return out
}

// Fragment is one component Render rendered.
type Fragment struct {
	t    testing.TB
	html string
	dom  *node
}

// Render renders comp, a pointer to one component with its fields set,
// with the app's engine, without a page or a session:
//
//	livetest.Render(t, lv, &Card{Title: "Pens"}).AssertSee("Pens")
func Render(t testing.TB, engine any, comp any) *Fragment {
	t.Helper()
	html, err := testhook.Render(engine, comp)
	if err != nil {
		t.Fatalf("livetest: Render: %v", err)
	}
	return &Fragment{t: t, html: html}
}

// HTML is what Render rendered.
func (f *Fragment) HTML() string { return f.html }

// AssertSee fails unless the fragment shows text.
func (f *Fragment) AssertSee(text string) *Fragment {
	f.t.Helper()
	if !strings.Contains(f.html, text) && !strings.Contains(f.html, htmlEscape(text)) {
		f.t.Errorf("livetest: the component doesn't show %q\n\n%s", text, clip(f.html))
	}
	return f
}

// AssertDontSee fails if the fragment shows text.
func (f *Fragment) AssertDontSee(text string) *Fragment {
	f.t.Helper()
	if strings.Contains(f.html, text) || strings.Contains(f.html, htmlEscape(text)) {
		f.t.Errorf("livetest: the component shows %q\n\n%s", text, clip(f.html))
	}
	return f
}

// Find is the first element of the fragment sel matches, to read.
func (f *Fragment) Find(sel string) *Element {
	f.t.Helper()
	s, err := parseSelector(sel)
	if err != nil {
		f.t.Fatal(err)
	}
	if f.dom == nil {
		f.dom = parseHTML(f.html)
	}
	n := s.find(f.dom)
	if len(n) == 0 {
		f.t.Fatalf("livetest: no element matches %q\n\n%s", sel, clip(f.html))
	}
	return &Element{t: f.t, n: n[0], sel: sel}
}
