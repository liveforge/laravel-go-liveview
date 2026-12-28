package main

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

var (
	hrefs = regexp.MustCompile(`href="([^"]+)"`)
	ids   = regexp.MustCompile(`\bid="([^"]+)"`)
)

// Every link inside the site opens a page and an anchor that exist.
func TestLinks(t *testing.T) {
	out := t.TempDir()
	if err := build("..", out); err != nil {
		t.Fatal(err)
	}
	files, _ := filepath.Glob(filepath.Join(out, "*.html"))
	anchors := map[string]map[string]bool{}
	html := map[string]string{}
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		name := filepath.Base(f)
		html[name], anchors[name] = string(b), map[string]bool{"": true}
		for _, m := range ids.FindAllStringSubmatch(string(b), -1) {
			if anchors[name][m[1]] {
				t.Errorf("%s has two elements with the id %q", name, m[1])
			}
			anchors[name][m[1]] = true
		}
	}
	for name, body := range html {
		for _, m := range hrefs.FindAllStringSubmatch(body, -1) {
			to, id, _ := strings.Cut(m[1], "#")
			if strings.Contains(to, "://") || name == "404.html" {
				continue
			}
			if to == "" {
				to = name
			}
			if anchors[to] == nil {
				if _, err := os.Stat(filepath.Join(out, to)); err != nil {
					t.Errorf("%s links to %s, which isn't there", name, m[1])
				}
			} else if !anchors[to][id] {
				t.Errorf("%s links to %s, which has no such id", name, m[1])
			}
		}
	}
}
