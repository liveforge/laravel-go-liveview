package live

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"sort"
	"strings"
)

// A component's <style scoped> styles its own template only, as Vue's
// does: each element its template writes gets a data-s-<hash> attribute,
// and each selector of the style matches only elements that have it.
// The rewritten styles of every component are served once, as
// Prefix/components.css, which {{.Script}} links.
//
//	<style scoped>
//	  .title { font-weight: 600 }   /* only this component's .title */
//	</style>

// scopeAttr is the attribute a component's elements carry.
func scopeAttr(tag string) string {
	sum := sha256.Sum256([]byte(tag))
	return "data-s-" + hex.EncodeToString(sum[:3])
}

// takeScopedStyle removes a component template's <style scoped> and
// returns the template, its elements marked, and the style, rewritten.
// A template without one comes back as it is.
func takeScopedStyle(file, tag, src string) (string, string, error) {
	var css strings.Builder
	var out strings.Builder
	last, found := 0, false
	for i := 0; i < len(src); i++ {
		switch {
		case strings.HasPrefix(src[i:], "{{"):
			if k := actionClose(src[i:]); k >= 0 {
				i += k + 1
			}
			continue
		case strings.HasPrefix(src[i:], "<!--"):
			if k := strings.Index(src[i:], "-->"); k >= 0 {
				i += k + 2
			}
			continue
		case !hasTagAt(src, i, "style"):
			continue
		}
		t, err := readTag(src, i)
		if err != nil {
			return "", "", fmt.Errorf("%s:%d: %v", file, line(src, i), err)
		}
		scoped := false
		for _, a := range t.attrs {
			if strings.EqualFold(a.name, "scoped") {
				scoped = true
			}
		}
		end := indexFold(src[t.end:], "</style")
		if end < 0 {
			return "", "", fmt.Errorf("%s:%d: <style> has no </style>", file, line(src, i))
		}
		closeEnd := t.end + end
		if k := strings.IndexByte(src[closeEnd:], '>'); k >= 0 {
			closeEnd += k + 1
		}
		if !scoped {
			i = closeEnd - 1
			continue
		}
		if tag == "" {
			return "", "", fmt.Errorf("%s:%d: <style scoped> styles a component's own elements; a page's style is the page's already", file, line(src, i))
		}
		body := src[t.end : t.end+end]
		if k := strings.Index(body, "{{"); k >= 0 {
			return "", "", fmt.Errorf("%s:%d: a scoped style is shared by every instance, so it can't hold template actions", file, line(src, t.end+k))
		}
		found = true
		css.WriteString(body)
		out.WriteString(src[last:i])
		out.WriteString(strings.Repeat("\n", strings.Count(src[i:closeEnd], "\n")))
		last = closeEnd
		i = closeEnd - 1
	}
	if !found {
		return src, "", nil
	}
	out.WriteString(src[last:])
	attr := scopeAttr(tag)
	return markElements(out.String(), attr), scopeCSS(css.String(), "["+attr+"]"), nil
}

// markElements adds attr to each HTML element src writes; components
// (x-*), slots, islands and the engine's own elements (lv-*) keep
// theirs, and <script> bodies are skipped.
func markElements(src, attr string) string {
	var out strings.Builder
	for i := 0; i < len(src); i++ {
		switch {
		case strings.HasPrefix(src[i:], "{{"):
			if k := actionClose(src[i:]); k >= 0 {
				out.WriteString(src[i : i+k+2])
				i += k + 1
				continue
			}
		case strings.HasPrefix(src[i:], "<!--"):
			if k := strings.Index(src[i:], "-->"); k >= 0 {
				out.WriteString(src[i : i+k+3])
				i += k + 2
				continue
			}
		case src[i] == '<' && i+1 < len(src) && src[i+1] >= 'a' && src[i+1] <= 'z':
			j := i + 1
			for j < len(src) && !strings.ContainsRune(" \t\n\r/>", rune(src[j])) {
				j++
			}
			name := src[i+1 : j]
			out.WriteString(src[i:j])
			if strings.HasPrefix(name, "x-") || strings.HasPrefix(name, "lv-") || strings.Contains(name, ":") || name == "slot" || name == "template" || name == "script" || name == "style" {
				if name == "script" || name == "style" {
					if k := indexFold(src[j:], "</"+name); k >= 0 {
						out.WriteString(src[j : j+k])
						i = j + k - 1
						continue
					}
				}
				i = j - 1
				continue
			}
			out.WriteString(" " + attr)
			i = j - 1
			continue
		}
		out.WriteByte(src[i])
	}
	return out.String()
}

// scopeCSS adds sel to the last part of each selector of css's rules,
// before its pseudo-classes, within @media, @supports, @container and
// @layer blocks too; @keyframes and @font-face stay as they are.
func scopeCSS(css, sel string) string {
	css = stripCSSComments(css)
	var out strings.Builder
	for i := 0; i < len(css); {
		j := strings.IndexAny(css[i:], "{;}")
		if j < 0 {
			out.WriteString(css[i:])
			break
		}
		j += i
		prelude := strings.TrimSpace(css[i:j])
		switch css[j] {
		case ';', '}':
			out.WriteString(css[i : j+1])
			i = j + 1
			continue
		}
		end := matchBrace(css, j)
		block := css[j+1 : end]
		switch {
		case strings.HasPrefix(prelude, "@media"), strings.HasPrefix(prelude, "@supports"), strings.HasPrefix(prelude, "@container"), strings.HasPrefix(prelude, "@layer"):
			out.WriteString(prelude + "{" + scopeCSS(block, sel) + "}")
		case strings.HasPrefix(prelude, "@"):
			out.WriteString(prelude + "{" + block + "}")
		default:
			parts := strings.Split(prelude, ",")
			for k, p := range parts {
				parts[k] = scopeSelector(strings.TrimSpace(p), sel)
			}
			out.WriteString(strings.Join(parts, ",") + "{" + block + "}")
		}
		i = end + 1
	}
	return out.String()
}

func scopeSelector(s, sel string) string {
	// The last compound starts after the last combinator outside
	// brackets and parentheses.
	start, depth := 0, 0
	for i, r := range s {
		switch r {
		case '[', '(':
			depth++
		case ']', ')':
			depth--
		case ' ', '>', '+', '~':
			if depth == 0 {
				start = i + 1
			}
		}
	}
	// Before its first pseudo-class or pseudo-element.
	at, depth := len(s), 0
	for i := start; i < len(s); i++ {
		switch s[i] {
		case '[', '(':
			depth++
		case ']', ')':
			depth--
		case ':':
			if depth == 0 {
				at = i
				i = len(s)
			}
		}
	}
	return s[:at] + sel + s[at:]
}

func matchBrace(s string, open int) int {
	depth := 0
	for i := open; i < len(s); i++ {
		switch s[i] {
		case '{':
			depth++
		case '}':
			depth--
			if depth == 0 {
				return i
			}
		}
	}
	return len(s) - 1
}

func stripCSSComments(s string) string {
	for {
		i := strings.Index(s, "/*")
		if i < 0 {
			return s
		}
		j := strings.Index(s[i+2:], "*/")
		if j < 0 {
			return s[:i]
		}
		s = s[:i] + s[i+2+j+2:]
	}
}

// joinStyles is the components.css of every scoped style, by tag.
func joinStyles(styles map[string]string) string {
	tags := make([]string, 0, len(styles))
	for t := range styles {
		tags = append(tags, t)
	}
	sort.Strings(tags)
	var b strings.Builder
	for _, t := range tags {
		b.WriteString("/* " + t + " */\n" + styles[t] + "\n")
	}
	return b.String()
}
