package live

import (
	"strings"

	"golang.org/x/net/html"
)

// An error belongs to one failed attempt. A close notification delayed
// behind a second submit must never dismiss the second result.
const dismissErrorsEvent = "$dismissErrors"

type formFailure struct {
	fields    FormErrors
	id        string
	routeForm string // template key from a verified receipt
	mounted   map[formIdentity]bool
	target    any            // whose form it is
	input     map[string]any // what it sent, for old and v-model
}

type formIdentity struct {
	id, name, action, key, component string
}

func (id formIdentity) within(path string) bool {
	if path == "" {
		return !inLayout(id.component) // the page isn't drawn with its layout
	}
	return id.component == path || strings.HasPrefix(id.component, path+"/")
}

func (s *Session) activeFailures() []string {
	var ids []string
	for _, f := range s.errs {
		ids = append(ids, f.id)
	}
	return ids
}

func (s *Session) dismissErrors(id string) {
	for bag, f := range s.errs {
		if id != "" && f.id == id {
			delete(s.errs, bag)
			return
		}
	}
}

// An update to a sibling cannot unmount the failing form. Only inspect
// a render of its own component or one of its ancestors.
func (f *formFailure) within(path string) bool {
	if f.mounted == nil || path == "" && len(f.mounted) == 0 {
		return true
	}
	for id := range f.mounted {
		if id.within(path) {
			return true
		}
	}
	return false
}

func (s *Session) checkFormsIn(path string) bool {
	for _, f := range s.errs {
		if f.within(path) {
			return true
		}
	}
	return false
}

// reconcileForms runs on a complete render of the affected subtree.
// Remember only form identities, never values or submitted data. Unmatched
// bags (e.g. an island's live.call) remain under application control.
func (s *Session) reconcileForms(path, out string) bool {
	if len(s.errs) == 0 {
		return false
	}
	z := html.NewTokenizer(strings.NewReader(stripMarkers(out)))
	type parent struct {
		tag, component string
		hidden         bool
	}
	var stack []parent
	seen := map[string]map[formIdentity]bool{}
	for {
		kind := z.Next()
		if kind == html.ErrorToken {
			break
		}
		if kind == html.EndTagToken {
			tag, _ := z.TagName()
			for i := len(stack) - 1; i >= 0; i-- {
				if stack[i].tag == string(tag) {
					stack = stack[:i]
					break
				}
			}
			continue
		}
		if kind != html.StartTagToken && kind != html.SelfClosingTagToken {
			continue
		}
		tag, more := z.TagName()
		p := parent{tag: string(tag)}
		if inLayout(path) {
			p.component = path
		}
		if n := len(stack); n > 0 {
			p.hidden, p.component = stack[n-1].hidden, stack[n-1].component
		}
		var form formIdentity
		var handler, route string
		posted := false // its action is generated, new after each post
		for more {
			var k, v []byte
			k, v, more = z.TagAttr()
			switch string(k) {
			case "hidden":
				p.hidden = true
			case "data-lv-c":
				p.component = s.byCID[string(v)]
			case "lv-submit":
				handler = string(v)
			case "data-lv-http":
				posted = true
			case "lv-form":
				route = string(v)
			case "id":
				form.id = string(v)
			case "name":
				form.name = string(v)
			case "action":
				form.action = string(v)
			case "key", "data-lv-key":
				form.key = string(v)
			}
		}
		if kind == html.StartTagToken && !voidElements[p.tag] {
			stack = append(stack, p)
		}
		if p.tag != "form" {
			continue
		}
		form.component = p.component
		if posted {
			form.action = ""
		}
		for bag, f := range s.errs {
			if f.routeForm != "" && route != f.routeForm || f.routeForm == "" && handler != bag {
				continue
			}
			if seen[bag] == nil {
				seen[bag] = map[formIdentity]bool{}
			}
			if !p.hidden {
				seen[bag][form] = true
			}
		}
	}
	changed := false
	for bag, f := range s.errs {
		if !f.within(path) {
			continue
		}
		now := seen[bag]
		if f.mounted == nil {
			f.mounted = now
			if now == nil {
				continue
			}
		}
		kept := false
		for id := range f.mounted {
			if now[id] || !id.within(path) {
				kept = true
				break
			}
		}
		if !kept {
			delete(s.errs, bag)
			changed = true
		}
	}
	return changed
}
