package tmplcheck

import "strings"

var globalAttrs = Set("id", "class", "style", "title", "role", "tabindex", "hidden",
	"lang", "dir", "slot", "draggable", "inert", "autofocus", "accesskey",
	"contenteditable", "spellcheck", "translate", "popover", "enterkeyhint", "inputmode")

// TagAttrs are the attributes each element takes besides the global ones.
var TagAttrs = map[string]map[string]bool{
	"button":   Set("type", "disabled", "name", "value", "form", "formaction", "formmethod", "popovertarget"),
	"a":        Set("href", "target", "rel", "download", "hreflang", "type", "referrerpolicy"),
	"input":    Set("type", "name", "value", "placeholder", "disabled", "readonly", "required", "checked", "min", "max", "step", "minlength", "maxlength", "pattern", "autocomplete", "multiple", "accept", "list", "size", "form"),
	"select":   Set("name", "disabled", "required", "multiple", "size", "autocomplete", "form"),
	"textarea": Set("name", "placeholder", "disabled", "readonly", "required", "rows", "cols", "minlength", "maxlength", "wrap", "autocomplete", "form"),
	"img":      Set("src", "alt", "width", "height", "loading", "decoding", "srcset", "sizes", "referrerpolicy"),
	"form":     Set("action", "method", "enctype", "target", "novalidate", "autocomplete", "name"),
	"label":    Set("for", "form"),
	"td":       Set("colspan", "rowspan", "headers"),
	"th":       Set("colspan", "rowspan", "headers", "scope", "abbr"),
	"li":       Set("value"),
	"ol":       Set("start", "reversed", "type"),
	"dialog":   Set("open"),
	"details":  Set("open", "name"),
	"iframe":   Set("src", "srcdoc", "name", "width", "height", "allow", "loading", "sandbox", "referrerpolicy"),
	"video":    Set("src", "poster", "controls", "autoplay", "loop", "muted", "playsinline", "preload", "width", "height"),
	"audio":    Set("src", "controls", "autoplay", "loop", "muted", "preload"),
}

// Set is names as a set.
func Set(names ...string) map[string]bool {
	m := make(map[string]bool, len(names))
	for _, n := range names {
		m[n] = true
	}
	return m
}

// ExtraAllowed reports whether key may fall through to a component whose
// root element is rootTag without the component declaring live.Attrs.
func ExtraAllowed(key, rootTag string) bool {
	if globalAttrs[key] {
		return true
	}
	for _, p := range []string{"aria-", "data-", "lv-"} {
		if strings.HasPrefix(key, p) {
			return true
		}
	}
	return TagAttrs[rootTag][key]
}
