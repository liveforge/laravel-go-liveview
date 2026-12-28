package main

import (
	"bytes"
	"fmt"
	"html/template"
	"regexp"
	"strings"
	"unicode"

	"github.com/alecthomas/chroma/v2"
	chromahtml "github.com/alecthomas/chroma/v2/formatters/html"
	"github.com/alecthomas/chroma/v2/lexers"
	"github.com/alecthomas/chroma/v2/styles"
	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/extension"
	"github.com/yuin/goldmark/renderer"
	"github.com/yuin/goldmark/renderer/html"
	"github.com/yuin/goldmark/text"
	"github.com/yuin/goldmark/util"
)

var markdown = goldmark.New(
	goldmark.WithExtensions(extension.GFM),
	goldmark.WithRendererOptions(
		html.WithUnsafe(), // the docs are the project's own, and use <br>
		renderer.WithNodeRenderers(util.Prioritized(blocks{}, 100)),
	),
)

// render writes the page's Markdown as HTML and returns its search entries.
func (p *page) render(links map[string]string) ([]searchItem, error) {
	src := []byte(p.md)
	doc := markdown.Parser().Parse(text.NewReader(src))
	found := []searchItem{{Page: p.Title, URL: p.Slug + ".html", Text: p.Summary + " "}}
	err := ast.Walk(doc, func(n ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering {
			return ast.WalkContinue, nil
		}
		last := &found[len(found)-1]
		switch n := n.(type) {
		case *ast.Heading:
			title := plain(n, src)
			id := slug(title)
			n.SetAttributeString("id", []byte(id))
			if n.Level == 2 {
				p.TOC = append(p.TOC, tocItem{id, title})
			}
			found = append(found, searchItem{Page: p.Title, Heading: title, URL: p.Slug + ".html#" + id})
			return ast.WalkSkipChildren, nil
		case *ast.Link:
			to := string(n.Destination)
			if strings.Contains(to, "://") {
				break
			}
			if to == "../README.md" {
				n.Destination = []byte("index.html")
				break
			}
			at, ok := links[strings.TrimPrefix(to, "#")]
			if !ok {
				return ast.WalkStop, fmt.Errorf("a link to %q, which no page has", to)
			}
			n.Destination = []byte(at)
		case *ast.Image:
			n.Destination = bytes.TrimPrefix(n.Destination, []byte("../site/assets/"))
		case *ast.Text:
			last.Text += string(n.Value(src))
			if n.SoftLineBreak() || n.HardLineBreak() {
				last.Text += " "
			}
		case *ast.FencedCodeBlock:
			last.Text += " " + strings.Join(strings.Fields(lines(n, src)), " ") + " "
		case *ast.Paragraph, *ast.ListItem, *ast.TextBlock:
			last.Text += " "
		}
		return ast.WalkContinue, nil
	})
	if err != nil {
		return nil, err
	}
	var b bytes.Buffer
	if err := markdown.Renderer().Render(&b, src, doc); err != nil {
		return nil, err
	}
	p.Body = template.HTML(b.String())
	return found, nil
}

// blocks draws headings with a link to themselves, code with colours, and
// tables in a box that scrolls.
type blocks struct{}

func (blocks) RegisterFuncs(r renderer.NodeRendererFuncRegisterer) {
	r.Register(ast.KindHeading, func(w util.BufWriter, _ []byte, n ast.Node, entering bool) (ast.WalkStatus, error) {
		h := n.(*ast.Heading)
		id, _ := h.AttributeString("id")
		if entering {
			fmt.Fprintf(w, `<h%d id="%s">`, h.Level, id)
		} else {
			fmt.Fprintf(w, ` <a class="anchor" href="#%s" aria-label="Link to this section">#</a></h%d>`+"\n", id, h.Level)
		}
		return ast.WalkContinue, nil
	})
	r.Register(ast.KindFencedCodeBlock, func(w util.BufWriter, src []byte, n ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering {
			return ast.WalkContinue, nil
		}
		code := n.(*ast.FencedCodeBlock)
		out, err := highlight(string(code.Language(src)), lines(code, src))
		if err != nil {
			return ast.WalkStop, err
		}
		_, err = w.WriteString(string(out))
		return ast.WalkSkipChildren, err
	})
}

var formatter = chromahtml.New(chromahtml.WithClasses(true), chromahtml.PreventSurroundingPre(true))

// fileLine is a first line that only names the file: it becomes the
// block's title.
var fileLine = regexp.MustCompile(`^(?://|<!--|/\*) (\S+\.(?:go|html|css))(?: -->| \*/)?\n`)

func highlight(lang, code string) (template.HTML, error) {
	file := ""
	if m := fileLine.FindStringSubmatch(code); m != nil {
		file, code = m[1], code[len(m[0]):]
	}
	name := map[string]string{"html": "go-html-template", "sh": "bash", "text": "plaintext"}[lang]
	if name == "" {
		name = lang
	}
	lexer := lexers.Get(name)
	if lexer == nil {
		lexer = lexers.Fallback
	}
	it, err := chroma.Coalesce(lexer).Tokenise(nil, strings.TrimSpace(code)+"\n")
	if err != nil {
		return "", err
	}
	var b bytes.Buffer
	fmt.Fprintf(&b, `<div class="code" data-lang="%s">`, template.HTMLEscapeString(lang))
	if file != "" {
		fmt.Fprintf(&b, `<div class="file">%s</div>`, template.HTMLEscapeString(file))
	}
	b.WriteString(`<pre tabindex="0"><code>`)
	if err := formatter.Format(&b, styles.Fallback, it); err != nil {
		return "", err
	}
	b.WriteString("</code></pre></div>\n")
	return template.HTML(b.String()), nil
}

func lines(n ast.Node, src []byte) string {
	var b strings.Builder
	for i := range n.Lines().Len() {
		at := n.Lines().At(i)
		b.Write(at.Value(src))
	}
	return b.String()
}

func plain(n ast.Node, src []byte) string {
	var b strings.Builder
	_ = ast.Walk(n, func(c ast.Node, entering bool) (ast.WalkStatus, error) {
		if t, ok := c.(*ast.Text); ok && entering {
			b.Write(t.Value(src))
		}
		return ast.WalkContinue, nil
	})
	return b.String()
}

// slug is the anchor GitHub gives a heading, so the docs' links work in
// both places.
func slug(title string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(title) {
		switch {
		case unicode.IsLetter(r), unicode.IsDigit(r), r == '-', r == '_':
			b.WriteRune(r)
		case r == ' ':
			b.WriteByte('-')
		}
	}
	return b.String()
}
