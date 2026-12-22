package devtool

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// A component whose template's root is another component passes the
// attributes it doesn't take on to that one, whose props take theirs. So
// the editor knows them on its tag too, as propInfos with a File.

// withPassed adds, to each component text uses, the props its root
// component takes. comps is copied before it changes.
func (s *lsp) withPassed(comps map[string]*compInfo, text string) map[string]*compInfo {
	out, copied := comps, false
	done := map[string]bool{}
	for _, t := range scanTags(text) {
		tag := t.component()
		c := comps[tag]
		if c == nil || done[tag] {
			continue
		}
		done[tag] = true
		passed := s.passedProps(c, map[string]bool{})
		if len(passed) == 0 {
			continue
		}
		if !copied {
			out, copied = make(map[string]*compInfo, len(comps)), true
			for k, v := range comps {
				out[k] = v
			}
		}
		cp := *c
		cp.Props = append(slices.Clone(c.Props), passed...)
		out[tag] = &cp
	}
	return out
}

// passedProps are the props of the component at the root of c's template,
// and of the ones at theirs, that c has none of the name of.
func (s *lsp) passedProps(c *compInfo, seen map[string]bool) []propInfo {
	file := templateBeside(c)
	if file == "" || seen[file] {
		return nil
	}
	seen[file] = true
	src, err := os.ReadFile(file)
	if err != nil {
		return nil
	}
	inner := s.importedComponents(string(src))[rootComponent(string(src))]
	if inner == nil {
		return nil
	}
	has := map[string]bool{}
	for _, p := range c.Props {
		has[p.Name] = true
	}
	var out []propInfo
	for _, p := range inner.Props {
		// A State is the template's to hold: the compiler refuses it.
		if has[p.Name] || strings.Contains(p.Type, "State[") {
			continue
		}
		p.Required = false
		if p.File == "" {
			p.File = inner.File
		}
		out = append(out, p)
		has[p.Name] = true
	}
	for _, p := range s.passedProps(inner, seen) {
		if !has[p.Name] {
			out = append(out, p)
		}
	}
	return out
}

// templateBeside is c's template: beside its Go file, or in components/.
func templateBeside(c *compInfo) string {
	if c.File == "" {
		return ""
	}
	dir := filepath.Dir(c.File)
	// A kit's component may be imported under another name than its own.
	for _, name := range []string{snake(c.Tag), strings.TrimSuffix(filepath.Base(c.File), ".go")} {
		for _, p := range []string{filepath.Join(dir, name+".html"), filepath.Join(dir, "components", name+".html")} {
			if _, err := os.Stat(p); err == nil {
				return p
			}
		}
	}
	return ""
}

var notMarkup = regexp.MustCompile(`(?is)<!--.*?-->|<script\b.*?</script\s*>|<style\b.*?</style\s*>|\{\{/\*.*?\*/\}\}`)

// rootComponent is the tag of the component at the root of a template:
// the one marked attrs, else its first element. "" when that is no
// component, or an element is marked.
func rootComponent(src string) string {
	src = strings.TrimSpace(notMarkup.ReplaceAllString(src, ""))
	for _, t := range scanAllTags(src) {
		if slices.ContainsFunc(t.attrs, func(a xattr) bool { return a.name == "attrs" }) {
			return componentTag(t)
		}
	}
	if tags := scanAllTags(src); len(tags) > 0 && tags[0].start == 0 {
		return componentTag(tags[0])
	}
	return ""
}

func componentTag(t xtag) string {
	if !isComponentName(t.name) {
		return ""
	}
	return t.component()
}
