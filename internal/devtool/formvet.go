package devtool

import (
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"golang.org/x/net/html"
)

// finding is one thing live vet reports; with -json, a line of its own.
type finding struct {
	File     string `json:"file"`
	Line     int    `json:"line"`
	Column   int    `json:"column"`
	Severity string `json:"severity"` // "error" or "warning"
	Message  string `json:"message"`
}

// vetTemplates checks the module's templates as the editor does and as
// the engine does when they load. It reports every mistake, not the first,
// and returns an error when there is one; hints are advisory.
func vetTemplates(root string, asJSON bool, out io.Writer) error {
	s := &lsp{root: root, docs: map[string]string{}}
	defer s.hold()()
	wd, _ := os.Getwd()
	var found []finding
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if path != root {
				n := d.Name()
				if strings.HasPrefix(n, ".") || n == "vendor" || n == "node_modules" || n == "dist" || n == "testdata" || n == "storage" {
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
		b, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		src, shown := string(b), path
		if rel, err := filepath.Rel(wd, path); err == nil && !strings.HasPrefix(rel, "..") {
			shown = rel
		}
		var here []finding
		seen := map[string]bool{}
		add := func(line, col int, severity, msg string) {
			if key := fmt.Sprint(line, msg); !seen[key] {
				seen[key] = true
				here = append(here, finding{shown, line, col, severity, msg})
			}
		}
		errs, warns := s.check(pathURI(path), src)
		for severity, ds := range map[string][]diag{"error": errs, "warning": warns} {
			for _, d := range ds {
				at := offsetPos(src, d.at)
				add(at.Line+1, at.Character+1, severity, d.msg)
			}
		}
		formHints(src, func(line int, msg string) { add(line, 1, "warning", msg) })
		sort.SliceStable(here, func(i, j int) bool {
			a, b := here[i], here[j]
			return a.Line < b.Line || a.Line == b.Line && (a.Column < b.Column || a.Column == b.Column && a.Message < b.Message)
		})
		found = append(found, here...)
		return nil
	})
	if err != nil {
		return err
	}
	found = append(found, vetRules(root, wd)...)
	bad := 0
	enc := json.NewEncoder(out)
	enc.SetEscapeHTML(false)
	for _, f := range found {
		if f.Severity == "error" {
			bad++
		}
		switch {
		case asJSON:
			if err := enc.Encode(f); err != nil {
				return err
			}
		case f.Severity == "error":
			fmt.Fprintf(out, "%s:%d:%d: %s\n", f.File, f.Line, f.Column, f.Message)
		default:
			fmt.Fprintf(out, "%s:%d:%d: hint: %s\n", f.File, f.Line, f.Column, f.Message)
		}
	}
	if bad > 0 {
		return fmt.Errorf("vet: %d template mistake(s)", bad)
	}
	return nil
}

func formHints(src string, hint func(line int, msg string)) {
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
				hint(at, "this form now posts in the background; add lv-native for a full page load")
			}
			if _, ok := attrs["novalidate"]; !ok {
				requiredHint = at
			}
		} else if requiredHint != 0 && kind != html.EndTagToken {
			for _, a := range tag.Attr {
				if a.Key == "required" {
					hint(requiredHint, "required fields use browser validation first; add novalidate to show the route's validation messages instead")
					requiredHint = 0
					break
				}
			}
		}
	}
}
