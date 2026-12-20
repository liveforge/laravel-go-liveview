package live

import "strings"

// dropComments takes the HTML comments out of a template before it
// compiles, as Vue's compiler does: markup commented out is inert, so a
// component tag, a :prop, an @event or a {{ }} inside <!-- --> is never
// compiled or evaluated, and nothing of it reaches the page. Each comment
// leaves its line breaks, so later lines keep their numbers.
//
// A comment's text in raw text (<script>, <style>, <textarea>, <title>)
// or in a {{ }} action is not a comment, and stays. Write {{/* … */}} for
// a note the template keeps to itself, or {{ "<!-- … -->" }} for a
// comment the page should get.
func dropComments(src string) string {
	if !strings.Contains(src, "<!--") {
		return src
	}
	var b strings.Builder
	b.Grow(len(src))
	from := 0
	for i := 0; i < len(src); {
		switch {
		case strings.HasPrefix(src[i:], "{{"):
			end := strings.Index(src[i+2:], "}}")
			if end < 0 {
				i = len(src)
				continue
			}
			i += 2 + end + 2
		case strings.HasPrefix(src[i:], "<!--"):
			end := strings.Index(src[i+4:], "-->")
			stop := len(src)
			if end >= 0 {
				stop = i + 4 + end + 3
			}
			b.WriteString(src[from:i])
			b.WriteString(strings.Repeat("\n", strings.Count(src[i:stop], "\n")))
			i, from = stop, stop
		case src[i] == '<':
			if tag := rawTextTag(src[i:]); tag != "" {
				end := strings.Index(strings.ToLower(src[i+1:]), "</"+tag)
				if end < 0 {
					i = len(src)
					continue
				}
				i += 1 + end + 2 + len(tag)
				continue
			}
			i++
		default:
			i++
		}
	}
	b.WriteString(src[from:])
	return b.String()
}

// rawTextTag is the name of the raw-text element whose start tag s
// begins with (script, style, textarea, title), "" for any other.
func rawTextTag(s string) string {
	for _, t := range []string{"script", "style", "textarea", "title"} {
		if len(s) > len(t)+1 && strings.EqualFold(s[1:1+len(t)], t) {
			switch s[1+len(t)] {
			case ' ', '>', '\t', '\n', '\r', '/':
				return t
			}
		}
	}
	return ""
}
