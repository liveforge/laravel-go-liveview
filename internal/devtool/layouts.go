package devtool

import (
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/liveforge/laravel-go-liveview/internal/tmplcheck"
	"golang.org/x/net/html"
)

func documentPath(c *compInfo) string {
	return filepath.Join(filepath.Dir(c.File), strings.ReplaceAll(c.Tag, "-", "_")+".html")
}

// Discover document components by their co-located templates, even when
// the struct lives in a file with a different name.
func indexDocument(c *compInfo) {
	src, err := os.ReadFile(documentPath(c))
	if err != nil || !tmplcheck.Document(string(src)) {
		return
	}
	c.Document = true
	if !slices.Contains(c.Slots, "") {
		c.Slots = append(c.Slots, "")
	}
	if !slices.ContainsFunc(c.Props, func(p propInfo) bool { return p.Field == "Title" }) {
		c.Props = append(c.Props, propInfo{Name: "title", Field: "Title", Type: "string", Line: c.Line, Col: c.Col, Doc: "The document title."})
	}
}

func documentOwner(t *typeInfo) *typeInfo {
	copy := *t
	copy.Fields = maps.Clone(t.Fields)
	for name, typ := range map[string]string{"Title": "string", "Children": "live.Node"} {
		if copy.Fields[name] == nil {
			copy.Fields[name] = &fieldInfo{Name: name, Type: typ, Key: typ, File: t.File, Line: t.Line, Col: t.Col}
		}
	}
	return &copy
}

// Check only known imports. The editor and vet can run before the app
// builds, when other components might not be available yet.
func layoutDiagnostics(src string, comps map[string]*compInfo) []diag {
	names := map[string]string{}
	for _, im := range importsOf(src) {
		if c := comps[kebab(im.name)]; c != nil && c.Document {
			names[strings.ToLower(im.name)] = im.name
		}
	}
	if len(names) == 0 {
		return nil
	}
	z := html.NewTokenizer(strings.NewReader(src))
	off, first, layout := 0, -1, -1
	var name string
	done, script := false, false
	for {
		k := z.Next()
		at := off
		off += len(z.Raw())
		if k == html.ErrorToken {
			if done {
				return nil
			}
			break
		}
		if k == html.CommentToken {
			continue
		}
		tok := z.Token()
		if k == html.StartTagToken && tok.Data == "script" {
			script = true
			continue
		}
		if script {
			if k == html.EndTagToken {
				script = false
			}
			continue
		}
		if k == html.TextToken && strings.TrimSpace(tok.Data) == "" {
			continue
		}
		if first < 0 {
			first = at
		}
		if k == html.EndTagToken && names[tok.Data] == name && name != "" {
			done = true
			continue
		}
		if done && layout >= 0 {
			break
		}
		if k != html.StartTagToken && k != html.SelfClosingTagToken {
			continue
		}
		if n := names[tok.Data]; n != "" {
			name, layout = n, at
			if at != first || k == html.SelfClosingTagToken {
				break
			}
		}
	}
	if layout < 0 {
		return nil
	}
	return []diag{{layout + 1, layout + 1 + len(name), fmt.Sprintf("document layout <%s> must be the only page root", name)}}
}
