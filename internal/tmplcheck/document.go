package tmplcheck

import (
	"strings"

	"golang.org/x/net/html"
)

// Document recognizes an HTML document by its doctype or first element,
// ignoring comments and setup scripts. A fragment containing html text or
// a nested html element is not a document.
func Document(src string) bool {
	z := html.NewTokenizer(strings.NewReader(src))
	setup := false
	for {
		switch z.Next() {
		case html.DoctypeToken:
			return true
		case html.ErrorToken, html.SelfClosingTagToken:
			return false
		case html.TextToken:
			if !setup && strings.TrimSpace(string(z.Text())) != "" {
				return false
			}
		case html.EndTagToken:
			if !setup {
				return false
			}
			setup = false
		case html.StartTagToken:
			t := z.Token()
			if t.Data == "script" {
				for _, a := range t.Attr {
					if a.Key == "setup" {
						setup = true
					}
				}
				if setup {
					continue
				}
			}
			return t.Data == "html"
		}
	}
}
