package live

import (
	"cmp"
	"fmt"
	"maps"
	"net/url"
	"slices"
	"strings"
)

type formRouteTable struct {
	paths    map[string][]string
	relative []handlerUse
}

// SetFormRoutes supplies the application's registered path patterns and
// methods after route registration. Empty method lists match any method.
// Check the initial templates now and subsequent development reloads at parse.
func (e *Engine) SetFormRoutes(routes map[string][]string) error {
	routes = maps.Clone(routes)
	for path, methods := range routes {
		routes[path] = slices.Clone(methods)
	}
	return e.indexFormRoutes(e.handlers, routes)
}

func (e *Engine) indexFormRoutes(handlers map[string][]handlerUse, routes map[string][]string) error {
	table := &formRouteTable{paths: routes}
	for _, file := range slices.Sorted(maps.Keys(handlers)) {
		for _, u := range handlers[file] {
			if u.action == "" {
				continue
			}
			if !strings.HasPrefix(u.action, "/") {
				table.relative = append(table.relative, u)
			} else if err := table.check(u, u.action); err != nil {
				return err
			}
		}
	}
	e.formRoutes.Store(table)
	return nil
}

func (t *formRouteTable) check(u handlerUse, path string) error {
	var choices []string
	for pattern, methods := range t.paths {
		if u.method != "" && len(methods) != 0 && !slices.Contains(methods, u.method) {
			continue
		}
		if matchesFormPath(pattern, path) {
			return nil
		}
		choices = append(choices, pattern)
	}
	slices.Sort(choices)
	return fmt.Errorf("live: %s:%d: no route matches <form action=%q> (%s)%s", u.file, u.line, path, cmp.Or(u.method, "dynamic method"), didYouMean(path, choices))
}

// A shared component can post to different routes on different pages.
// Check its relative actions only where the form actually rendered.
func (e *Engine) checkRelativeForms(base *url.URL, html string) error {
	t := e.formRoutes.Load()
	if t == nil {
		return nil
	}
	for _, u := range t.relative {
		if !strings.Contains(html, `lv-form="`+u.form+`"`) {
			continue
		}
		target := base.ResolveReference(&url.URL{Path: u.action})
		if err := t.check(u, target.Path); err != nil {
			return err
		}
	}
	return nil
}

// Laravel parameters occupy whole segments. A trailing optional parameter
// can be absent, and a wildcard consumes the rest of the path.
func matchesFormPath(pattern, path string) bool {
	if pattern == path {
		return true
	}
	parts := strings.Split(strings.Trim(pattern, "/"), "/")
	values := strings.Split(strings.Trim(path, "/"), "/")
	if path == "/" {
		values = nil
	}
	for i, part := range parts {
		if strings.HasPrefix(part, "{") && strings.HasSuffix(part, "}") {
			if strings.HasSuffix(part, "...}") {
				return true
			}
			if i >= len(values) {
				return strings.HasSuffix(part, "?}")
			}
			if values[i] == "" {
				return false
			}
		} else if i >= len(values) || part != values[i] {
			return false
		}
	}
	return len(parts) == len(values)
}

// A document-relative action depends on the page URL, which isn't known
// when a shared component is compiled.
func literalFormPath(raw string) string {
	if strings.Contains(raw, "{{") {
		return ""
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host != "" || u.IsAbs() {
		return ""
	}
	return u.Path
}
