package live

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"hash/maphash"
	"html/template"
	"reflect"
	"regexp"
	"strings"
)

// A component shown by a page script's ref (<Dialog :open="open">) opens
// in the browser, before the server hears of it. The closed one leaves an
// empty <template data-lv-ahead="open:3"> in its place, and the browser
// gets, with the join's reply, how it looks open: drawn from the refs'
// initial values, outside the session, so nothing in it mounts, loads or
// is kept. When the ref turns true the browser puts that up, bound to its
// refs; the server's own takes its place with the next patch.
//
// A live component inside is drawn too when it is a form with no hook of
// its own (its inputs take the ref's values, see "$from"); any other
// leaves an empty place. What can't be drawn this way opens as before,
// once the server answered.

// errAhead stops an early drawing at what it mustn't run.
var errAhead = errors.New("live: not drawn ahead")

// aheadMax bounds one early drawing: past it, the browser waits for the
// server's.
const aheadMax = 64 << 10

// aheadCID stands for the id of a live component drawn early: the browser
// sends no event of one.
const aheadCID = "ahead"

// aheadHole is where a live component drawn by the server only goes.
const aheadHole = `<div data-lv-ahead-hole></div>`

// lvAhead leaves the place of a component whose show State is closed, and
// draws it open for the browser, once until the page loads again.
func (s *templateSet) lvAhead(root, dot any, ref, tag, site string, kv ...any) (template.HTML, error) {
	f, err := frameOf(root)
	if err != nil {
		return "", err
	}
	if f.r.s == nil {
		return "", nil // inside another early one, or outside a live page
	}
	id := f.path + "/" + site
	f.r.count["ahead:"+id]++
	if n := f.r.count["ahead:"+id]; n > 1 || f.cid != "" && f.cid != "c0" {
		return "", nil // in a list, or in a live component: its place isn't the page's
	}
	key := ref + ":" + site[strings.LastIndexByte(site, ':')+1:]
	sess := f.r.s
	if !sess.aheadDone[key] {
		if sess.aheadDone == nil {
			sess.aheadDone, sess.aheadHash, sess.aheadOut = map[string]bool{}, map[string]uint64{}, map[string]string{}
		}
		sess.aheadDone[key] = true
		html := s.drawAhead(f, root, dot, ref, tag, site, kv)
		var h maphash.Hash
		h.SetSeed(seed)
		h.WriteString(html)
		if sum := h.Sum64(); sess.aheadHash[key] != sum {
			sess.aheadHash[key] = sum
			sess.aheadOut[key] = html
		}
	}
	return template.HTML(`<template data-lv-ahead="` + template.HTMLEscapeString(key) + `"></template>`), nil
}

// drawAhead is the component open, "" when it can't be drawn early.
func (s *templateSet) drawAhead(f *frame, root, dot any, ref, tag, site string, kv []any) (out string) {
	r := &renderPass{ctx: f.r.ctx, seen: map[string]bool{}, count: map[string]int{}, ahead: f.r.s,
		dots: append([]any(nil), f.r.dots...), slotLive: append([]bool(nil), f.r.slotLive...), slotArgs: append([]any(nil), f.r.slotArgs...)}
	// The caller's $ is this drawing's while it runs: its slots read it.
	fr := *f
	fr.r = r
	renders.Store(root, &fr)
	defer func() {
		r.done()
		renders.Store(root, f)
		if recover() != nil {
			out = ""
		}
	}()
	ct := s.comps[tag]
	args := append([]any(nil), kv...)
	for i := 0; i+1 < len(args); i += 2 {
		if args[i] == ct.show {
			args[i+1] = refProp{name: ref, v: true}
		}
	}
	v, err := s.xnew(root, dot, tag, site, args...)
	if err != nil {
		return ""
	}
	var buf bytes.Buffer
	if err := executeTo(s.t, &buf, "x-"+tag, v); err != nil || buf.Len() > aheadMax {
		return ""
	}
	return stripMarkers(buf.String())
}

// aheadSkips reports whether live component ct is left to the server in
// an early drawing: one that isn't a form, or that has a hook or loads
// something, which mustn't run before it is on the page.
func aheadSkips(ct *componentType, async bool) bool {
	if ct.ahead {
		return false
	}
	if !checksItself(ct) || hasDeferred(ct.typ) {
		return true
	}
	pt := reflect.PointerTo(ct.typ)
	for _, hook := range []string{"Init", "Mount", "Update", "Connected"} {
		if async && (hook == "Mount" || hook == "Update") {
			continue // drawn without it by the server too, at first
		}
		if _, ok := pt.MethodByName(hook); ok {
			return true
		}
	}
	return false
}

var firstTag = regexp.MustCompile(`<[a-zA-Z][\w-]*`)

// fromRef notes on a form's root the ref its props come from, and which
// each input that shows a field shows.
func fromRef(html, ref string, shown map[string]string) string {
	at := firstTag.FindStringIndex(html)
	if at == nil || ref == "" {
		return html
	}
	b, _ := json.Marshal(shown)
	return html[:at[1]] + fmt.Sprintf(` data-lv-from=%q data-lv-shown="%s"`, ref, template.HTMLEscapeString(string(b))) + html[at[1]:]
}

// takeAhead is what was drawn early since the last reply; s.mu is held.
func (s *Session) takeAhead() map[string]string {
	if len(s.aheadOut) == 0 {
		return nil
	}
	out := s.aheadOut
	s.aheadOut = map[string]string{}
	return out
}
