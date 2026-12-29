package live

import (
	"context"
	"errors"
	"reflect"

	"github.com/liveforge/laravel-go-liveview/internal/requestfield"
)

// Answer is what a handler's framework response asks of the live page.
type Answer struct {
	// Location is where a redirect goes, without scheme and host when it
	// is the app's own; "" stays, with nothing else to do.
	Location string
	// Shown, if any, runs once the page was drawn again in the same
	// event, so what the response flashed isn't shown twice.
	Shown func()
	// Flash, if any, is what the response flashed, for the templates to
	// draw (livelaravel's session helper) until the page's next event. A
	// "status" none of them draws shows as a toast.
	Flash map[string]any
}

type plainPostKey struct{}

// answerOf reports whether a handler's result is the framework's response.
func answerOf(mt reflect.Type) bool {
	return mt.NumOut() == 1 && requestfield.IsResponse(mt.Out(0))
}

// answer does what a handler's response says; s.mu is held.
func (s *Session) answer(ctx context.Context, res any) error {
	if s.e.cfg.Answer == nil {
		return errors.New("live: a handler answered with a *web.Response, which only a page served with livelaravel can")
	}
	a, err := s.e.cfg.Answer(ctx, res)
	if err != nil || a.Location == "" {
		return err
	}
	if s.req != nil {
		if u, err := s.req.URL.Parse(a.Location); err == nil && u.Host == s.req.URL.Host && u.Fragment == "" && u.RequestURI() == s.req.URL.RequestURI() {
			s.again = append(s.again, a)
			return nil
		}
	}
	s.js = append(s.js, Command{Op: "patch", Arg: a.Location})
	return nil
}

// refresh runs the page's HandleParams again at its address; s.mu is held.
func (s *Session) refresh(ctx context.Context) error {
	ctx = bindRequest(context.WithValue(ctx, componentKey{}, ""))
	injectRequest(ctx, s.page)
	s.layout.stale = true
	s.dropLoaded()
	s.fieldsAt = loadsAt(ctx)
	return callHook(reflect.ValueOf(s.page), "HandleParams", ctx, s.req.Clone(ctx))
}

// takeAgain gives the templates what the answers that stay on the page
// flashed; s.mu is held.
func (s *Session) takeAgain(ctx context.Context) {
	if ctx.Value(plainPostKey{}) != nil {
		return // the page load after this reads the session
	}
	for _, a := range s.again {
		if len(a.Flash) > 0 {
			s.flash, s.shownFlash, s.flashRead = a.Flash, true, nil
		}
	}
}

// sayStatus shows, as a toast, the status a web.Back() flashed and no
// template drew, so "Saved" is never lost.
func (s *Session) sayStatus(ctx context.Context) {
	if len(s.again) == 0 || !s.shownFlash || s.flashRead["status"] || ctx.Value(plainPostKey{}) != nil {
		return
	}
	if text, ok := s.flash["status"].(string); ok && text != "" {
		s.js = append(s.js, Command{Op: "flash", Arg: map[string]string{"kind": "success", "text": text}})
	}
}

// shown tells the answers whose page was drawn again so.
func (s *Session) shown(ctx context.Context) {
	if ctx.Value(plainPostKey{}) != nil {
		return // the browser loads the page after this
	}
	for _, a := range s.again {
		if a.Shown != nil {
			a.Shown()
		}
	}
}
