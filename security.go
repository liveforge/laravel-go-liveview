package live

import (
	"context"
	"html/template"
	"net/http"
	"strings"
)

// A page's response gets these headers unless its handler or the host
// set them first, or Config.NoSecurityHeaders: it can't be framed by
// another site, sniffed as another type, or leak its path to one.
var pageHeaders = [...][2]string{
	{"X-Frame-Options", "SAMEORIGIN"},
	{"X-Content-Type-Options", "nosniff"},
	{"Referrer-Policy", "strict-origin-when-cross-origin"},
}

// securePage sets the page headers w doesn't have yet.
func (e *Engine) securePage(w http.ResponseWriter) {
	if e.cfg.NoSecurityHeaders {
		return
	}
	h := w.Header()
	for _, kv := range pageHeaders {
		if h.Get(kv[0]) == "" {
			h.Set(kv[0], kv[1])
		}
	}
}

// nosniff keeps a script, stylesheet or JSON reply from being read as
// another type.
func nosniff(w http.ResponseWriter) {
	if h := w.Header(); h.Get("X-Content-Type-Options") == "" {
		h.Set("X-Content-Type-Options", "nosniff")
	}
}

type nonceKey struct{}

// withNonce puts r's Config.Nonce in its context, for the tags the
// page's render writes.
func (e *Engine) withNonce(r *http.Request) *http.Request {
	if e.cfg.Nonce == nil {
		return r
	}
	n := e.cfg.Nonce(r)
	if n == "" {
		return r
	}
	return r.WithContext(context.WithValue(r.Context(), nonceKey{}, n))
}

// nonceOf is the nonce withNonce put in ctx, or "".
func nonceOf(ctx context.Context) string {
	n, _ := ctx.Value(nonceKey{}).(string)
	return n
}

// nonceAttr is ` nonce="n"`, or "" without a nonce.
func nonceAttr(n string) string {
	if n == "" {
		return ""
	}
	return ` nonce="` + template.HTMLEscapeString(n) + `"`
}

// nonceMark stands for the request's nonce in a navigate's layout text,
// so the text, its key and its diffs stay the same from one request to
// the next. The browser puts the reply's nonce back.
const nonceMark = "\x01"

// markNonce is text with n replaced by nonceMark, and whether it was: a
// text that holds the mark already keeps n, so no mark the browser
// fills in comes from the page's content.
func markNonce(text, n string) (string, bool) {
	if n == "" || strings.Contains(text, nonceMark) || !strings.Contains(text, n) {
		return text, false
	}
	return strings.ReplaceAll(text, n, nonceMark), true
}
