package devtool

import (
	"fmt"
	"io"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/net/html"
)

// Form hints are advisory. Invalid document composition stops the build.
func vetTemplates(root string, out io.Writer) error {
	comps := index(root)
	types := typesIndex(root)
	tags := &lsp{root: root}
	return filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if path != root {
				n := d.Name()
				if strings.HasPrefix(n, ".") || n == "vendor" || n == "node_modules" || n == "dist" || n == "testdata" {
					return filepath.SkipDir
				}
				if _, err := os.Stat(filepath.Join(path, "go.mod")); err == nil {
					return filepath.SkipDir
				}
			}
			return nil
		}
		if !d.Type().IsRegular() || filepath.Ext(path) != ".html" {
			return nil
		}
		src, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		formHints(path, string(src), out)
		for _, d := range blankInputs(path, string(src), comps, types) {
			fmt.Fprintf(out, "%s:%d: live vet: %s\n", path, 1+strings.Count(string(src[:d.at]), "\n"), d.msg)
		}
		for _, d := range tags.diagnoseAsync(string(src)) {
			return fmt.Errorf("%s:%d: %s", path, 1+strings.Count(string(src[:d.at]), "\n"), d.msg)
		}
		for _, d := range layoutDiagnostics(string(src), comps) {
			return fmt.Errorf("%s:%d: %s", path, 1+strings.Count(string(src[:d.at]), "\n"), d.msg)
		}
		return nil
	})
}

func formHints(file, src string, out io.Writer) {
	z := html.NewTokenizer(strings.NewReader(src))
	line, requiredHint := 1, 0
	for {
		kind := z.Next()
		at := line
		line += strings.Count(string(z.Raw()), "\n")
		if kind == html.ErrorToken {
			return
		}
		if kind != html.StartTagToken && kind != html.SelfClosingTagToken && kind != html.EndTagToken {
			continue
		}
		tag := z.Token()
		if tag.Data == "form" {
			requiredHint = 0
			if kind == html.EndTagToken {
				continue
			}
			attrs := map[string]string{}
			skip := false
			for _, a := range tag.Attr {
				attrs[a.Key] = a.Val
				switch a.Key {
				case "target", "lv-native", "lv-submit", "@submit", "lv:submit":
					skip = true
				}
				if strings.HasPrefix(a.Key, "@submit.") || strings.HasPrefix(a.Key, "lv:submit.") {
					skip = true
				}
			}
			method, explicit := attrs["method"]
			_, bound := attrs[":method"]
			_, action := attrs["action"]
			_, dynamic := attrs[":action"]
			_, legacy := attrs["lv-action"]
			u, _ := url.Parse(strings.TrimSpace(attrs["action"]))
			if skip || u != nil && (u.IsAbs() || u.Host != "") {
				continue
			}
			switch strings.ToLower(strings.TrimSpace(method)) {
			case "post", "put", "patch", "delete":
			case "":
				if !bound && (explicit || !(action || dynamic || legacy)) {
					continue
				}
			default:
				continue
			}
			if !legacy {
				fmt.Fprintf(out, "%s:%d: live vet: this form now posts in the background; add lv-native for a full page load\n", file, at)
			}
			if _, ok := attrs["novalidate"]; !ok {
				requiredHint = at
			}
		} else if requiredHint != 0 && kind != html.EndTagToken {
			for _, a := range tag.Attr {
				if a.Key == "required" {
					fmt.Fprintf(out, "%s:%d: live vet: required fields use browser validation first; add novalidate to show the route's validation messages instead\n", file, requiredHint)
					requiredHint = 0
					break
				}
			}
		}
	}
}
