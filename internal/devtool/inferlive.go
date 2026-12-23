package devtool

import (
	"fmt"
	"os"
	"strings"
)

// inferLive marks the components their templates make live, as the
// engine does when it loads them, with the reason.
func inferLive(root string, comps map[string]*compInfo, ts map[string]*typeInfo) {
	var files map[string]string
	for tag, c := range comps {
		t := ts[c.Name]
		if c.Live || t == nil {
			continue
		}
		if files == nil {
			files = templateFiles(root)
		}
		b, err := os.ReadFile(files[tag])
		if err != nil {
			continue
		}
		if c.Why = usesOwn(string(b), t); c.Why != "" {
			c.Live = true
		}
	}
}

func usesOwn(text string, t *typeInfo) string {
	own := func(name string) bool {
		m := t.Methods[name]
		return m != nil && m.Handler && !reserved[name]
	}
	for _, tag := range scanAllTags(text) {
		for _, a := range tag.attrs {
			if a.valAt < 0 {
				continue
			}
			if isHandlerAttr(a.name) {
				for _, c := range calls(text, a) {
					if name := text[c[0]:c[1]]; own(name) {
						return fmt.Sprintf("%s=%q", a.name, name)
					}
				}
			}
			if strings.HasPrefix(a.name, "bind:") || strings.HasPrefix(a.name, "v-model") {
				f := t.Fields[strings.TrimPrefix(strings.TrimSpace(text[a.valAt:a.valTo]), ".")]
				if f != nil && f.Client {
					return fmt.Sprintf("%s=%q", a.name, f.Name)
				}
			}
		}
	}
	for _, f := range t.Fields {
		if strings.HasPrefix(f.Type, "live.Async[") || strings.HasPrefix(f.Type, "live.Stream[") {
			return "its field " + f.Name
		}
	}
	if t.Methods["Update"] != nil {
		return "its Update"
	}
	return ""
}
