package live

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/http"
	"reflect"
	"regexp"
	"strings"
)

// A live layout is a document component that embeds LiveComponent: it
// keeps its own state and handles its own events.
//
//	type AdminLayout struct {
//		live.LiveComponent
//		SidebarOpen live.State[bool]
//	}
//
// The session holds it as it holds any live component, under a path of
// its own beside the page's ("$layout1"), so events, their middleware
// and guards, States, listeners and background work reach it the same
// way, as they do the live components inside it. It stays while the
// browser moves between pages that use it; the page doesn't.
//
// The document isn't in the page's trees. The browser holds a layout's
// text with the page cut out (navigate.go), so an event sends that
// text's changes, and the browser morphs what is around the page's root,
// never the root itself.

const layoutPath = "$layout"

func inLayout(path string) bool { return strings.HasPrefix(path, layoutPath) }

// layoutCID reports whether a live component's DOM id is a layout's or
// of a component inside one; the page's are c0, c1, ….
func layoutCID(cid string) bool { return strings.HasPrefix(cid, "l") }

func (d documentSelection) live() bool { return d.layout != nil && d.layout.live }

// layoutChange brings the browser's layout up to date after an event.
type layoutChange struct {
	// Base is the layout the browser must hold; "" for a whole Text.
	Base string `json:"base,omitempty"`
	Key  string `json:"key"`
	Ops  []any  `json:"ops,omitempty"`
	Text string `json:"text,omitempty"`
	// Was, with a Text, is the steps from it back to the layout the
	// browser showed: what didn't change is left as scripts have it.
	Was   []any  `json:"was,omitempty"`
	Nonce string `json:"nonce,omitempty"`
}

// heldLayout is the session's live layout: where its instance is, and
// what the browser holds of it.
type heldLayout struct {
	selection documentSelection
	path      string // its path in s.comps; "" for no live layout
	title     string // the Title it has when no page gives one
	key       string // the text the browser holds; "" for none
	was       string // the key of the text it showed before, when key is ""
	stale     bool   // it must be drawn with the next patch
	out       *layoutChange
}

// useLayout makes d the session's layout: the instance it has when it
// is of the same type, else a fresh one, mounted when it is drawn. s.mu
// is held.
func (s *Session) useLayout(ctx context.Context, d documentSelection) error {
	if !d.live() {
		s.layout = heldLayout{selection: d}
		return nil
	}
	if en := s.comps[s.layout.path]; en != nil && en.ct == d.layout {
		s.layout.selection, s.layout.out = d, nil
		return nil
	}
	v, err := d.layout.newInstance(ctx)
	if err != nil {
		return err
	}
	s.nextL++
	cid := fmt.Sprintf("layout%d", s.nextL)
	s.layout = heldLayout{selection: d, path: "$" + cid}
	if f := v.Elem().FieldByName("Title"); f.IsValid() && f.Kind() == reflect.String {
		s.layout.title = f.String()
	}
	s.comps[s.layout.path] = &liveEntry{ct: d.layout, inst: v, cid: cid, fresh: true}
	s.byCID[cid] = s.layout.path
	s.layoutWaits.Store(v.MethodByName("Connected").IsValid())
	return nil
}

// keepsLayout reports whether a move to a page in d keeps the session's
// live layout.
func (s *Session) keepsLayout(d documentSelection) bool {
	en := s.comps[s.layout.path]
	return s.layout.path != "" && en != nil && en.ct == d.layout
}

// ofLayout reports whether path is the session's live layout's, or of a
// component in it.
func (s *Session) ofLayout(path string) bool {
	return s.layout.path != "" && within(path, s.layout.path)
}

var (
	bodyTag     = regexp.MustCompile(`(?i)<body\b`)
	errNoLayout = errors.New("live: the session's layout is gone")
	errNoBody   = errors.New("live: a live layout needs a <body> around its Children: it is where its events are heard")
)

// layoutInstance readies the live layout for a draw: mounted the first
// time, told of a move with Update. s.mu is held.
func (s *Session) layoutInstance(ctx context.Context, moved bool) (*liveEntry, error) {
	en := s.comps[s.layout.path]
	if en == nil {
		return nil, errNoLayout
	}
	if f := en.inst.Elem().FieldByName("Title"); f.IsValid() && f.Kind() == reflect.String {
		f.SetString(s.layout.title) // not the last page's
	}
	comp := en.inst.Interface().(componentHolder).liveComponent()
	comp.cid = en.cid
	hook := ""
	switch {
	case en.fresh:
		en.fresh = false
		hook = "Mount"
		if s.req != nil {
			fillURL(en.inst, s.req.URL.Query())
		}
	case moved:
		hook = "Update"
	default:
		return en, nil
	}
	hctx := context.WithValue(withSession(ctx, s), componentKey{}, s.layout.path)
	return en, callHook(en.inst, hook, hctx, nil)
}

// layoutText draws the live layout around content; s.mu is held.
func (s *Session) layoutText(ctx context.Context, title, content string, moved bool) (string, error) {
	ctx = withSession(s.renderContext(ctx), s)
	if _, err := s.layoutInstance(ctx, moved); err != nil {
		return "", err
	}
	draw := func() (string, error) {
		// The layout has no trees: what its draw reads and streams stays
		// out of what the session knows of the page's.
		sh, streams, track := s.sh, s.streams, s.track
		s.sh, s.streams, s.track = newShadow(&s.e.statics), map[*streamCore]bool{}, false
		defer func() { s.sh, s.streams, s.track = sh, streams, track }()
		return s.e.document(ctx, s, s.layout.selection, title, content)
	}
	out, err := draw()
	if err == nil && s.reconcileForms(s.layout.path, strings.Replace(out, content, "", 1)) {
		out, err = draw()
	}
	return out, err
}

const rootCut = "<lv-root-cut></lv-root-cut>"

// cutLayout is the live layout's text with the page cut out.
func (s *Session) cutLayout(ctx context.Context, moved bool) (string, string, error) {
	title := s.layout.selection.pageTitle(titleOf(s.page))
	text, err := s.layoutText(ctx, title, rootCut, moved)
	if err != nil {
		return "", "", err
	}
	text = strings.Replace(text, rootCut, "\x00", 1)
	if strings.Count(text, "\x00") != 1 {
		return "", "", errors.New("live: the layout can't be cut around the page")
	}
	return title, text, nil
}

// firstLayout is the page's first document, in the live layout.
func (s *Session) firstLayout(ctx context.Context, title, html string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	defer s.finishFields()
	doc, err := s.layoutText(ctx, title, html, false)
	s.pendingStart.Store(s.pendingWork()) // its Mount may have started some
	return doc, err
}

// holdsLayout records what a first render left the browser: the layout
// text with key, or a whole document, which it shows but has no text of.
func (s *Session) holdsLayout(key, doc, root, nonce string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.layout.key = key
	if key == "" {
		text, _ := markNonce(strings.Replace(doc, root, "\x00", 1), nonce)
		s.layout.was = layoutKey(text)
		s.e.layouts.put(s.layout.was, text)
	}
}

// checkLiveLayout reports a Connected on a document component that would
// never run: a live one's runs once a browser joins, as a page's does.
func checkLiveLayout(ct *componentType) error {
	m, ok := reflect.PointerTo(ct.typ).MethodByName("Connected")
	if h := hooks[true]["Connected"]; ct.live && ok && !h.fits(m.Type, 1) {
		return fmt.Errorf("live: %s.Connected would never run; a live layout's Connected is %s", ct.typ, h.form("Connected"))
	}
	return nil
}

// drawLayout draws the live layout again and keeps what changed for the
// next patch; s.mu is held.
func (s *Session) drawLayout(ctx context.Context) error {
	s.layout.stale = false
	if s.layout.path == "" {
		return nil
	}
	ctx = s.messageNonce(ctx)
	title, text, err := s.cutLayout(ctx, false)
	if err != nil {
		s.layout.stale = true
		return err
	}
	r := s.e.layoutReply(s.layout.key, nonceOf(ctx), title, text)
	if r.Layout == s.layout.key {
		s.layout.out = nil
		return nil
	}
	c := &layoutChange{Key: r.Layout, Ops: r.Ops, Text: r.Text, Nonce: r.Nonce}
	if r.Text == "" {
		c.Base = s.layout.key
	} else if old, ok := s.e.layouts.get(cmp.Or(s.layout.key, s.layout.was)); ok {
		text, _ = s.e.layouts.get(r.Layout) // with its nonce marked
		if was := layoutPatch(text, old); size(was) < len(text) {
			c.Was = was
		}
	}
	s.layout.out = c
	return nil
}

// takeLayout is what drawLayout kept, now on its way to the browser.
func (s *Session) takeLayout() *layoutChange {
	c := s.layout.out
	if c != nil {
		s.layout.key, s.layout.out = c.Key, nil
	}
	return c
}

// messageNonce puts the message's nonce on ctx, as a page load has the
// request's: a layout that writes it draws the same text.
func (s *Session) messageNonce(ctx context.Context) context.Context {
	if s.e.cfg.Nonce == nil || s.req == nil {
		return ctx
	}
	r := pageRequest(s.req).WithContext(ctx)
	r.Header = http.Header{}
	return s.e.withNonce(r).Context()
}

// connectLayout runs the live layout's Connected, once per instance.
func (s *Session) connectLayout(ctx context.Context) error {
	if !s.layoutWaits.Swap(false) {
		return nil
	}
	en := s.comps[s.layout.path]
	if en == nil {
		return nil
	}
	s.layout.stale = true
	return connectedHook(en.inst, context.WithValue(ctx, componentKey{}, s.layout.path))
}

// setPosts replaces the page's rendered POST actions, or the layout's:
// each is drawn without the other.
func (s *Session) setPosts(posts map[postSite]postBinding, layout bool) {
	for key, b := range s.posts {
		if layoutCID(key.cid) == layout {
			continue
		}
		if posts == nil {
			posts = map[postSite]postBinding{}
		}
		posts[key] = b
	}
	s.posts = posts
}

// pagePosts reports whether the page itself has HTTP component forms.
func (s *Session) pagePosts() bool {
	for key := range s.posts {
		if !layoutCID(key.cid) {
			return true
		}
	}
	return false
}
