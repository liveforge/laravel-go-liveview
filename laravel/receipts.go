package livelaravel

import (
	"cmp"
	"crypto/sha256"
	"encoding/json"
	"net/http"

	live "github.com/liveforge/laravel-go-liveview"
	"go.laravel.com/session"
	"go.laravel.com/web"
)

// A live form posts in the background with X-Live-Form. Its route runs
// as for any request (middleware, uploads, rate limits, logs); this
// middleware, on the web routes, then signs what it answered: a
// redirect becomes {"redirect": url}, so the browser doesn't follow it
// unseen, and what the route flashed (back()->with("status", …)) moves
// into the receipt, shown with this answer rather than on a later page
// load. The page acts on the receipt only once it verifies it.
func (p *Package) formReceipt(r *web.Request, next web.Next) *web.Response {
	form := r.Header.Get(live.FormHeader)
	res := next(r)
	if form == "" || p.engine == nil || res == nil {
		return res
	}
	if res.Header == nil {
		res.Header = http.Header{}
	}
	rc := live.Receipt{Session: r.Header.Get("X-Live-Session"), Form: form, Route: r.Route().Name,
		Path: r.URL.Path, Status: cmp.Or(res.Status, http.StatusOK)}
	if loc := res.Header.Get("Location"); rc.Status >= 300 && rc.Status < 400 && loc != "" {
		rc.Redirect, rc.Status = loc, http.StatusOK
		res.Status = http.StatusOK
		res.Header.Del("Location")
		res.Header.Set("Content-Type", "application/json")
		res.Body, _ = json.Marshal(map[string]string{"redirect": loc})
	}
	if r.HasSession() {
		rc.Flash = flashed(r.Session(), true)
	}
	res.Header.Set(live.ReceiptHeader, p.engine.SignReceipt(rc, res.Body))
	return res
}

// flashed is what this request flashed for the next one, taken out of the
// session when take is set: old input and error bags stay, for a page
// load to read.
func flashed(s *session.Session, take bool) map[string]any {
	var payload struct {
		FlashNew []string `json:"flash_new"`
	}
	if json.Unmarshal(s.Encode(), &payload) != nil {
		return nil
	}
	var out map[string]any
	for _, k := range payload.FlashNew {
		if k == "_old_input" || k == "errors" {
			continue
		}
		if out == nil {
			out = map[string]any{}
		}
		out[k] = s.Get(k)
		if take {
			s.Forget(k)
		}
	}
	return out
}

// formKey is the key live forms' receipts are signed with: derived from
// the app's APP_KEY, so every process of the app signs alike.
func formKey(appKey string) []byte {
	if appKey == "" {
		return nil
	}
	sum := sha256.Sum256([]byte("liveview forms\x00" + appKey))
	return sum[:]
}
