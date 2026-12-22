package live

import (
	"encoding/base64"
	"fmt"
	"html/template"
	"regexp"
	"sort"
	"strings"
)

// liveForms readies the forms of a template that post (method post,
// put, patch or delete, or an action with no method): each stays a
// valid HTML form, and the live ones are posted in the background.
//
//	<form action="/orders/5" method="put">
//
// becomes
//
//	<form action="/orders/5" method="post" lv-form lv-csrf><input type="hidden" name="_method" value="PUT">
//
// A browser reads method="put" as GET, so the form posts and Laravel
// reads _method; :method="…" does the same with the value it renders.
// lv-csrf asks the compiler for the CSRF token field, which a form of
// another site never gets, nor one that has a _token field already.
// lv-form marks the form the client posts in the background; a form
// with target, lv-native or another site's action is the browser's to
// post. A form with an @submit is the page's handler's, left alone.
func liveForms(file, src string) (string, error) {
	if !strings.Contains(src, "<form") && !strings.Contains(src, "<FORM") {
		return src, nil
	}
	var out strings.Builder
	for i := 0; i < len(src); {
		switch {
		case strings.HasPrefix(src[i:], "{{"):
			k := actionClose(src[i:])
			if k < 0 {
				out.WriteString(src[i:])
				return out.String(), nil
			}
			out.WriteString(src[i : i+k+2])
			i += k + 2
		case strings.HasPrefix(src[i:], "<!--"):
			k := strings.Index(src[i:], "-->")
			if k < 0 {
				out.WriteString(src[i:])
				return out.String(), nil
			}
			out.WriteString(src[i : i+k+3])
			i += k + 3
		case src[i] == '<' && i+1 < len(src) && isLetter(src[i+1]):
			tag, err := readTag(src, i)
			if err != nil {
				out.WriteByte(src[i])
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
			if lower != "form" {
				out.WriteString(src[i:tag.end])
				i = tag.end
				continue
			}
			s, err := liveForm(file, src, i, tag)
			if err != nil {
				return "", err
			}
			out.WriteString(s)
			i = tag.end
		default:
			out.WriteByte(src[i])
			i++
		}
	}
	return out.String(), nil
}

var (
	reMethodField = regexp.MustCompile(`name\s*=\s*["']?_method\b|\bmethodField\b`)
	reTokenField  = regexp.MustCompile(`name\s*=\s*["']?_token\b|\bcsrfField\b`)
	reOtherSite   = regexp.MustCompile(`^\s*(?:[a-zA-Z][a-zA-Z0-9+.-]*:|//)`)
)

// liveForm rewrites one <form> start tag, src[at:tag.end].
func liveForm(file, src string, at int, tag *tagToken) (string, error) {
	raw := src[at:tag.end]
	get := func(name string) (tagAttr, bool) {
		for _, a := range tag.attrs {
			if a.name == name {
				return a, true
			}
		}
		return tagAttr{}, false
	}
	for _, a := range tag.attrs {
		if a.name == "lv:submit" || strings.HasPrefix(a.name, "lv:submit.") || a.name == "@submit" || strings.HasPrefix(a.name, "@submit.") || a.name == "lv-submit" || a.name == "lv-form" || a.name == "lv-csrf" {
			return raw, nil // the page's handler's, or done already
		}
	}
	ln := line(src, at)
	method, hasMethod := get("method")
	bound, hasBound := get(":method")
	action, hasAction := get("action")
	_, hasBoundAction := get(":action")
	_, hasLvAction := get("lv-action")
	m := strings.ToLower(strings.TrimSpace(method.value))
	if hasMethod && strings.Contains(method.value, "{{") {
		return "", fmt.Errorf("%s:%d: <form method=%q>: for a method worked out at render, write :method=\"…\"", file, ln, method.value)
	}
	if hasMethod && hasBound {
		return "", fmt.Errorf("%s:%d: <form> has method and :method: keep one", file, ln)
	}
	switch m {
	case "", "get", "post", "put", "patch", "delete", "dialog":
	default:
		return "", fmt.Errorf("%s:%d: <form method=%q>: a form's method is get, post, put, patch or delete%s", file, ln, method.value, didYouMean(m, []string{"get", "post", "put", "patch", "delete"}))
	}
	posts := m == "post" || m == "put" || m == "patch" || m == "delete" || hasBound ||
		!hasMethod && (hasAction || hasBoundAction || hasLvAction)
	if !posts {
		for _, h := range []string{"lv-success", "lv-error"} {
			if _, ok := get(h); ok {
				return "", fmt.Errorf("%s:%d: %s goes on a form that posts (method=\"post\", \"put\", \"patch\" or \"delete\")", file, ln, h)
			}
		}
		return raw, nil
	}
	end := len(src)
	if k := strings.Index(strings.ToLower(src[tag.end:]), "</form"); k >= 0 {
		end = tag.end + k
	}
	body := src[tag.end:end]
	spoofs := m == "put" || m == "patch" || m == "delete" || hasBound
	if spoofs && reMethodField.MatchString(body) {
		return "", fmt.Errorf("%s:%d: <form> has a method and a _method field, which could disagree: keep the method; it writes _method", file, ln)
	}
	otherSite := hasAction && !strings.Contains(action.value, "{{") && reOtherSite.MatchString(action.value)
	_, native := get("lv-native")
	_, targeted := get("target")
	live := !native && !targeted && !otherSite
	for _, h := range []string{"lv-success", "lv-error"} {
		if _, ok := get(h); ok && !live {
			return "", fmt.Errorf("%s:%d: %s needs a form liveview posts: not one with lv-native, target or another site's action", file, ln, h)
		}
	}

	// The tag again: method and :method replaced, the markers added
	// before its end.
	type cut struct{ at, to int }
	var cuts []cut
	if hasMethod {
		cuts = append(cuts, cut{method.at - at, method.to - at})
	}
	if hasBound {
		cuts = append(cuts, cut{bound.at - at, bound.to - at})
	}
	sort.Slice(cuts, func(i, j int) bool { return cuts[i].at > cuts[j].at })
	t := raw
	for _, c := range cuts {
		from := c.at
		for from > 0 && isSpace(t[from-1]) {
			from--
		}
		t = t[:from] + t[c.to:]
	}
	close := ">"
	if strings.HasSuffix(t, "/>") {
		close = " />"
		t = strings.TrimSuffix(t, "/>")
	} else {
		t = strings.TrimSuffix(t, ">")
	}
	t = strings.TrimRight(t, " \t")
	var add, after string
	if hasBound {
		e := "(" + strings.TrimSpace(bound.value) + ")"
		add += ` method="{{lvFormMethod ` + e + `}}"`
		after = `{{lvMethodField ` + e + `}}`
	} else {
		add += ` method="post"`
		if spoofs {
			after = `<input type="hidden" name="_method" value="` + strings.ToUpper(m) + `">`
		}
	}
	if live {
		add += " lv-form"
		// Carry the effective method through the HTML rewrite until
		// compileAttrs replaces this marker with the form key.
		if hasBound || reMethodField.MatchString(body) {
			add += `="dynamic"`
		} else if spoofs {
			add += `="` + m + `"`
		}
	}
	if !otherSite && !reTokenField.MatchString(body) {
		if hasBound {
			// Only when it renders as a post: a GET's token would end up
			// in the address.
			add += ` lv-csrf="` + base64.RawURLEncoding.EncodeToString([]byte(strings.TrimSpace(bound.value))) + `"`
		} else {
			add += " lv-csrf"
		}
	}
	return t + add + close + after, nil
}

// lvFormMethod is the method attribute of a form whose method is worked
// out at render: get stays, anything else posts (put, patch and delete
// with _method).
func lvFormMethod(v any) string {
	if strings.EqualFold(strings.TrimSpace(fmt.Sprint(v)), "get") {
		return "get"
	}
	return "post"
}

// lvMethodField is the _method field of such a form: for put, patch
// and delete.
func lvMethodField(v any) (template.HTML, error) {
	m := strings.ToUpper(strings.TrimSpace(fmt.Sprint(v)))
	switch m {
	case "", "GET", "POST":
		return "", nil
	case "PUT", "PATCH", "DELETE":
		return template.HTML(`<input type="hidden" name="_method" value="` + m + `">`), nil
	}
	return "", fmt.Errorf("live: a form's :method is get, post, put, patch or delete, not %q", v)
}

// formRoute is the route a form names, when it names one: its
// lv-action, else the one route its action calls (raw is its tag).
var reRouteCall = regexp.MustCompile(`\broute\s+"([^"]+)"`)

func formRoute(t *tagToken, raw string) string {
	for _, a := range t.attrs {
		if a.name == "lv-action" {
			return strings.TrimSpace(a.value)
		}
	}
	seen := map[string]bool{}
	for _, m := range reRouteCall.FindAllStringSubmatch(raw, -1) {
		seen[m[1]] = true
	}
	if len(seen) == 1 {
		for r := range seen {
			return r
		}
	}
	return ""
}
