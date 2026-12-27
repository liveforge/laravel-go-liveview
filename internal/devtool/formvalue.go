package devtool

import (
	"fmt"
	"sort"
	"strings"
)

// A component with Rules or Authorize is its form. Its inputs show what
// they say, and v-model="Name" says a field: these check and complete it.

// ownForm is the form component whose template file is, nil for any other.
func ownForm(file string, comps map[string]*compInfo, types map[string]*typeInfo) *typeInfo {
	t := owner(file, comps, types)
	if t == nil || t.Methods["Rules"] == nil && t.Methods["Authorize"] == nil {
		return nil
	}
	return t
}

func plainFieldName(s string) string {
	return strings.ToLower(strings.NewReplacer("-", "", "_", "").Replace(strings.TrimSuffix(s, "[]")))
}

// inputFields are the fields a form's input may set.
func inputFields(t *typeInfo) []*fieldInfo {
	var out []*fieldInfo
	for _, f := range t.Fields {
		if !strings.HasPrefix(f.Type, "live.") && f.Type != "*web.Request" && f.Type != "*url.URL" {
			out = append(out, f)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// ownInputs are the inputs of file's own form: those between <form> and
// </form> of a @submit that names a handler.
func ownInputs(text string) []xtag {
	var out []xtag
	for _, form := range scanAllTags(text) {
		if form.name != "form" {
			continue
		}
		submits := false
		for _, a := range form.attrs {
			submits = submits || strings.HasPrefix(a.name, "@submit") || strings.HasPrefix(a.name, "lv:submit")
		}
		if !submits {
			continue
		}
		end := tagEnd(text, form)
		for _, t := range scanAllTags(text) {
			if t.nameAt > form.end && t.nameAt < end && t.name != "form" {
				out = append(out, t)
			}
		}
	}
	return out
}

// modelOf is a tag's v-model, whole.
func modelOf(t xtag) *xattr {
	for i, a := range t.attrs {
		if a.name == "v-model" && a.valAt >= 0 {
			return &t.attrs[i]
		}
	}
	return nil
}

// diagnoseModels are the v-models that name no field.
func diagnoseModels(file, text string, comps map[string]*compInfo, types map[string]*typeInfo) []diag {
	t := ownForm(file, comps, types)
	if t == nil {
		return nil
	}
	var out []diag
	for _, tag := range ownInputs(text) {
		a := modelOf(tag)
		if a == nil {
			continue
		}
		name := strings.TrimPrefix(strings.TrimSpace(text[a.valAt:a.valTo]), ".")
		var names []string
		known := false
		for _, f := range inputFields(t) {
			names = append(names, f.Name)
			known = known || f.Name == name
		}
		if known {
			continue
		}
		msg := fmt.Sprintf("v-model: %s has no field %s a form sets", t.Name, name)
		if dm := didYouMean(name, names); dm != "" {
			msg += fmt.Sprintf(" (did you mean %s?)", dm)
		}
		out = append(out, diag{a.valAt, a.valTo, msg})
	}
	return out
}

// blankInputs are the inputs of a form that opens on a record (one with an
// ID) that are for a field but don't show it: they'd open empty, and a
// save would clear it.
func blankInputs(file, text string, comps map[string]*compInfo, types map[string]*typeInfo) []diag {
	t := ownForm(file, comps, types)
	if t == nil || t.Fields["ID"] == nil {
		return nil
	}
	var out []diag
	for _, tag := range ownInputs(text) {
		name, typ, shows := "", "", false
		for _, a := range tag.attrs {
			val := ""
			if a.valAt >= 0 {
				val = text[a.valAt:a.valTo]
			}
			switch {
			case a.name == "name":
				name = val
			case a.name == "type":
				typ = val
			case a.name == "v-model" || a.name == "v-bind" || a.name == ":value" || a.name == "value" || a.name == ":checked" || a.name == "checked" || strings.HasPrefix(a.name, "bind:"):
				shows = true
			}
		}
		if typ == "radio" || typ == "checkbox" && tag.name == "input" || typ == "password" || typ == "file" || typ == "hidden" ||
			tag.name == "select" || tag.name == "button" || name == "" || shows {
			continue
		}
		if tag.name == "textarea" {
			if rest := text[tag.end:]; strings.TrimSpace(rest[:max(0, strings.Index(rest, "</textarea"))]) != "" {
				continue
			}
		}
		for _, f := range inputFields(t) {
			if plainFieldName(f.Name) == plainFieldName(name) {
				out = append(out, diag{tag.nameAt, tag.nameTo, fmt.Sprintf("the input %q doesn't show %s.%s, so an edit opens it empty and a save clears it; write v-model=%q in place of its name", name, t.Name, f.Name, f.Name)})
			}
		}
	}
	return out
}

// modelCompletion completes the field of a v-model.
func (s *lsp) modelCompletion(uri, text string, off int) ([]map[string]any, bool) {
	for _, tag := range ownInputs(text) {
		a := modelOf(tag)
		if a == nil || off < a.valAt || off > a.valTo {
			continue
		}
		items := []map[string]any{}
		if t := ownForm(uriPath(uri), s.components(), s.types); t != nil {
			r := rng{offsetPos(text, a.valAt), offsetPos(text, a.valTo)}
			for _, f := range inputFields(t) {
				items = append(items, map[string]any{
					"label": f.Name, "kind": 5, "detail": f.Type, "documentation": f.Doc, "filterText": f.Name,
					"textEdit": map[string]any{"range": r, "newText": f.Name},
				})
			}
		}
		return items, true
	}
	return nil, false
}

// modelItem completes v-model itself on an input of a component's form.
func (s *lsp) modelItem(uri, text string, tag xtag, set map[string]bool) []map[string]any {
	if set["v-model"] || set["value"] || set["checked"] || ownForm(uriPath(uri), s.components(), s.types) == nil {
		return nil
	}
	for _, t := range ownInputs(text) {
		if t.nameAt == tag.nameAt {
			return []map[string]any{{
				"label": "v-model", "kind": 14, "detail": "directive", "sortText": "3v-model",
				"documentation": "The form's field this input is for: gives it the field's name and shows its value, or what was typed when the last save failed.",
				"insertText":    `v-model="$1"`, "insertTextFormat": 2,
			}}
		}
	}
	return nil
}

// plainModelItem is modelItem in a plain <input>'s or <textarea>'s tag.
func (s *lsp) plainModelItem(uri, text string, off int) []map[string]any {
	for _, t := range ownInputs(text) {
		if t.name != "input" && t.name != "textarea" || off <= t.nameTo || off >= t.end {
			continue
		}
		set := map[string]bool{}
		for _, a := range t.attrs {
			if a.valAt >= 0 && off >= a.valAt && off <= a.valTo {
				return nil
			}
			if !(off >= a.nameAt && off <= a.nameTo) {
				set[a.prop()] = true
			}
		}
		return s.modelItem(uri, text, t, set)
	}
	return nil
}
