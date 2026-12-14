package livetest

import (
	"encoding/json"
	"fmt"
	"html"
	"regexp"
	"strings"
)

// node is an element or text of the page as the browser would hold it:
// enough DOM to find elements by selector and read their attributes.
type node struct {
	tag    string // "" for text
	attrs  [][2]string
	kids   []*node
	parent *node
	text   string
}

func (n *node) attr(name string) (string, bool) {
	for _, a := range n.attrs {
		if a[0] == name {
			return a[1], true
		}
	}
	return "", false
}

func (n *node) get(name string) string { v, _ := n.attr(name); return v }

// Text is the element's text, as textContent.
func (n *node) textContent() string {
	if n.tag == "" {
		return n.text
	}
	var b strings.Builder
	for _, k := range n.kids {
		b.WriteString(k.textContent())
	}
	return b.String()
}

func (n *node) walk(fn func(*node)) {
	for _, k := range n.kids {
		if k.tag != "" {
			fn(k)
			k.walk(fn)
		}
	}
}

func (n *node) closest(match func(*node) bool) *node {
	for c := n; c != nil && c.tag != "#root"; c = c.parent {
		if match(c) {
			return c
		}
	}
	return nil
}

var voidTags = map[string]bool{"area": true, "base": true, "br": true, "col": true, "embed": true, "hr": true, "img": true, "input": true, "link": true, "meta": true, "source": true, "track": true, "wbr": true}

// parseHTML reads markup the engine wrote: well formed, quoted
// attributes. It is not a browser's parser and doesn't try to be.
func parseHTML(src string) *node {
	root := &node{tag: "#root"}
	cur := root
	add := func(n *node) {
		n.parent = cur
		cur.kids = append(cur.kids, n)
	}
	for i := 0; i < len(src); {
		switch {
		case strings.HasPrefix(src[i:], "<!--"):
			end := strings.Index(src[i:], "-->")
			if end < 0 {
				return root
			}
			i += end + 3
		case strings.HasPrefix(src[i:], "</"):
			end := strings.IndexByte(src[i:], '>')
			if end < 0 {
				return root
			}
			name := strings.ToLower(strings.TrimSpace(src[i+2 : i+end]))
			for c := cur; c != root; c = c.parent {
				if c.tag == name {
					cur = c.parent
					break
				}
			}
			i += end + 1
		case src[i] == '<' && i+1 < len(src) && isLetter(src[i+1]):
			j := i + 1
			for j < len(src) && !strings.ContainsRune(" \t\n\r/>", rune(src[j])) {
				j++
			}
			n := &node{tag: strings.ToLower(src[i+1 : j])}
			// attributes
			for j < len(src) && src[j] != '>' {
				if src[j] == '/' || src[j] == ' ' || src[j] == '\t' || src[j] == '\n' || src[j] == '\r' {
					j++
					continue
				}
				k := j
				for k < len(src) && !strings.ContainsRune(" \t\n\r=/>", rune(src[k])) {
					k++
				}
				name := strings.ToLower(src[j:k])
				val := ""
				if k < len(src) && src[k] == '=' {
					k++
					if k < len(src) && (src[k] == '"' || src[k] == '\'') {
						q := src[k]
						e := strings.IndexByte(src[k+1:], q)
						if e < 0 {
							e = len(src) - k - 1
						}
						val = src[k+1 : k+1+e]
						k += e + 2
					} else {
						e := k
						for e < len(src) && !strings.ContainsRune(" \t\n\r>", rune(src[e])) {
							e++
						}
						val, k = src[k:e], e
					}
				}
				n.attrs = append(n.attrs, [2]string{name, html.UnescapeString(val)})
				j = k
			}
			add(n)
			i = j + 1
			if n.tag == "script" || n.tag == "style" || n.tag == "textarea" || n.tag == "title" {
				end := strings.Index(strings.ToLower(src[i:]), "</"+n.tag)
				if end < 0 {
					end = len(src) - i
				}
				text := src[i : i+end]
				if n.tag == "textarea" || n.tag == "title" {
					text = html.UnescapeString(text)
				}
				n.kids = []*node{{text: text, parent: n}}
				i += end
				if c := strings.IndexByte(src[i:], '>'); c >= 0 {
					i += c + 1
				}
				continue
			}
			if !voidTags[n.tag] && !strings.HasSuffix(strings.TrimSpace(src[:j]), "/") {
				cur = n
			}
		default:
			j := strings.IndexByte(src[i+1:], '<')
			if j < 0 {
				j = len(src)
			} else {
				j += i + 1
			}
			add(&node{text: html.UnescapeString(src[i:j])})
			i = j
		}
	}
	return root
}

func isLetter(c byte) bool { return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' }

// A selector is CSS's simple form: compound selectors (tag, #id,
// .class, [attr], [attr=value]) joined by spaces, each a descendant of
// the one before.
type selector [][]func(*node) bool

var selPart = regexp.MustCompile(`^(?:([a-zA-Z][\w-]*)|#([\w-]+)|\.([\w-]+)|\[([\w:-]+)(?:([~^$*]?=)"?([^"\]]*)"?)?\])`)

func parseSelector(s string) (selector, error) {
	var sel selector
	for _, word := range strings.Fields(s) {
		var parts []func(*node) bool
		for rest := word; rest != ""; {
			m := selPart.FindStringSubmatch(rest)
			if m == nil {
				return nil, fmt.Errorf("livetest: selector %q: can't read %q (tags, #id, .class, [attr=value] and spaces only)", s, rest)
			}
			rest = rest[len(m[0]):]
			switch {
			case m[1] != "":
				tag := strings.ToLower(m[1])
				parts = append(parts, func(n *node) bool { return n.tag == tag })
			case m[2] != "":
				id := m[2]
				parts = append(parts, func(n *node) bool { return n.get("id") == id })
			case m[3] != "":
				class := m[3]
				parts = append(parts, func(n *node) bool { return hasWord(n.get("class"), class) })
			default:
				name, op, want := m[4], m[5], m[6]
				parts = append(parts, func(n *node) bool {
					v, ok := n.attr(name)
					switch op {
					case "":
						return ok
					case "=":
						return ok && v == want
					case "~=":
						return hasWord(v, want)
					case "^=":
						return ok && strings.HasPrefix(v, want)
					case "$=":
						return ok && strings.HasSuffix(v, want)
					default:
						return ok && strings.Contains(v, want)
					}
				})
			}
		}
		sel = append(sel, parts)
	}
	if len(sel) == 0 {
		return nil, fmt.Errorf("livetest: empty selector")
	}
	return sel, nil
}

func hasWord(list, w string) bool {
	for _, x := range strings.Fields(list) {
		if x == w {
			return true
		}
	}
	return false
}

func matchAll(parts []func(*node) bool, n *node) bool {
	for _, p := range parts {
		if !p(n) {
			return false
		}
	}
	return true
}

func (sel selector) matches(n *node) bool {
	last := len(sel) - 1
	if !matchAll(sel[last], n) {
		return false
	}
	i := last - 1
	for a := n.parent; a != nil && i >= 0; a = a.parent {
		if a.tag != "#root" && matchAll(sel[i], a) {
			i--
		}
	}
	return i < 0
}

// find is every element under root sel matches, in document order.
func (sel selector) find(root *node) []*node {
	var out []*node
	root.walk(func(n *node) {
		if sel.matches(n) {
			out = append(out, n)
		}
	})
	return out
}

func jsonUnmarshal(s string, v any) error { return json.Unmarshal([]byte(s), v) }
