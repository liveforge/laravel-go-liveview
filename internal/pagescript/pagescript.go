// Package pagescript reads a page's <script setup>: the browser state
// and functions it declares (ref, computed, function), and the Go names
// its code reaches (methods it calls, fields it reads). The template
// compiler and live lsp share it.
//
// Only the declarations' shape is read; function bodies are the
// browser's, any JavaScript.
package pagescript

import (
	"fmt"
	"regexp"
	"sort"
	"strings"
)

// Kind is what a declaration is.
type Kind string

const (
	Ref      Kind = "ref"      // const open = ref(false)
	Computed Kind = "computed" // const title = computed(() => …)
	Func     Kind = "function" // function add() {…}, const add = () => …
)

// Decl is one top-level declaration.
type Decl struct {
	Kind Kind
	Name string
	// Expr is a ref's initial value or a computed's expression, as
	// written; "" for a computed with a block body, which the server
	// can't draw.
	Expr string
	At   int // the name's offset in the code
	Line int // 1-based, in the code
}

// GoUse is a Go name the code reaches: a method it calls (Save(…)) or a
// field it reads (Rows).
type GoUse struct {
	Name string
	Call bool
	At   int
	Line int
}

// Script is a page's setup code, read.
type Script struct {
	Decls []Decl
	Uses  []GoUse
}

// Decl is the declaration named name, or nil.
func (s *Script) Decl(name string) *Decl {
	for i := range s.Decls {
		if s.Decls[i].Name == name {
			return &s.Decls[i]
		}
	}
	return nil
}

// Names are the declared names, sorted.
func (s *Script) Names() []string {
	out := make([]string, len(s.Decls))
	for i, d := range s.Decls {
		out[i] = d.Name
	}
	sort.Strings(out)
	return out
}

var (
	declRe  = regexp.MustCompile(`^(?:const|let|var)\s+([A-Za-z_$][\w$]*)\s*=\s*`)
	callRe  = regexp.MustCompile(`^(ref|computed|shallowRef)\s*\(`)
	arrowRe = regexp.MustCompile(`^(?:async\s+)?(?:\([^()]*\)|[A-Za-z_$][\w$]*)\s*=>`)
	funcRe  = regexp.MustCompile(`^(?:async\s+)?function\s*\*?\s*([A-Za-z_$][\w$]*)\s*\(`)
	bodyRe  = regexp.MustCompile(`^\(\s*\)\s*=>\s*`)
)

// Parse reads code, the setup's body with its imports taken out.
func Parse(code string) (*Script, error) {
	s := &Script{}
	toks, err := scan(code)
	if err != nil {
		return nil, err
	}
	line := func(at int) int { return strings.Count(code[:at], "\n") + 1 }
	// Top-level statements start at depth 0, after start, ; or } or a
	// line break.
	for _, st := range toks.starts {
		rest := code[st:]
		if m := declRe.FindStringSubmatchIndex(rest); m != nil {
			name := rest[m[2]:m[3]]
			after := rest[m[1]:]
			if c := callRe.FindStringSubmatchIndex(after); c != nil {
				open := st + m[1] + c[1] - 1
				close := toks.match(open)
				if close < 0 {
					return nil, fmt.Errorf("line %d: %s(: no )", line(open), after[c[2]:c[3]])
				}
				arg := strings.TrimSpace(code[open+1 : close])
				d := Decl{Kind: Ref, Name: name, Expr: arg, At: st + m[2], Line: line(st)}
				if after[c[2]:c[3]] == "computed" {
					d.Kind, d.Expr = Computed, ""
					if b := bodyRe.FindStringIndex(arg); b != nil && !strings.HasPrefix(strings.TrimSpace(arg[b[1]:]), "{") {
						d.Expr = strings.TrimSpace(arg[b[1]:])
					}
				}
				s.Decls = append(s.Decls, d)
				continue
			}
			if arrowRe.MatchString(after) || strings.HasPrefix(after, "function") || strings.HasPrefix(after, "async function") {
				s.Decls = append(s.Decls, Decl{Kind: Func, Name: name, At: st + m[2], Line: line(st)})
			}
			continue
		}
		if m := funcRe.FindStringSubmatchIndex(rest); m != nil {
			s.Decls = append(s.Decls, Decl{Kind: Func, Name: rest[m[2]:m[3]], At: st + m[2], Line: line(st)})
		}
	}
	seen := map[string]bool{}
	for _, d := range s.Decls {
		if seen[d.Name] {
			return nil, fmt.Errorf("line %d: %s is declared twice", d.Line, d.Name)
		}
		seen[d.Name] = true
	}
	// Go names: capitalized identifiers that aren't a property (x.Name),
	// a key ({ Name: 1 }), declared, or JavaScript's own.
	for _, id := range toks.idents {
		name := code[id.at:id.to]
		if name[0] < 'A' || name[0] > 'Z' || jsGlobals[name] || seen[name] || id.prop || id.key {
			continue
		}
		s.Uses = append(s.Uses, GoUse{Name: name, Call: id.call, At: id.at, Line: line(id.at)})
	}
	return s, nil
}

// jsGlobals are the browser's capitalized names, never Go's.
var jsGlobals = map[string]bool{}

func init() {
	for _, n := range strings.Fields(`Array ArrayBuffer BigInt Blob Boolean DOMParser DataView Date Error EvalError Event
		EventTarget File FileReader FormData Function Headers Image Infinity Int8Array Int16Array Int32Array Intl JSON
		Map Math NaN Notification Number Object Promise Proxy RangeError ReferenceError Reflect RegExp Request Response
		Set String Symbol SyntaxError TextDecoder TextEncoder TypeError URL URLSearchParams Uint8Array Uint16Array
		Uint32Array WeakMap WeakRef WeakSet WebSocket Worker XMLHttpRequest AbortController CustomEvent HTMLElement
		IntersectionObserver MutationObserver ResizeObserver Live`) {
		jsGlobals[n] = true
	}
}

// tokens is what scan finds of the code's structure.
type tokens struct {
	starts []int       // offsets where a top-level statement may start
	pairs  map[int]int // an opening bracket's offset -> its closing one
	idents []ident
}

type ident struct {
	at, to int
	prop   bool // after a dot
	key    bool // an object key: { name: … }
	call   bool // followed by (
}

func (t *tokens) match(open int) int {
	if c, ok := t.pairs[open]; ok {
		return c
	}
	return -1
}

// scan walks code past strings, template literals, comments and regular
// expressions, pairing brackets and noting identifiers.
func scan(code string) (*tokens, error) {
	t := &tokens{pairs: map[int]int{}}
	type open struct {
		at int
		ch byte
	}
	var stack []open
	newStmt := true
	prevSig := byte(0) // the last significant character, to tell a regex from a division
	prevWord := ""
	for i := 0; i < len(code); {
		c := code[i]
		switch {
		case c == '\n':
			if len(stack) == 0 {
				newStmt = true
			}
			i++
			continue
		case c == ' ' || c == '\t' || c == '\r':
			i++
			continue
		case strings.HasPrefix(code[i:], "//"):
			for i < len(code) && code[i] != '\n' {
				i++
			}
			continue
		case strings.HasPrefix(code[i:], "/*"):
			k := strings.Index(code[i+2:], "*/")
			if k < 0 {
				return nil, fmt.Errorf("an unclosed /* comment")
			}
			i += k + 4
			continue
		}
		if newStmt && len(stack) == 0 {
			t.starts = append(t.starts, i)
			newStmt = false
		}
		switch {
		case c == '"' || c == '\'':
			j := i + 1
			for j < len(code) && code[j] != c {
				if code[j] == '\\' {
					j++
				}
				if j < len(code) && code[j] == '\n' {
					return nil, fmt.Errorf("an unclosed string")
				}
				j++
			}
			if j >= len(code) {
				return nil, fmt.Errorf("an unclosed string")
			}
			i = j + 1
			prevSig, prevWord = '"', ""
		case c == '`':
			j, err := skipTemplate(code, i+1)
			if err != nil {
				return nil, err
			}
			i = j
			prevSig, prevWord = '`', ""
		case c == '/' && regexAllowed(prevSig, prevWord):
			j := i + 1
			inClass := false
			for j < len(code) && (code[j] != '/' || inClass) {
				switch code[j] {
				case '\\':
					j++
				case '[':
					inClass = true
				case ']':
					inClass = false
				case '\n':
					return nil, fmt.Errorf("an unclosed regular expression")
				}
				j++
			}
			j++
			for j < len(code) && isIdentByte(code[j]) {
				j++
			}
			i = j
			prevSig, prevWord = '/', ""
		case c == '(' || c == '[' || c == '{':
			stack = append(stack, open{i, c})
			i++
			prevSig, prevWord = c, ""
		case c == ')' || c == ']' || c == '}':
			if len(stack) == 0 {
				return nil, fmt.Errorf("an unmatched %c", c)
			}
			o := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			t.pairs[o.at] = i
			i++
			prevSig, prevWord = c, ""
			if c == '}' && len(stack) == 0 {
				newStmt = true
			}
		case c == ';':
			i++
			if len(stack) == 0 {
				newStmt = true
			}
			prevSig, prevWord = c, ""
		case isIdentStart(c):
			j := i + 1
			for j < len(code) && isIdentByte(code[j]) {
				j++
			}
			id := ident{at: i, to: j, prop: prevSig == '.' && !strings.HasSuffix(strings.TrimRight(code[:i], " \t\r\n"), "...")}
			k := j
			for k < len(code) && (code[k] == ' ' || code[k] == '\t') {
				k++
			}
			id.call = k < len(code) && code[k] == '('
			if k < len(code) && code[k] == ':' && len(stack) > 0 && stack[len(stack)-1].ch == '{' && (prevSig == '{' || prevSig == ',') {
				id.key = true
			}
			t.idents = append(t.idents, id)
			prevSig, prevWord = 'a', code[i:j]
			i = j
		case c >= '0' && c <= '9':
			for i < len(code) && (isIdentByte(code[i]) || code[i] == '.') {
				i++
			}
			prevSig, prevWord = '0', ""
		default:
			prevSig, prevWord = c, ""
			i++
		}
	}
	if len(stack) > 0 {
		return nil, fmt.Errorf("an unclosed %c", stack[len(stack)-1].ch)
	}
	return t, nil
}

// skipTemplate is the offset after a template literal whose text starts
// at i, past its ${…} parts.
func skipTemplate(code string, i int) (int, error) {
	for i < len(code) {
		switch {
		case code[i] == '\\':
			i += 2
		case code[i] == '`':
			return i + 1, nil
		case strings.HasPrefix(code[i:], "${"):
			depth := 1
			i += 2
			for i < len(code) && depth > 0 {
				switch code[i] {
				case '{':
					depth++
				case '}':
					depth--
				case '`':
					j, err := skipTemplate(code, i+1)
					if err != nil {
						return 0, err
					}
					i = j - 1
				case '"', '\'':
					q := code[i]
					for i++; i < len(code) && code[i] != q; i++ {
						if code[i] == '\\' {
							i++
						}
					}
				}
				i++
			}
		default:
			i++
		}
	}
	return 0, fmt.Errorf("an unclosed template literal")
}

func regexAllowed(prev byte, word string) bool {
	switch word {
	case "return", "typeof", "case", "do", "else", "in", "of", "new", "delete", "void", "throw", "yield", "await":
		return true
	}
	return prev == 0 || strings.IndexByte("(,=:[!&|?{};+-*%<>~^", prev) >= 0
}

func isIdentStart(c byte) bool {
	return c == '_' || c == '$' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
}

func isIdentByte(c byte) bool { return isIdentStart(c) || c >= '0' && c <= '9' }

// Idents are the identifiers of an expression as written in a template
// or a ref's initial value, outside its strings: those not after a dot.
func Idents(expr string) []string {
	var out []string
	for _, r := range ExprIdents(expr) {
		out = append(out, expr[r[0]:r[1]])
	}
	return out
}

// ExprIdents are the offsets of an expression's free identifiers: not in
// a string, not after a dot, not an object key.
func ExprIdents(expr string) [][2]int {
	var out [][2]int
	prev := byte(0)
	depthBrace := 0
	for i := 0; i < len(expr); {
		c := expr[i]
		switch {
		case c == '"' || c == '\'' || c == '`':
			j := i + 1
			for j < len(expr) && expr[j] != c {
				if expr[j] == '\\' {
					j++
				}
				j++
			}
			i = j + 1
			prev = '"'
		case isIdentStart(c):
			j := i + 1
			for j < len(expr) && isIdentByte(expr[j]) {
				j++
			}
			k := j
			for k < len(expr) && expr[k] == ' ' {
				k++
			}
			key := depthBrace > 0 && k < len(expr) && expr[k] == ':' && (prev == '{' || prev == ',')
			if prev != '.' && !key {
				out = append(out, [2]int{i, j})
			}
			i, prev = j, 'a'
		case c >= '0' && c <= '9':
			for i < len(expr) && (isIdentByte(expr[i]) || expr[i] == '.') {
				i++
			}
			prev = '0'
		case c == ' ' || c == '\t' || c == '\n' || c == '\r':
			i++
		default:
			if c == '{' {
				depthBrace++
			} else if c == '}' {
				depthBrace--
			}
			prev = c
			i++
		}
	}
	return out
}
