package live

import (
	"crypto/rand"
	"encoding/base64"
	"net/http"
	"strings"
	"time"
)

// A session belongs to whoever rendered its page: only a request from
// the same owner joins it or sends it events. Config.Owner names the
// owner; without one, the engine ties each browser to a random cookie
// of its own (ownerCookie), set on its first page.

// ownerCheckEvery is how often an open websocket or event stream asks
// Config.OwnerValid whether its owner still is; a websocket also asks
// before each message.
var ownerCheckEvery = time.Minute

// ownerCookieLen is the length of an owner cookie's value: 32 random
// bytes, base64url without padding.
const ownerCookieLen = 43

// ownerCookie is the name of the engine's owner cookie: its prefix's
// path as a name, then _owner ("/_live" is "_live_owner").
func (e *Engine) ownerCookie() string {
	name := strings.Map(func(c rune) rune {
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9', c == '-':
			return c
		}
		return '_'
	}, strings.TrimPrefix(e.cfg.Prefix, "/"))
	return name + "_owner"
}

// cookieOwner reports whether the engine ties sessions to its own
// cookie: no Config.Owner, and no NoOwnerCookie.
func (e *Engine) cookieOwner() bool {
	return e.cfg.Owner == nil && !e.cfg.NoOwnerCookie
}

// owner names who r comes from: Config.Owner, else the owner cookie's
// value; "" for anyone.
func (e *Engine) owner(r *http.Request) string {
	if e.cfg.Owner != nil {
		return e.cfg.Owner(r)
	}
	if e.cfg.NoOwnerCookie {
		return ""
	}
	if c, err := r.Cookie(e.ownerCookie()); err == nil && validOwnerCookie(c.Value) {
		return c.Value
	}
	return ""
}

// pageOwner is the owner of a page r renders: owner, after giving a
// browser without an owner cookie a new one.
func (e *Engine) pageOwner(w http.ResponseWriter, r *http.Request) string {
	if o := e.owner(r); o != "" || !e.cookieOwner() {
		return o
	}
	b := make([]byte, 32)
	_, _ = rand.Read(b)
	v := base64.RawURLEncoding.EncodeToString(b)
	http.SetCookie(w, &http.Cookie{
		Name:     e.ownerCookie(),
		Value:    v,
		Path:     "/",
		HttpOnly: true,
		Secure:   r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https",
		SameSite: http.SameSiteLaxMode,
	})
	return v
}

func validOwnerCookie(v string) bool {
	if len(v) != ownerCookieLen {
		return false
	}
	for _, c := range v {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-' || c == '_') {
			return false
		}
	}
	return true
}

// ownerValid asks Config.OwnerValid whether owner, who opened the
// long-lived request r, still is who r comes from.
func (e *Engine) ownerValid(r *http.Request, owner string) bool {
	return e.cfg.OwnerValid == nil || e.cfg.OwnerValid(r, owner)
}
