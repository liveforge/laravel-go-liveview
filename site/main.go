// Command site builds the documentation website from docs/, ui/README.md
// and the home page beside this file. From this folder:
//
//	go run .              # writes _site
//	go run . -serve :8090 # and serves it
package main

import (
	"bytes"
	"embed"
	"encoding/json"
	"flag"
	"fmt"
	"html/template"
	"io/fs"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
)

//go:embed layout.html home.html
var templates embed.FS

//go:embed assets
var assets embed.FS

type page struct {
	Slug, Title, Summary string
	from                 string   // a whole file, or
	sections             []string // headings of docs/reference.md, with what is under them

	Group  string
	Source string // the file to edit, from the repository's root
	Body   template.HTML
	TOC    []tocItem
	Prev   *page
	Next   *page
	md     string
}

type group struct {
	Title string
	Pages []*page
}

type tocItem struct{ ID, Text string }

type searchItem struct {
	Page    string `json:"p"`
	Heading string `json:"h,omitempty"`
	URL     string `json:"u"`
	Text    string `json:"t"`
}

type view struct {
	Page   *page
	Nav    []group
	Home   bool
	Lost   bool
	Search []searchItem
}

func main() {
	root := flag.String("root", "..", "the repository's root")
	out := flag.String("out", "_site", "the folder to write")
	serve := flag.String("serve", "", "an address to serve the site on once built")
	flag.Parse()
	if err := build(*root, *out); err != nil {
		log.Fatal(err)
	}
	if *serve != "" {
		log.Printf("serving %s on %s", *out, *serve)
		log.Fatal(http.ListenAndServe(*serve, http.FileServer(http.Dir(*out))))
	}
}

func build(root, out string) error {
	nav := contents()
	var pages []*page
	for _, g := range nav {
		for _, p := range g.Pages {
			p.Group, p.Source = g.Title, "docs/reference.md"
			if p.from != "" {
				p.Source = p.from
			}
			pages = append(pages, p)
		}
	}
	for i, p := range pages {
		if i > 0 {
			p.Prev = pages[i-1]
		}
		if i < len(pages)-1 {
			p.Next = pages[i+1]
		}
	}

	ref, err := os.ReadFile(filepath.Join(root, "docs/reference.md"))
	if err != nil {
		return err
	}
	links, err := split(string(ref), pages)
	if err != nil {
		return err
	}
	var search []searchItem
	for _, p := range pages {
		pageLinks := links
		if p.from != "" {
			b, err := os.ReadFile(filepath.Join(root, p.from))
			if err != nil {
				return err
			}
			p.md, pageLinks = whole(string(b), p.Slug, links)
			for _, o := range pages {
				if o.from != "" {
					pageLinks[filepath.Base(o.from)] = o.Slug + ".html"
					pageLinks["../"+o.from] = o.Slug + ".html"
				}
			}
		}
		items, err := p.render(pageLinks)
		if err != nil {
			return fmt.Errorf("%s: %w", p.Slug, err)
		}
		search = append(search, items...)
	}

	tmpl, err := template.New("").Funcs(template.FuncMap{"code": highlight}).ParseFS(templates, "*.html")
	if err != nil {
		return err
	}
	if err := os.RemoveAll(out); err != nil {
		return err
	}
	if err := os.MkdirAll(out, 0o755); err != nil {
		return err
	}
	write := func(name string, v view) error {
		v.Nav = nav
		var b bytes.Buffer
		if err := tmpl.ExecuteTemplate(&b, "layout.html", v); err != nil {
			return err
		}
		return os.WriteFile(filepath.Join(out, name), b.Bytes(), 0o644)
	}
	if err := write("index.html", view{Home: true, Page: &page{}}); err != nil {
		return err
	}
	if err := write("404.html", view{Lost: true, Page: &page{Title: "Page not found"}}); err != nil {
		return err
	}
	for _, p := range pages {
		if err := write(p.Slug+".html", view{Page: p}); err != nil {
			return err
		}
	}

	files, _ := fs.Sub(assets, "assets")
	if err := os.CopyFS(out, files); err != nil {
		return err
	}
	index, err := json.Marshal(search)
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(out, "search.json"), index, 0o644); err != nil {
		return err
	}
	log.Printf("%d pages, %d search entries in %s", len(pages)+2, len(search), out)
	return nil
}

// section is a heading of the reference and the text up to the next one.
type section struct {
	level       int
	title, body string
}

func sections(md string) []section {
	var out []section
	fenced := false
	for line := range strings.Lines(md) {
		if strings.HasPrefix(strings.TrimSpace(line), "```") {
			fenced = !fenced
		}
		level := 0
		for level < len(line) && line[level] == '#' {
			level++
		}
		if !fenced && (level == 2 || level == 3) && line[level] == ' ' {
			out = append(out, section{level: level, title: strings.TrimSpace(line[level:])})
			continue
		}
		if len(out) > 0 {
			out[len(out)-1].body += line
		}
	}
	return out
}

// split gives each page its sections of the reference, and returns where
// each heading's anchor went. A section no page takes is an error, so one
// added to the reference can't go missing from the site.
func split(ref string, pages []*page) (map[string]string, error) {
	all := sections(ref)
	owner := map[string]*page{}
	for _, p := range pages {
		for _, s := range p.sections {
			owner[s] = p
		}
	}
	links := map[string]string{}
	seen := map[string]bool{}
	var parent *page
	for _, s := range all {
		p := owner[s.title]
		if p == nil && s.level == 3 {
			p = parent
		}
		if p == nil {
			return nil, fmt.Errorf("docs/reference.md: no page has the section %q: add it to contents.go", s.title)
		}
		if s.level == 2 {
			parent = p
		}
		seen[s.title] = true
		id := slug(s.title)
		if p.sections[0] == s.title {
			links[id] = p.Slug + ".html"
			p.md = s.body + p.md
			continue
		}
		links[id] = p.Slug + ".html#" + id
		p.md += "\n## " + s.title + "\n" + s.body
	}
	for _, p := range pages {
		for _, s := range p.sections {
			if !seen[s] {
				return nil, fmt.Errorf("contents.go: docs/reference.md has no section %q", s)
			}
		}
	}
	return links, nil
}

// whole is a file that is a page by itself: its title is dropped, since
// the layout writes it, and its own anchors come before the reference's.
func whole(md, name string, links map[string]string) (string, map[string]string) {
	own := map[string]string{}
	for k, v := range links {
		own["reference.md#"+k] = v
	}
	for _, s := range sections(md) {
		own[slug(s.title)] = name + ".html#" + slug(s.title)
	}
	if strings.HasPrefix(md, "# ") {
		_, md, _ = strings.Cut(md, "\n")
	}
	return md, own
}
