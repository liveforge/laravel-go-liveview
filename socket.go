package live

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"html/template"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
)

//go:embed client/live.js
var clientJS []byte

// clientMin is live.js minified, for pages outside development.
//
//go:generate go run ./internal/minify
//go:embed client/live.min.js
var clientMin []byte

//go:embed client/vue.js
var vueJS []byte

//go:embed client/react.js
var reactJS []byte

//go:embed client/errors.js
var errorsJS []byte

// clientMsg is what the browser sends.
type clientMsg struct {
	T    string         `json:"t"` // "join", "event", "resync", "patch" or "seen"
	Ref  int            `json:"ref"`
	S    string         `json:"s,omitempty"`
	Name string         `json:"name,omitempty"`
	C    string         `json:"c,omitempty"` // the live component, "" for the page
	Args map[string]any `json:"args,omitempty"`
	URL  string         `json:"url,omitempty"` // a patch's new address
	At   string         `json:"at,omitempty"`  // an event's page, by its path: the browser takes the page where a handler moves it in the same reply
	K    string         `json:"k,omitempty"`   // the loaded page's own key: see reclaim
	J    bool           `json:"j,omitempty"`   // sent without waiting for the join's reply: it joins, if the join hasn't come
}

// serverMsg is what the server answers.
type serverMsg struct {
	T   string `json:"t"` // "render" (every tree), "ok" (a patch) or "reload"
	Ref int    `json:"ref"`
	// Why names the check a "reload" failed: "unknown" (no such session:
	// never made, swept, or another server's), "expired" (past
	// SessionTTL), "owner" (Config.Owner names someone else now, such as
	// after a login or a new session cookie, or Config.OwnerValid says the
	// owner of an open websocket is gone) or "taken" (a websocket holds
	// it).
	Why string `json:"why,omitempty"`
	Patch
}

// clientScript is live.js as the engine serves it: its prefix filled in,
// its hash for the script tag's ?v=, and gzipped once.
type clientScript struct {
	src, hash string
	gz        []byte
}

func (e *Engine) client() *clientScript {
	e.clientOnce.Do(func() {
		js := clientMin
		if e.cfg.Dev {
			js = clientJS // as written, for the browser's debugger
		}
		src := strings.Replace(string(js), "__LIVE_PREFIX__", template.JSEscapeString(e.cfg.Prefix), 1)
		src = strings.Replace(src, "__LIVE_MAX_UPLOAD__", strconv.FormatInt(e.cfg.MaxUpload, 10), 1)
		sum := sha256.Sum256([]byte(src))
		var b bytes.Buffer
		zw, _ := gzip.NewWriterLevel(&b, gzip.BestCompression)
		_, _ = io.WriteString(zw, src)
		_ = zw.Close()
		e.clientJS = &clientScript{src: src, hash: hex.EncodeToString(sum[:6]), gz: b.Bytes()}
	})
	return e.clientJS
}

// Runtime serves the engine's own paths under Config.Prefix: the client
// script and the websocket. Mount it at Prefix + "/".
func (e *Engine) Runtime() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET "+e.cfg.Prefix+"/live.js", func(w http.ResponseWriter, r *http.Request) {
		c := e.client()
		nosniff(w)
		w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
		w.Header().Add("Vary", "Accept-Encoding")
		if r.URL.Query().Get("v") == c.hash {
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		} else {
			w.Header().Set("Cache-Control", "no-cache")
		}
		if strings.Contains(r.Header.Get("Accept-Encoding"), "gzip") {
			w.Header().Set("Content-Encoding", "gzip")
			_, _ = w.Write(c.gz)
			return
		}
		_, _ = io.WriteString(w, c.src)
	})
	for name, src := range map[string][]byte{"vue.js": vueJS, "react.js": reactJS, "errors.js": errorsJS} {
		mux.HandleFunc("GET "+e.cfg.Prefix+"/"+name, func(w http.ResponseWriter, r *http.Request) {
			nosniff(w)
			w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
			_, _ = w.Write(src)
		})
	}
	mux.HandleFunc("GET "+e.cfg.Prefix+"/components.css", func(w http.ResponseWriter, r *http.Request) {
		b := e.bundle()
		nosniff(w)
		w.Header().Set("Content-Type", "text/css; charset=utf-8")
		if r.URL.Query().Get("v") == b.cssHash && b.cssHash != "" {
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		} else {
			w.Header().Set("Cache-Control", "no-cache")
		}
		_, _ = w.Write([]byte(b.css))
	})
	mux.HandleFunc("GET "+e.cfg.Prefix+"/components.js", func(w http.ResponseWriter, r *http.Request) {
		b := e.bundle()
		serveJS(w, r, b.index, b.hash)
	})
	mux.HandleFunc("GET "+e.cfg.Prefix+"/c/{file}", func(w http.ResponseWriter, r *http.Request) {
		b := e.bundle()
		tag := strings.TrimSuffix(r.PathValue("file"), ".js")
		src, ok := b.modules[tag]
		if !ok {
			http.NotFound(w, r)
			return
		}
		serveJS(w, r, src, b.hashes[tag])
	})
	mux.HandleFunc("GET "+e.cfg.Prefix+"/f/{path...}", func(w http.ResponseWriter, r *http.Request) {
		src, ok := e.bundle().files[r.PathValue("path")]
		if !ok {
			http.NotFound(w, r)
			return
		}
		serveJS(w, r, src, "")
	})
	mux.HandleFunc("POST "+e.cfg.Prefix+"/browser-error", e.serveBrowserError)
	mux.HandleFunc("GET "+e.cfg.Prefix+"/ws", e.serveSocket)
	mux.HandleFunc("POST "+e.cfg.Prefix+"/f/{id}/{post}", e.serveComponentPost)
	mux.HandleFunc("POST "+e.cfg.Prefix+"/s/{id}", e.servePost)
	mux.HandleFunc("GET "+e.cfg.Prefix+"/s/{id}/events", e.serveEvents)
	mux.HandleFunc("GET "+e.cfg.Prefix+"/s/{id}/poll", e.servePoll)
	mux.HandleFunc("POST "+e.cfg.Prefix+"/s/{id}/upload", e.serveUpload)
	mux.HandleFunc("POST "+e.cfg.Prefix+"/s/{id}/presign", e.servePresign)
	mux.HandleFunc("GET "+e.cfg.Prefix+"/s/{id}/file/{file}", e.serveFile)
	mux.HandleFunc("GET "+e.cfg.Prefix+"/s/{id}/error/{n}", e.serveError)
	return mux
}

// serveJS serves a script; a request naming its current hash (?v=) may
// cache it for good.
func serveJS(w http.ResponseWriter, r *http.Request, src, hash string) {
	nosniff(w)
	w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
	if hash != "" && r.URL.Query().Get("v") == hash {
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	} else {
		w.Header().Set("Cache-Control", "no-cache")
	}
	_, _ = io.WriteString(w, src)
}

func (e *Engine) serveSocket(w http.ResponseWriter, r *http.Request) {
	c, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	defer c.CloseNow()
	c.SetReadLimit(e.maxMessage())
	ctx := r.Context()

	var join clientMsg
	if err := wsjson.Read(ctx, c, &join); err != nil || join.T != "join" {
		c.Close(websocket.StatusPolicyViolation, "expected join")
		return
	}
	gone := make(chan struct{})
	s := e.take(join.S, join.K, r, func() { c.CloseNow() }, gone)
	if s == nil {
		_ = wsjson.Write(ctx, c, e.reload(join.S, r, join.Ref))
		c.Close(websocket.StatusNormalClosure, "session expired")
		return
	}
	// A dropped socket can join the session again within SessionTTL,
	// from the same owner; a socket whose owner is gone ends it.
	owner := e.owner(r)
	var revoked atomic.Bool
	s.connection(1)
	defer func() {
		defer close(gone)
		s.connection(-1)
		if revoked.Load() {
			e.sockets.Delete(s.id)
			e.release(s)
			return
		}
		e.handoff.Lock()
		defer e.handoff.Unlock()
		e.sockets.Delete(s.id)
		e.pending.Store(s.id, &pendingSession{s: s, owner: owner, expires: time.Now().Add(e.cfg.SessionTTL)})
	}()
	// ownerGone asks Config.OwnerValid about the socket's owner; when it
	// is gone, the browser reloads and the socket closes.
	ownerGone := func(ref int) bool {
		if revoked.Load() {
			return true
		}
		if e.ownerValid(r, owner) {
			return false
		}
		if !revoked.CompareAndSwap(false, true) {
			return true
		}
		_ = wsjson.Write(ctx, c, serverMsg{T: "reload", Ref: ref, Why: "owner"})
		c.Close(websocket.StatusPolicyViolation, "owner")
		return true
	}
	if e.cfg.OwnerValid != nil {
		every := ownerCheckEvery
		go func() {
			t := time.NewTicker(every)
			defer t.Stop()
			for {
				select {
				case <-ctx.Done():
					return
				case <-t.C:
					if ownerGone(0) {
						return
					}
				}
			}
		}()
	}
	if err := wsjson.Write(ctx, c, serverMsg{T: "render", Ref: join.Ref, Patch: s.RenderContext(ctx)}); err != nil {
		return
	}
	// Messages outside a reply, such as the Connected of a page navigated
	// to in this session.
	go func() {
		for {
			select {
			case <-ctx.Done():
				return
			case <-s.outSig:
				for _, m := range s.drain() {
					if wsjson.Write(ctx, c, m) != nil {
						return
					}
				}
			}
		}
	}()
	// What the page loads once its browser is there, such as a slow query.
	cctx, cancel := context.WithTimeout(withBase(ctx, nil, r), 30*time.Second)
	p, ok := s.connected(cctx)
	cancel()
	if ok {
		if err := wsjson.Write(ctx, c, serverMsg{T: "ok", Patch: p}); err != nil {
			return
		}
	}
	for {
		var m clientMsg
		if err := wsjson.Read(ctx, c, &m); err != nil {
			return
		}
		if (m.T == "resync" || m.T == "event" || m.T == "patch") && ownerGone(m.Ref) {
			return
		}
		if ok, flood := s.allow(); flood {
			c.Close(websocket.StatusPolicyViolation, "too many events")
			return
		} else if !ok {
			if err := wsjson.Write(ctx, c, s.tooMany(m.Ref)); err != nil {
				return
			}
			continue
		}
		if m.T == "resync" {
			if err := wsjson.Write(ctx, c, serverMsg{T: "render", Ref: m.Ref, Patch: s.RenderContext(ctx)}); err != nil {
				return
			}
			continue
		}
		if m.T != "event" && m.T != "patch" {
			continue
		}
		evCtx, cancel := context.WithTimeout(withBase(ctx, nil, r), 30*time.Second)
		var p Patch
		if m.T == "patch" {
			p = s.patchTo(evCtx, m.URL)
		} else {
			p = s.ComponentEvent(evCtx, m.C, m.Name, m.Args)
		}
		cancel()
		to := s.takeMove(m.At, &p)
		if err := wsjson.Write(ctx, c, serverMsg{T: "ok", Ref: m.Ref, Patch: p}); err != nil {
			return
		}
		if to == "" {
			continue
		}
		evCtx, cancel = context.WithTimeout(withBase(ctx, nil, r), 30*time.Second)
		p = s.patchTo(evCtx, to)
		cancel()
		if err := wsjson.Write(ctx, c, serverMsg{T: "ok", Patch: p}); err != nil {
			return
		}
	}
}

func jsonJS(v any) (template.JS, error) {
	b, err := json.Marshal(v)
	return template.JS(b), err
}
