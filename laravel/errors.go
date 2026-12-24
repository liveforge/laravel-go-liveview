package livelaravel

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"runtime"
	"strconv"
	"strings"

	live "github.com/liveforge/laravel-go-liveview"
	"go.laravel.com/config"
	"go.laravel.com/web"
)

// Errors show as the framework shows them. A failed event, patch,
// Connected or push is reported through the app (its log, its
// Errors.Report) and answers with the framework's visitor text
// (web.PublicMessage) and status (web.StatusOf). The browser shows it
// in a toast, or, for an error that has its own page, the framework's
// page over the live page: the debug page for a server error in debug
// mode, the app's errors/403 view for a 403 and the like. An error that
// redirects (a web.Responder answering with one) sends the browser on.
// A page whose first render fails answers with the framework's error
// response, as any handler's failure does.

// transportKey holds the transport's framework request (the POST, the
// websocket's upgrade): the app's own, whose kernel reports errors.
type transportKey struct{}

// pageFailKey holds where a page's failed first render leaves its error.
type pageFailKey struct{}

// failure is the engine's Config.Failure.
func (p *Package) failure(ctx context.Context, err error) live.Failure {
	in := Request(ctx) // the message's request through the route
	from, _ := ctx.Value(transportKey{}).(*web.Request)
	if in == nil {
		in = from
	}
	if from == nil {
		from = in
	}
	var pe *live.PublicError
	if errors.As(err, &pe) {
		return live.Failure{Message: pe.Msg, Status: http.StatusBadRequest}
	}
	if in == nil {
		return live.Failure{Message: "Server Error", Status: web.StatusOf(err)}
	}
	if to := redirectOf(in, err); to != "" {
		return live.Failure{Visit: to, Status: http.StatusFound}
	}
	err = framed(err)
	from.Report(err)
	status := web.StatusOf(err)
	return live.Failure{
		Message: web.PublicMessage(in, err),
		Status:  status,
		Page:    hasPage(status, config.From(in).App.Debug),
	}
}

// hasPage reports whether an error of status shows its page over the
// live page: a server error in debug mode, and a 4xx a form can't fix
// (403, 404, 419), as a page load would show it.
func hasPage(status int, debug bool) bool {
	switch {
	case status >= 500:
		return debug
	case status == http.StatusBadRequest, status == http.StatusConflict,
		status == http.StatusUnprocessableEntity, status == http.StatusTooManyRequests:
		return false
	}
	return status >= 400
}

// redirectOf is where an error that answers with a redirect sends the
// browser, or "".
func redirectOf(r *web.Request, err error) string {
	var rs web.Responder
	if !errors.As(err, &rs) {
		return ""
	}
	res := rs.Respond(r)
	if res == nil || res.Status < 300 || res.Status >= 400 {
		return ""
	}
	return res.Header.Get("Location")
}

// framed is err as the framework's debug page shows where the app's
// code failed: the stack of a panic, or, for an error the app's method
// returned, that method. The page's caller location would otherwise be
// livelaravel's own call to web.Fail.
func framed(err error) error {
	var wp *web.PanicError
	if errors.As(err, &wp) {
		return err
	}
	var ps interface{ PanicStack() []byte }
	if errors.As(err, &ps) {
		return &web.PanicError{Value: err, Stack: ps.PanicStack()}
	}
	if stack := appStack(err); stack != nil {
		return &liveError{err: err, stack: &web.PanicError{Stack: stack}}
	}
	if templateAt.MatchString(err.Error()) || fileAt.MatchString(err.Error()) {
		// The debug page shows the template's line (debugSource), not
		// livelaravel's call to web.Fail.
		return &liveError{err: err, stack: &web.PanicError{}}
	}
	return err
}

// liveError is an error the app's code returned, with its stack for the
// debug page. It reads as the app's error; the framework finds the
// stack as a *web.PanicError, the one error whose stack it shows.
type liveError struct {
	err   error
	stack *web.PanicError
}

func (e *liveError) Error() string { return e.err.Error() }
func (e *liveError) Unwrap() error { return e.err }

// As finds the stack.
func (e *liveError) As(target any) bool {
	if p, ok := target.(**web.PanicError); ok {
		*p = e.stack
		return true
	}
	return false
}

// appStack is where the app's code failed with err, as a Go stack
// reads, or nil when err doesn't say: the live engine's errors answer
// Callers with the method that returned them.
func appStack(err error) []byte {
	var at interface{ Callers() []uintptr }
	if !errors.As(err, &at) || len(at.Callers()) == 0 {
		return nil
	}
	var b bytes.Buffer
	frames := runtime.CallersFrames(at.Callers())
	for {
		f, more := frames.Next()
		if f.File != "" && !strings.HasPrefix(f.Function, "runtime.") {
			fmt.Fprintf(&b, "%s(...)\n\t%s:%d\n", f.Function, f.File, f.Line)
		}
		if !more {
			break
		}
	}
	return b.Bytes()
}

// errorPage serves Prefix/s/{id}/error/{n}: the error of a failed live
// callback, rendered by the framework as a page load's would be. The
// error was reported when it happened, so this render doesn't log it
// again.
func (p *Package) errorPage(r *web.Request) *web.Response {
	n, _ := strconv.Atoi(r.PathValue("n"))
	hr := r.WithContext(context.WithValue(r.Context(), requestKey{}, r)).Request
	err := p.engine.Failed(hr, r.PathValue("id"), n)
	if err == nil {
		return web.Abort(http.StatusNotFound)
	}
	shown := fmt.Errorf("%w", framed(err))
	if web.StatusOf(shown) >= 500 { // only a server error is reported
		p.shown.Store(shown, true)
	}
	return web.Fail(shown).WithHeader("Cache-Control", "no-store")
}

// reported is the app's Errors.Ignore for an error page's error, which
// was reported when its callback failed.
func (p *Package) reported(err error) bool {
	_, ok := p.shown.LoadAndDelete(err)
	return ok
}

// pageError is the engine's Config.PageError: it leaves the error for
// pageHandler, which answers with the framework's error response.
func pageError(w http.ResponseWriter, r *http.Request, err error) {
	if at, ok := r.Context().Value(pageFailKey{}).(*error); ok {
		*at = err
		return
	}
	http.Error(w, "Server Error", web.StatusOf(err))
}

// buffered is a page's response, kept to send once the page rendered.
type buffered struct {
	header http.Header
	status int
	body   bytes.Buffer
}

func (b *buffered) Header() http.Header { return b.header }
func (b *buffered) Write(p []byte) (int, error) {
	if b.status == 0 {
		b.status = http.StatusOK
	}
	return b.body.Write(p)
}
func (b *buffered) WriteHeader(status int) {
	if b.status == 0 {
		b.status = status
	}
}

// ServeHTTP sends the kept response.
func (b *buffered) ServeHTTP(w http.ResponseWriter, _ *http.Request) {
	for k, v := range b.header {
		w.Header()[k] = v
	}
	w.WriteHeader(max(b.status, http.StatusOK))
	_, _ = w.Write(b.body.Bytes())
}
