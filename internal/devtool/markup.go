package devtool

import (
	"fmt"
	"strings"

	"github.com/liveforge/laravel-go-liveview/internal/tmplcheck"
)

// diagnoseAttrs reports attributes a component neither has as a prop nor
// passes on to its root element, by the engine's rule. A component whose
// root isn't known here (another component, or none) is left to the
// engine.
func (s *lsp) diagnoseAttrs(text string) []diag {
	var out []diag
	comps := s.componentsFor(text)
	for _, t := range scanTags(text) {
		c := comps[t.component()]
		if c == nil || strings.HasPrefix(t.name, "x-") || c.Document {
			continue
		}
		file := templateBeside(c)
		if file == "" || passesAttrs(c, s.types) {
			continue
		}
		root := rootElement(file)
		if root == "" {
			continue
		}
		props := map[string]bool{}
		var names []string
		for _, p := range c.Props {
			props[p.Name] = true
			names = append(names, p.Name)
		}
		for name, row := range c.Rows {
			props[name], props[kebab(row.Field)] = true, true // its rows, passed as a value
		}
		for _, name := range c.Slots {
			props[name] = true
		}
		for _, a := range t.attrs {
			key := a.prop()
			if confirmDocs[key] != "" && acts(t) {
				continue
			}
			if key == "delay" && delayAttr(t, c) != nil {
				continue // its async's
			}
			if props[key] || !maybeProp(key) || tmplcheck.ExtraAllowed(key, root) {
				continue
			}
			msg := fmt.Sprintf("%s has no prop %q and <%s> takes no such attribute", c.Name, key, root)
			if dm := didYouMean(key, names); dm != "" {
				msg += fmt.Sprintf(" (did you mean %s?)", dm)
			}
			out = append(out, diag{a.nameAt, a.nameTo, msg})
		}
	}
	return out
}

// maybeProp reports whether an attribute is only that: not an event, a
// directive, a binding or a slot's.
func maybeProp(name string) bool {
	switch name {
	case "if", "else", "else-if", "for", "key", "async", "attrs", "as":
		return false
	}
	return name != "" && !strings.ContainsAny(name, "@:#.{") && !strings.HasPrefix(name, "v-") && !strings.HasPrefix(name, "on")
}

// passesAttrs reports whether a component takes any attribute, in a
// live.Attrs field.
func passesAttrs(c *compInfo, types map[string]*typeInfo) bool {
	for _, p := range c.Props {
		if strings.HasSuffix(p.Type, "Attrs") {
			return true
		}
	}
	for _, t := range types {
		if t.Name != c.Name || t.File != c.File {
			continue
		}
		for _, f := range t.Fields {
			if strings.HasSuffix(f.Type, "Attrs") {
				return true
			}
		}
	}
	return false
}

// diagnoseUnclosed reports the tags the engine must find the end of, a
// component's and one with :if or :for, that have none.
func diagnoseUnclosed(text string) []diag {
	masked := []byte(text) // the same offsets, without what isn't markup
	for _, m := range notMarkup.FindAllStringIndex(text, -1) {
		for i := m[0]; i < m[1]; i++ {
			if masked[i] != '\n' {
				masked[i] = ' '
			}
		}
	}
	src := string(masked)
	tags := scanAllTags(src)
	var out []diag
	for i, t := range tags {
		if voidTags[strings.ToLower(t.name)] || closesItself(src, t) || !isComponentName(t.name) && !directed(t) {
			continue
		}
		depth, at := 1, t.end
		for _, u := range append(tags[i+1:len(tags):len(tags)], xtag{start: len(src)}) {
			depth -= strings.Count(src[min(at, u.start):u.start], "</"+t.name+">")
			if depth <= 0 {
				break
			}
			if u.name == t.name && !closesItself(src, u) {
				depth++
			}
			at = u.start
		}
		if depth > 0 {
			out = append(out, diag{t.nameAt, t.nameTo, fmt.Sprintf("<%s>: no </%s>", t.name, t.name)})
		}
	}
	return out
}

func closesItself(src string, t xtag) bool {
	return strings.HasSuffix(strings.TrimSuffix(src[t.start:t.end], ">"), "/")
}

func directed(t xtag) bool {
	for _, a := range t.attrs {
		switch a.name {
		case ":if", ":else-if", ":else", ":for":
			return true
		}
	}
	return false
}
