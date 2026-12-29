// Package treeclient applies the engine's trees in Go, as client/live.js
// does in a browser: for tests that read the page a browser would show.
package treeclient

import (
	"bytes"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// Browser is what client/live.js does with trees, in Go: it applies
// replies to its own copy of the page, so a test reads the HTML the
// browser would show.
type Browser struct {
	statics map[int][]string
	strs    map[int]string
	trees   map[string]any // decoded frames, or a string for an html entry
	streams map[int]*cstream
}

type cstream struct {
	keys  []string
	items []*cframe
	limit int
}

type cstreamRef int

func New() *Browser {
	return &Browser{statics: map[int][]string{}, strs: map[int]string{}, trees: map[string]any{}, streams: map[int]*cstream{}}
}

type cframe struct {
	t int
	s []string
	d []any
}

type cblock struct{ items []*cframe }

type cref string

// Apply takes a reply's "trees", as JSON.
func (b *Browser) Apply(raw []byte) (err error) {
	defer func() {
		if r := recover(); r != nil {
			if e, ok := r.(error); ok {
				err = e
				return
			}
			panic(r)
		}
	}()
	var es []struct {
		ID   string          `json:"id"`
		Full bool            `json:"full"`
		Tree json.RawMessage `json:"tree"`
		HTML *string         `json:"html"`
	}
	if err := json.Unmarshal(raw, &es); err != nil {
		panic(err)
	}
	for _, e := range es {
		var v any
		if len(e.Tree) > 0 {
			d := json.NewDecoder(strings.NewReader(string(e.Tree)))
			d.UseNumber()
			if err := d.Decode(&v); err != nil {
				panic(err)
			}
		}
		switch {
		case e.HTML != nil:
			b.trees[e.ID] = *e.HTML
		case e.Full:
			b.trees[e.ID] = b.decode(v)
		default:
			old, ok := b.trees[e.ID].(*cframe)
			if !ok {
				panic(fmt.Errorf("change for %s, which the browser holds as %T", e.ID, b.trees[e.ID]))
			}
			b.trees[e.ID] = b.change(old, v)
		}
	}
	return nil
}

func (b *Browser) decode(v any) any {
	switch v := v.(type) {
	case string:
		return v
	case map[string]any:
		if _, ok := v["st"]; ok {
			return b.stream(v)
		}
		if id, ok := v["id"]; ok {
			return cref(id.(string))
		}
		if r, ok := v["r"]; ok {
			n := num(r)
			if s, ok := v["v"]; ok {
				b.strs[n] = s.(string)
			}
			return b.strs[n]
		}
		if c, ok := v["c"]; ok {
			blk := &cblock{}
			for _, it := range c.([]any) {
				blk.items = append(blk.items, b.decode(it).(*cframe))
			}
			return blk
		}
		id := num(v["t"])
		if s, ok := v["s"]; ok {
			var ss []string
			for _, x := range s.([]any) {
				ss = append(ss, x.(string))
			}
			b.statics[id] = ss
		}
		f := &cframe{t: id, s: b.statics[id]}
		dd, ok := v["d"].([]any)
		if !ok {
			panic(fmt.Errorf("bad node %s", jsonOf(v)))
		}
		for _, x := range dd {
			f.d = append(f.d, b.decode(x))
		}
		if len(f.s) != len(f.d)+1 {
			panic(fmt.Errorf("frame %d: %d statics, %d dynamics", id, len(f.s), len(f.d)))
		}
		return f
	}
	panic(fmt.Errorf("decode %T", v))
}

func (b *Browser) stream(v map[string]any) cstreamRef {
	id := num(v["st"])
	s := b.streams[id]
	if s == nil || v["rs"] != nil {
		ns := &cstream{}
		if s != nil {
			ns.limit = s.limit
		}
		s = ns
		b.streams[id] = s
	}
	if v["lm"] != nil {
		s.limit = num(v["lm"])
	}
	if dx, ok := v["dx"].([]any); ok {
		for _, k := range dx {
			if i := slices.Index(s.keys, k.(string)); i >= 0 {
				s.keys = slices.Delete(s.keys, i, i+1)
				s.items = slices.Delete(s.items, i, i+1)
			}
		}
	}
	front := false
	its, _ := v["it"].([]any)
	for _, x := range its {
		e := x.([]any)
		at, key, f := num(e[0]), e[1].(string), b.decode(e[2]).(*cframe)
		i := -1
		if key != "" {
			i = slices.Index(s.keys, key)
		}
		switch {
		case i >= 0:
			s.items[i] = f
		case at >= 0:
			at = min(at, len(s.items))
			s.keys = slices.Insert(s.keys, at, key)
			s.items = slices.Insert(s.items, at, f)
			front = at == 0
		default:
			s.keys = append(s.keys, key)
			s.items = append(s.items, f)
			front = false
		}
	}
	for s.limit > 0 && len(s.items) > s.limit {
		if front {
			s.keys, s.items = s.keys[:len(s.keys)-1], s.items[:len(s.items)-1]
		} else {
			s.keys, s.items = s.keys[1:], s.items[1:]
		}
	}
	return cstreamRef(id)
}

func num(v any) int {
	n, _ := strconv.Atoi(fmt.Sprint(v))
	return n
}

// change applies {"u":{i:X}} to a frame.
func (b *Browser) change(f *cframe, v any) *cframe {
	u := v.(map[string]any)["u"].(map[string]any)
	nf := &cframe{t: f.t, s: f.s, d: append([]any(nil), f.d...)}
	// As numbers, as the browser reads them: markup used twice comes
	// whole the first time only.
	idx := make([]int, 0, len(u))
	for k := range u {
		idx = append(idx, num(k))
	}
	slices.Sort(idx)
	for _, i := range idx {
		nf.d[i] = b.changeDyn(nf.d[i], u[strconv.Itoa(i)])
	}
	return nf
}

func (b *Browser) changeDyn(old any, x any) any {
	m, ok := x.(map[string]any)
	if !ok {
		return x.(string)
	}
	switch {
	case m["u"] != nil:
		return b.change(old.(*cframe), m)
	case m["k"] != nil:
		return b.loop(old.(*cblock), m["k"].([]any))
	case m["p"] != nil:
		return applyTokens(old.(string), m["p"].([]any))
	}
	return b.decode(m)
}

func (b *Browser) loop(old *cblock, steps []any) *cblock {
	out := &cblock{}
	cur := 0
	for _, st := range steps {
		switch st := st.(type) {
		case json.Number:
			n := num(st)
			if n > 0 {
				out.items = append(out.items, old.items[cur:cur+n]...)
				cur += n
			} else {
				cur += -n
			}
		case map[string]any:
			switch {
			case st["m"] != nil:
				it := old.items[num(st["m"])]
				if st["u"] != nil {
					it = b.change(it, map[string]any{"u": st["u"]})
				}
				out.items = append(out.items, it)
			case st["u"] != nil:
				out.items = append(out.items, b.change(old.items[cur], st))
				cur++
			default:
				out.items = append(out.items, b.decode(st).(*cframe))
			}
		}
	}
	return out
}

func applyTokens(old string, steps []any) string {
	toks := Tokens(old)
	var b strings.Builder
	cur := 0
	for _, st := range steps {
		switch st := st.(type) {
		case json.Number:
			n := num(st)
			if n > 0 {
				b.WriteString(strings.Join(toks[cur:cur+n], ""))
				cur += n
			} else {
				cur += -n
			}
		case string:
			b.WriteString(st)
		case []any:
			p, n := num(st[0]), num(st[1])
			b.WriteString(strings.Join(toks[p:p+n], ""))
		}
	}
	return b.String()
}

// ApplyText applies a layout's changes (JSON token steps) to its text.
func ApplyText(old string, raw []byte) (string, error) {
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	var steps []any
	if err := d.Decode(&steps); err != nil {
		return "", err
	}
	return applyTokens(old, steps), nil
}

// HTML is the instance id's HTML; "c0" is the page.
func (b *Browser) HTML(id string) string {
	var sb strings.Builder
	b.write(&sb, b.trees[id])
	return sb.String()
}

func (b *Browser) write(sb *strings.Builder, n any) {
	switch n := n.(type) {
	case string:
		sb.WriteString(n)
	case *cframe:
		for i, s := range n.s {
			sb.WriteString(s)
			if i < len(n.d) {
				b.write(sb, n.d[i])
			}
		}
	case *cblock:
		for _, it := range n.items {
			b.write(sb, it)
		}
	case cref:
		b.write(sb, b.trees[string(n)])
	case cstreamRef:
		for _, it := range b.streams[int(n)].items {
			b.write(sb, it)
		}
	}
}

func jsonOf(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

// Tokens splits HTML as the server's token patches count it.
func Tokens(s string) []string {
	var out []string
	start := 0
	for i := 0; i < len(s); i++ {
		switch {
		case s[i] == '<' && i > start:
			out = append(out, s[start:i])
			start = i
		case s[i] == '>' || s[i] == '"':
			out = append(out, s[start:i+1])
			start = i + 1
		case strings.HasPrefix(s[i:], "&#34;"):
			out = append(out, s[start:i+5])
			start = i + 5
			i += 4
		}
	}
	if start < len(s) {
		out = append(out, s[start:])
	}
	return out
}
