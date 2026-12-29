package devtool

import (
	"fmt"
	"slices"
	"sort"
	"strconv"
	"strings"
)

// async on a live component's tag mounts it in the background: these
// complete, check and explain it, and the Loading its template reads.

const asyncDoc = "Draws the component at once, from its props, and runs its Mount in the background. What the user types meanwhile stays, and an event such as Save waits until it has loaded. Its template can read `Loading`."

const delayDoc = "How many milliseconds to wait before what `:if=\"Loading\"` shows, such as a skeleton: a load that ends sooner shows none. Without it, the app's `Config.LoadingDelay`, 200. `delay=\"0\"` shows it at once."

// loadingMethod is every component's Loading.
var loadingMethod = &methodInfo{Name: "Loading", Signature: "func (c *Component) Loading() bool",
	Doc: "Whether the component's Mount runs in the background: its tag has async."}

// typeOfComp is the type of component c.
func (s *lsp) typeOfComp(c *compInfo) *typeInfo {
	if t := s.types[c.Name]; t != nil {
		return beside(t, c.File, s.types)
	}
	return nil
}

// loader is the method async runs of c: its Mount, else its Update; known
// is false when it may have one the index doesn't see.
func (s *lsp) loader(c *compInfo) (m *methodInfo, known bool) {
	t := s.typeOfComp(c)
	if t == nil {
		return nil, false
	}
	known = true
	for _, name := range []string{"Mount", "Update"} {
		if _, m, _ = member(t, name, s.types); m != nil {
			return m, true
		}
	}
	for _, e := range embeds(t) {
		if named(e, s.types) == nil && strings.Contains(e, ".") && e != "live.Component" && e != "live.LiveComponent" && !strings.HasPrefix(e, "github.com/liveforge/laravel-go-liveview.") {
			known = false
		}
	}
	return nil, known
}

// asyncBlocked is why async can't be on c's tag, as the build says it; "" when
// it can.
func (s *lsp) asyncBlocked(c *compInfo) string {
	m, known := s.loader(c)
	switch {
	case !known:
		return ""
	case m == nil:
		return "has no Mount to run in the background"
	case !c.Live:
		return "isn't a live component"
	}
	for _, f := range sortedFields(s.typeOfComp(c)) {
		if strings.HasPrefix(f.Type, "live.Async[") || strings.HasPrefix(f.Type, "live.Stream[") || f.Type == "live.Upload" {
			return "has the field " + f.Name + ", which a copy of it can't share"
		}
	}
	return ""
}

// asyncAttr is a tag's async that isn't a prop of its component's.
func asyncAttr(t xtag, c *compInfo) *xattr {
	for _, p := range c.Props {
		if p.Name == "async" {
			return nil
		}
	}
	for i, a := range t.attrs {
		if a.prop() == "async" {
			return &t.attrs[i]
		}
	}
	return nil
}

// delayAttr is the delay of a tag's async.
func delayAttr(t xtag, c *compInfo) *xattr {
	if asyncAttr(t, c) == nil {
		return nil
	}
	for _, p := range c.Props {
		if p.Name == "delay" {
			return nil
		}
	}
	for i, a := range t.attrs {
		if a.prop() == "delay" {
			return &t.attrs[i]
		}
	}
	return nil
}

// delayAt is the delay at off.
func (s *lsp) delayAt(text string, off int) (doc string, at, to int) {
	comps := s.componentsFor(text)
	for _, t := range scanTags(text) {
		if c := comps[t.component()]; c != nil && off >= t.start && off <= t.end {
			if a := delayAttr(t, c); a != nil && off >= a.nameAt && off <= a.nameTo {
				return delayDoc, a.nameAt, a.nameTo
			}
		}
	}
	return "", 0, 0
}

func (s *lsp) diagnoseAsync(text string) []diag {
	var out []diag
	comps := s.componentsFor(text)
	for _, t := range scanTags(text) {
		c := comps[t.component()]
		if c == nil {
			continue
		}
		if a := delayAttr(t, c); a != nil && a.name == "delay" {
			v := ""
			if a.valAt >= 0 {
				v = text[a.valAt:a.valTo]
			}
			if n, err := strconv.Atoi(v); !strings.Contains(v, "{{") && (err != nil || n < 0) {
				out = append(out, diag{a.nameAt, a.nameTo, fmt.Sprintf("<%s delay=%q>: it is a number of milliseconds, such as delay=\"500\"", t.name, v)})
			}
		}
		if a := asyncAttr(t, c); a != nil {
			if why := s.asyncBlocked(c); why != "" {
				out = append(out, diag{a.nameAt, a.nameTo, fmt.Sprintf("<%s async>: %s %s", t.name, c.Name, why)})
			}
		}
	}
	return out
}

// asyncItem completes async in the tag of a component that loads.
func (s *lsp) asyncItem(c *compInfo, set map[string]bool) []map[string]any {
	if set["async"] && !set["delay"] {
		if _, m, _ := member(s.typeOfComp(c), "Mount", s.types); m != nil && !slices.ContainsFunc(c.Props, func(p propInfo) bool { return p.Name == "async" || p.Name == "delay" }) {
			return []map[string]any{{"label": "delay", "kind": 14, "detail": "directive", "documentation": delayDoc, "insertText": `delay="$0"`, "insertTextFormat": 2, "sortText": "3delay"}}
		}
	}
	if m, _ := s.loader(c); set["async"] || m == nil || s.asyncBlocked(c) != "" {
		return nil
	}
	return []map[string]any{{"label": "async", "kind": 14, "detail": "directive", "documentation": asyncDoc, "insertText": "async", "sortText": "3async"}}
}

// asyncAt is the async at off, with the method it runs.
func (s *lsp) asyncAt(text string, off int) (m *methodInfo, at, to int) {
	comps := s.componentsFor(text)
	for _, t := range scanTags(text) {
		c := comps[t.component()]
		if c == nil || off < t.start || off > t.end {
			continue
		}
		if a := asyncAttr(t, c); a != nil && off >= a.nameAt && off <= a.nameTo {
			m, _ = s.loader(c)
			return m, a.nameAt, a.nameTo
		}
	}
	return nil, 0, 0
}

// loadingItem completes Loading in the template of a component that loads.
func (s *lsp) loadingItem(uri string, r rng, sort string) []map[string]any {
	c := s.fileComponent(uri)
	if c == nil {
		return nil
	}
	if f, own, _ := member(s.typeOfComp(c), "Loading", s.types); f != nil || own != nil || len(s.asyncItem(c, nil)) == 0 {
		return nil
	}
	m := loadingMethod
	return []map[string]any{{"label": m.Name, "kind": 2, "detail": m.Signature, "documentation": m.Doc, "sortText": sort + m.Name,
		"textEdit": map[string]any{"range": r, "newText": m.Name}}}
}

func sortedFields(t *typeInfo) []*fieldInfo {
	var out []*fieldInfo
	for _, f := range t.Fields {
		out = append(out, f)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}
