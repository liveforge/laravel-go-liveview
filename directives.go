package live

import (
	"fmt"
	"regexp"
	"strings"
)

// The :if, :else-if and :else directives, as Vue's v-if, v-else-if and
// v-else:
//
//	<p :if='Notice != ""' role="status">{{ Notice }}</p>
//	<p :else-if="Busy">Saving…</p>
//	<p :else>Ready.</p>
//	<template :if="Busy"><Spinner /> Saving…</template>
//
// A false :if leaves its tag out with everything inside it. :else-if and
// :else go on the next sibling tag (spaces and comments between are
// fine), and one tag of the chain is drawn. A <template> with one draws
// only its children. On a slot tag (<slot:title :if="…">) the slot is
// chosen as the component's call is made, in call; here, the other tags.

// directive is a tag's :if, :else-if or :else, or "" for none.
func directive(file, src string, t *tagToken, at int) (kind string, a tagAttr, err error) {
	for _, x := range t.attrs {
		switch x.name {
		case ":if", ":else-if", ":else":
		case "v-if", "v-else-if", "v-else":
			return "", a, fmt.Errorf("%s:%d: <%s %s>: write :%s", file, line(src, at), t.name, x.name, strings.TrimPrefix(x.name, "v-"))
		default:
			continue
		}
		if kind != "" {
			return "", a, fmt.Errorf("%s:%d: <%s>: %s and %s on one tag; give it one", file, line(src, at), t.name, a.name, x.name)
		}
		kind, a = strings.TrimPrefix(x.name, ":"), x
		v := strings.TrimSpace(x.value)
		switch {
		case kind == "else" && x.hasValue:
			return "", a, fmt.Errorf("%s:%d: <%s :else=%q>: :else takes no value; for a condition, write :else-if", file, line(src, at), t.name, x.value)
		case kind != "else" && v == "":
			return "", a, fmt.Errorf("%s:%d: <%s %s>: give it a condition, as %s=\"Open\"", file, line(src, at), t.name, x.name, x.name)
		case strings.Contains(v, "{{"):
			return "", a, fmt.Errorf("%s:%d: <%s %s=%q>: its value is an expression, without {{ }}", file, line(src, at), t.name, x.name, x.value)
		}
	}
	return kind, a, nil
}

func isSlotTag(name string) bool {
	return strings.HasPrefix(name, "slot:") || strings.HasPrefix(name, "x-slot:")
}

// ifDirectives rewrites the :if chains of src's tags into {{if}} actions.
// The values are template expressions by now (translateGo ran first).
// Line breaks are kept, so later errors still name the right line.
func ifDirectives(file, src string) (string, error) {
	if !strings.Contains(src, ":if") && !strings.Contains(src, ":else") && !strings.Contains(src, "v-if") && !strings.Contains(src, "v-else") {
		return src, nil
	}
	return ifsIn(file, src, src, 0)
}

// ifsIn rewrites part, which starts at offset in the file's text whole.
func ifsIn(file, whole, part string, offset int) (string, error) {
	var out strings.Builder
	src := part
	for i := 0; i < len(src); {
		switch {
		case strings.HasPrefix(src[i:], "{{"):
			k := actionClose(src[i:])
			if k < 0 {
				out.WriteString(src[i:])
				return out.String(), nil
			}
			out.WriteString(src[i : i+k+2])
			i += k + 2
		case strings.HasPrefix(src[i:], "<!--"):
			k := strings.Index(src[i:], "-->")
			if k < 0 {
				out.WriteString(src[i:])
				return out.String(), nil
			}
			out.WriteString(src[i : i+k+3])
			i += k + 3
		case src[i] == '<' && i+1 < len(src) && isLetter(src[i+1]):
			t, err := readTag(src, i)
			if err != nil {
				out.WriteByte(src[i])
				i++
				continue
			}
			lower := strings.ToLower(t.name)
			if lower == "script" || lower == "style" {
				end := strings.Index(strings.ToLower(src[t.end:]), "</"+lower)
				if end < 0 {
					end = len(src) - t.end
				}
				out.WriteString(src[i : t.end+end])
				i = t.end + end
				continue
			}
			kind, _, err := directive(file, whole, t, offset+i)
			if err != nil {
				return "", err
			}
			if kind == "" || isSlotTag(t.name) {
				// A slot's is the component call's to read.
				out.WriteString(src[i:t.end])
				i = t.end
				continue
			}
			if kind != "if" {
				return "", fmt.Errorf("%s:%d: <%s :%s>: no :if before it; :%s goes on the tag right after an :if's or :else-if's", file, line(whole, offset+i), t.name, kind, kind)
			}
			s, next, err := ifChain(file, whole, src, offset, i, t)
			if err != nil {
				return "", err
			}
			out.WriteString(s)
			i = next
		default:
			out.WriteByte(src[i])
			i++
		}
	}
	return out.String(), nil
}

// ifChain rewrites the chain whose :if tag t starts at src[i]. It returns
// the text and where the chain ends.
func ifChain(file, whole, src string, offset, i int, t *tagToken) (string, int, error) {
	var out strings.Builder
	for {
		kind, a, _ := directive(file, whole, t, offset+i)
		switch kind {
		case "if":
			out.WriteString("{{if " + oneLine(a.value) + "}}")
		case "else-if":
			out.WriteString("{{else if " + oneLine(a.value) + "}}")
		default:
			out.WriteString("{{else}}")
		}
		s, after, err := ifBranch(file, whole, src, offset, i, t, a, kind != "else" && saysLoading(a.value))
		if err != nil {
			return "", 0, err
		}
		out.WriteString(s)
		if kind == "else" {
			out.WriteString("{{end}}")
			return out.String(), after, nil
		}
		// The next tag, past spaces and comments, may go on the chain.
		j := after
		for {
			for j < len(src) && isSpace(src[j]) {
				j++
			}
			if !strings.HasPrefix(src[j:], "<!--") {
				break
			}
			k := strings.Index(src[j:], "-->")
			if k < 0 {
				break
			}
			j += k + 3
		}
		next, kind2 := (*tagToken)(nil), ""
		if j < len(src) && src[j] == '<' && j+1 < len(src) && isLetter(src[j+1]) {
			if nt, err := readTag(src, j); err == nil {
				if k, _, err := directive(file, whole, nt, offset+j); err != nil {
					return "", 0, err
				} else if !isSlotTag(nt.name) {
					next, kind2 = nt, k
				}
			}
		}
		if next == nil || kind2 != "else-if" && kind2 != "else" {
			out.WriteString("{{end}}")
			return out.String(), after, nil
		}
		// What lies between the branches is left out, but not its lines.
		out.WriteString(lineBreaks(src[after:j]))
		i, t = j, next
	}
}

// waitAttr marks what shows only while its component loads: the browser
// shows it once the load has taken its delay (asyncmount.go).
const waitAttr = "data-lv-wait"

var (
	loadingRead = regexp.MustCompile(`(?:^|[\s(&|])\$?\.?Loading\b`)
	loadingNot  = regexp.MustCompile(`(?:!|\bnot\b)[\s(]*\$?\.?Loading\b`)
)

func saysLoading(cond string) bool {
	return loadingRead.MatchString(cond) && !loadingNot.MatchString(cond)
}

// ifBranch is one tag of a chain without its directive: the tag, or a
// <template>'s children alone, with the chains inside rewritten too.
func ifBranch(file, whole, src string, offset, i int, t *tagToken, a tagAttr, waits bool) (string, int, error) {
	// The directive goes with the space before it; in the tag, its lines
	// are kept as plain line breaks.
	at := a.at
	for at > i && isSpace(src[at-1]) {
		at--
	}
	start := src[i:at] + strings.Repeat("\n", strings.Count(src[at:a.to], "\n")) + src[a.to:t.end]
	if name := i + 1 + len(t.name); waits && name <= at {
		start = src[i:name] + " " + waitAttr + start[name-i:]
	}
	if t.selfClosing || voidElements[strings.ToLower(t.name)] {
		if strings.EqualFold(t.name, "template") {
			return lineBreaks(src[i:t.end]), t.end, nil
		}
		return start, t.end, nil
	}
	close, after, err := findClose(src, t.end, t.name)
	if err != nil {
		return "", 0, fmt.Errorf("%s:%d: <%s>: %v", file, line(whole, offset+i), t.name, err)
	}
	inner, err := ifsIn(file, whole, src[t.end:close], offset+t.end)
	if err != nil {
		return "", 0, err
	}
	if strings.EqualFold(t.name, "template") {
		return lineBreaks(src[i:t.end]) + inner, after, nil
	}
	return start + inner + src[close:after], after, nil
}

// oneLine is an expression with its line breaks as spaces: it moves in
// front of its tag, and the breaks stay where it was (lineBreaks).
func oneLine(s string) string {
	return strings.NewReplacer("\r\n", " ", "\n", " ", "\r", " ").Replace(strings.TrimSpace(s))
}

// lineBreaks is text left out, as a comment action with its line breaks:
// nothing, when it has none.
func lineBreaks(s string) string {
	n := strings.Count(s, "\n")
	if n == 0 {
		return ""
	}
	return "{{/*" + strings.Repeat("\n", n) + "*/}}"
}

// slotChain is an :if chain of one slot's tags, in a component call.
type slotChain struct {
	slot  string
	arg   bool     // a slot that takes a value: its branches are slot entries
	parts []string // each branch's value, in the call's terms
}

// blankHTML is s without its spaces and comments.
func blankHTML(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); {
		if strings.HasPrefix(s[i:], "<!--") {
			if k := strings.Index(s[i:], "-->"); k >= 0 {
				i += k + 3
				continue
			}
		}
		if !isSpace(s[i]) {
			b.WriteByte(s[i])
		}
		i++
	}
	return b.String()
}

// ifDirectiveNames can't be props: :if on a tag is the directive.
var ifDirectiveNames = map[string]bool{"if": true, "else-if": true, "else": true}
