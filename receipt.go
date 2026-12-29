package live

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"reflect"
	"strings"
	"sync"
	"time"
)

// A form on a live page is a plain HTML form: an action, method="post"
// (a put, patch or delete one carries _method) and the CSRF token, so it
// works without JavaScript. With it, the client posts the form in the
// background, and the app's answer comes back signed: the middleware in
// front of the app's routes (Engine.Forms, or livelaravel's on the web
// routes) turns a redirect into JSON and adds a receipt, an HMAC over
// what the route answered. The page acts only on a receipt it verifies,
// so the browser can't run a form's lv-success with no post behind it,
// nor show errors the server never named.

const (
	// FormHeader names the form a background post comes from: the
	// client sets it, and the middleware signs a receipt only for a
	// request that has it.
	FormHeader = "X-Live-Form"
	// ReceiptHeader carries the signed receipt of a form's response.
	ReceiptHeader = "X-Live-Receipt"
)

// receiptAge is how long a receipt is good for.
const receiptAge = 2 * time.Minute

// Receipt is what the app answered a form's background post, signed by
// Engine.SignReceipt: who posted (the live session and form), what the
// route answered (status, redirect, flashed data), a hash of the body,
// and when. Middleware outside livelaravel fills one in to sign it.
type Receipt struct {
	Session  string         `json:"sid"`
	Form     string         `json:"form"`
	Nonce    string         `json:"n"`
	Route    string         `json:"route,omitempty"`
	Path     string         `json:"path,omitempty"`
	Status   int            `json:"status"`
	Redirect string         `json:"redirect,omitempty"`
	Flash    map[string]any `json:"flash,omitempty"`
	Body     string         `json:"body"` // hex SHA-256 of the response body
	Issued   int64          `json:"iat"`  // Unix seconds
}

// SignReceipt signs rc for the response body: it sets the nonce, the
// time and the body's hash, and returns the receipt as the client
// passes it back (ReceiptHeader).
func (e *Engine) SignReceipt(rc Receipt, body []byte) string {
	rc.Nonce = randomNonce()
	rc.Issued = time.Now().Unix()
	rc.Body = bodyHash(body)
	payload, _ := json.Marshal(rc)
	p := base64.RawURLEncoding.EncodeToString(payload)
	return p + "." + base64.RawURLEncoding.EncodeToString(e.mac(p))
}

func (e *Engine) mac(payload string) []byte {
	h := hmac.New(sha256.New, e.formKey)
	h.Write([]byte("live-receipt\x00" + payload))
	return h.Sum(nil)
}

func bodyHash(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func randomNonce() string {
	b := make([]byte, 16)
	rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

var errBadReceipt = &PublicError{Msg: "live: that form's answer couldn't be verified; reload the page"}

// verifyReceipt checks a receipt: its signature, that it is the session
// sid's (when sid isn't ""), its age, that it wasn't used before and,
// when body isn't nil, that body is what was signed. It is good once.
func (e *Engine) verifyReceipt(token string, body []byte, sid string) (*Receipt, error) {
	p, sig, ok := strings.Cut(token, ".")
	if !ok {
		return nil, errBadReceipt
	}
	got, err := base64.RawURLEncoding.DecodeString(sig)
	if err != nil || !hmac.Equal(got, e.mac(p)) {
		return nil, errBadReceipt
	}
	raw, err := base64.RawURLEncoding.DecodeString(p)
	if err != nil {
		return nil, errBadReceipt
	}
	var rc Receipt
	if err := json.Unmarshal(raw, &rc); err != nil {
		return nil, errBadReceipt
	}
	issued := time.Unix(rc.Issued, 0)
	switch {
	case sid != "" && rc.Session != sid:
		return nil, errBadReceipt
	case time.Since(issued) > receiptAge || time.Until(issued) > time.Minute:
		return nil, &PublicError{Msg: "live: that form's answer came too late; send it again"}
	case body != nil && bodyHash(body) != rc.Body:
		return nil, errBadReceipt
	case !e.nonces.use(rc.Nonce, issued):
		return nil, errBadReceipt
	}
	return &rc, nil
}

// nonceSet remembers the receipts used, until they are too old to pass.
type nonceSet struct {
	mu   sync.Mutex
	used map[string]time.Time
	last time.Time
}

func (n *nonceSet) use(nonce string, issued time.Time) bool {
	n.mu.Lock()
	defer n.mu.Unlock()
	now := time.Now()
	if n.used == nil {
		n.used = map[string]time.Time{}
	}
	if now.Sub(n.last) > receiptAge {
		for k, at := range n.used {
			if now.Sub(at) > receiptAge+time.Minute {
				delete(n.used, k)
			}
		}
		n.last = now
	}
	if _, ok := n.used[nonce]; ok || nonce == "" {
		return false
	}
	n.used[nonce] = issued
	return true
}

// Response is what a form's route answered, from its verified receipt:
// what a form's lv-success and lv-error handlers may take.
//
//	func (p *Orders) Saved(ctx context.Context, res live.Response) error {
//		var created struct{ ID int64 }
//		if res.JSON(&created) == nil {
//			return p.Open(ctx, created.ID)
//		}
//		return nil
//	}
type Response struct {
	Status   int
	Route    string // the route's name, "" when it has none
	Redirect string // where the route redirected, "" when it didn't
	// Errors are a 422's failing fields.
	Errors FormErrors
	flash  map[string]any
	body   []byte
}

// Flash is the value the route flashed under key (with("status", …)),
// nil when it flashed none.
func (r Response) Flash(key string) any { return r.flash[key] }

// Body is the response's body: JSON for a route that answered with
// some, {"redirect": …} for a redirect.
func (r Response) Body() []byte { return r.body }

// JSON decodes the body into v.
func (r Response) JSON(v any) error { return json.Unmarshal(r.body, v) }

var responseType = reflect.TypeFor[Response]()

// FormFlash is what the form that brought the page here flashed (a
// route's back()->with("status", …)), from its verified receipt;
// livelaravel's session helper reads it first. It stays until the page
// moves again.
func FormFlash(ctx context.Context, key string) (any, bool) {
	s, _ := ctx.Value(sessionKey{}).(*Session)
	if s == nil || s.flash == nil {
		return nil, false
	}
	v, ok := s.flash[key]
	if ok {
		if s.flashRead == nil {
			s.flashRead = map[string]bool{}
		}
		s.flashRead[key] = true
	}
	return v, ok
}

// pageFlash is the flash of the receipt a navigate carries, verified:
// the form whose redirect brought the browser here. Nil without one.
func (e *Engine) pageFlash(r *http.Request) map[string]any {
	token := r.Header.Get(ReceiptHeader)
	if token == "" || r.Header.Get("X-Live-Navigate") == "" {
		return nil
	}
	rc, err := e.verifyReceipt(token, nil, r.Header.Get("X-Live-Session"))
	if err != nil || rc.Flash == nil {
		return nil
	}
	return rc.Flash
}

// Forms is the middleware that signs what the app's routes answer a
// live form's background post, for an app outside livelaravel (which
// installs its own on the web routes): a redirect becomes
// {"redirect": url}, and the response gets a receipt. Requests that
// aren't a live form's pass through untouched.
//
//	http.ListenAndServe(":8080", lv.Forms(mux))
func (e *Engine) Forms(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		form := r.Header.Get(FormHeader)
		if form == "" {
			next.ServeHTTP(w, r)
			return
		}
		rec := &formRecorder{header: http.Header{}}
		next.ServeHTTP(rec, r)
		status := rec.status
		if status == 0 {
			status = http.StatusOK
		}
		rc := Receipt{Session: r.Header.Get("X-Live-Session"), Form: form, Path: r.URL.Path, Status: status}
		body := rec.body.Bytes()
		if loc := rec.header.Get("Location"); status >= 300 && status < 400 && loc != "" {
			rc.Redirect, rc.Status = loc, http.StatusOK
			rec.header.Del("Location")
			rec.header.Set("Content-Type", "application/json")
			body, _ = json.Marshal(map[string]string{"redirect": loc})
			status = http.StatusOK
		}
		rec.header.Del("Content-Length")
		rec.header.Set(ReceiptHeader, e.SignReceipt(rc, body))
		for k, v := range rec.header {
			w.Header()[k] = v
		}
		w.WriteHeader(status)
		w.Write(body)
	})
}

type formRecorder struct {
	header http.Header
	status int
	body   bytes.Buffer
}

func (r *formRecorder) Header() http.Header { return r.header }
func (r *formRecorder) Write(b []byte) (int, error) {
	if r.status == 0 {
		r.status = http.StatusOK
	}
	return r.body.Write(b)
}
func (r *formRecorder) WriteHeader(status int) {
	if r.status == 0 {
		r.status = status
	}
}

// formKeyOf is the key receipts are signed with: Config.FormKey, else
// one made for this process (enough while one process serves the app).
func formKeyOf(cfg Config) []byte {
	if len(cfg.FormKey) > 0 {
		return cfg.FormKey
	}
	b := make([]byte, 32)
	rand.Read(b)
	return b
}

// formMessage is the message of a failed form response: its JSON
// "message", else the status's text.
func formMessage(status int, body []byte) string {
	var m struct {
		Message string `json:"message"`
	}
	if json.Unmarshal(body, &m) == nil && m.Message != "" {
		return m.Message
	}
	if t := http.StatusText(status); t != "" {
		return fmt.Sprintf("%d %s", status, t)
	}
	return fmt.Sprint(status)
}

// formFieldErrors are a 422 body's errors: {"errors": {field: [msgs]}}.
func formFieldErrors(body []byte) (FormErrors, error) {
	var m struct {
		Errors map[string]any `json:"errors"`
	}
	if err := json.Unmarshal(body, &m); err != nil {
		return nil, errors.New("live: a 422 without JSON errors")
	}
	out := FormErrors{}
	for k, v := range m.Errors {
		switch x := v.(type) {
		case []any:
			for _, s := range x {
				out[k] = append(out[k], fmt.Sprint(s))
			}
		case string:
			out[k] = []string{x}
		}
	}
	return out, nil
}
