package live

import (
	"context"
	"errors"
	"html/template"
	"net/http"
	"strconv"
)

// Failures. A callback that fails answers with its error's visitor-safe
// text and status, which the browser shows in a toast, or with the
// address of the error's page, shown over the live page: in development
// the debug page, behind livelaravel the framework's error page (its
// debug page in debug mode, the app's errors/403 view for a 403). An
// error that redirects sends the browser on. Config.Failure decides
// which; the session keeps the last few errors for their pages.

// keptFailures is how many errors a session keeps for their pages.
const keptFailures = 8

// fail is the patch of a callback that failed with err; js are the
// commands it pushed before failing.
func (s *Session) fail(ctx context.Context, err error, js []Command) Patch {
	f := s.e.failure(ctx, err)
	p := Patch{Error: f.Message, Status: f.Status, JS: js}
	if f.Visit != "" {
		p.Error = ""
		p.JS = append(p.JS, Command{Op: "navigate", Arg: f.Visit})
		return p
	}
	if f.Page {
		p.Page = s.e.cfg.Prefix + "/s/" + s.id + "/error/" + strconv.Itoa(s.keepFailure(s.e.placed(err)))
	}
	return p
}

// caughtError reports err, which a render caught and showed in its
// place (a <Suspense>'s error slot), as a failed callback's is
// reported; when the error has a page (the debug page in development),
// the next patch opens it over the live page.
func (s *Session) caughtError(ctx context.Context, err error) {
	f := s.e.failure(ctx, err)
	if !f.Page {
		return
	}
	page := s.e.cfg.Prefix + "/s/" + s.id + "/error/" + strconv.Itoa(s.keepFailure(s.e.placed(err)))
	s.failMu.Lock()
	if s.caught == "" {
		s.caught, s.caughtStatus = page, f.Status
	}
	s.failMu.Unlock()
}

// failure is how err shows: Config.Failure's answer, or the engine's own.
func (e *Engine) failure(ctx context.Context, err error) Failure {
	err = e.placed(err)
	if e.cfg.Failure != nil {
		f := e.cfg.Failure(ctx, err)
		if f.Message == "" && f.Visit == "" {
			f.Message = "Something went wrong."
		}
		return f
	}
	status := statusOf(err)
	return Failure{Message: e.errorText(err), Status: status, Page: e.cfg.Dev && status >= 500}
}

// keepFailure keeps err for its page and returns its number.
func (s *Session) keepFailure(err error) int {
	s.failMu.Lock()
	defer s.failMu.Unlock()
	if s.failures == nil {
		s.failures = map[int]error{}
	}
	s.failN++
	s.failures[s.failN] = err
	delete(s.failures, s.failN-keptFailures)
	return s.failN
}

// Failed is the error a page at Prefix/s/{id}/error/{n} shows: the
// error of a failed callback of session id, when r comes from its
// owner; nil when the session or the error is gone.
func (e *Engine) Failed(r *http.Request, id string, n int) error {
	s := e.heldSession(id, r)
	if s == nil {
		return nil
	}
	s.failMu.Lock()
	defer s.failMu.Unlock()
	return s.failures[n]
}

// serveError serves the engine's own error page, in development only:
// the error, what it wraps and a panic's stack.
func (e *Engine) serveError(w http.ResponseWriter, r *http.Request) {
	n, _ := strconv.Atoi(r.PathValue("n"))
	err := e.Failed(r, r.PathValue("id"), n)
	if err == nil || !e.cfg.Dev {
		http.NotFound(w, r)
		return
	}
	page := struct {
		Status int
		Text   string
		At     string
		Causes []string
		Stack  string
		Nonce  string
	}{Status: statusOf(err), Text: err.Error(), Nonce: nonceOf(e.withNonce(r).Context())}
	if f, ok := Frame(err); ok {
		page.At = f.File + ":" + strconv.Itoa(f.Line)
	}
	prev := page.Text
	for c := errors.Unwrap(err); c != nil; c = errors.Unwrap(c) {
		if m := c.Error(); m != prev {
			page.Causes = append(page.Causes, m)
			prev = m
		}
	}
	var p *panicError
	if errors.As(err, &p) {
		page.Stack = string(p.stack)
	}
	e.securePage(w)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(page.Status)
	_ = errorPage.Execute(w, page)
}

var errorPage = template.Must(template.New("error").Parse(`<!DOCTYPE html>
<html lang="en"><head><meta charset="utf-8"><title>{{.Status}} {{.Text}}</title>
<style{{with .Nonce}} nonce="{{.}}"{{end}}>body{margin:0;padding:2rem;font:14px/1.5 ui-sans-serif,system-ui,sans-serif;color:#111;background:#fff}h1{font-size:1.25rem;margin:0 0 1rem;color:#b91c1c}li{margin:.25rem 0}pre{background:#f4f4f5;padding:1rem;overflow:auto;font:12px/1.5 ui-monospace,monospace}</style>
</head><body><h1>{{.Text}}</h1>{{with .At}}<p><code>{{.}}</code></p>{{end}}{{with .Causes}}<ul>{{range .}}<li>{{.}}</li>{{end}}</ul>{{end}}{{with .Stack}}<pre>{{.}}</pre>{{end}}</body></html>
`))
