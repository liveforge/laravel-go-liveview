package livelaravel

import (
	"context"
	"fmt"
	"net/http"
	"net/url"

	live "github.com/liveforge/laravel-go-liveview"
	"go.laravel.com/web"
)

// answer is the engine's Config.Answer: a live handler's response, read
// as the framework would send it.
func (p *Package) answer(ctx context.Context, v any) (live.Answer, error) {
	res, ok := v.(*web.Response)
	if !ok || res == nil {
		return live.Answer{}, nil
	}
	if err := res.Cause(); err != nil {
		return live.Answer{}, err
	}
	r := Request(ctx)
	if r == nil {
		return live.Answer{}, fmt.Errorf("livelaravel: a live handler answered with a response outside a request")
	}
	if len(res.Cookies()) > 0 {
		return live.Answer{}, fmt.Errorf("livelaravel: a live event can't set cookies: post the form to a route that does")
	}
	// Back is the page the event came from, whatever the transport's
	// Referer says.
	at := r.FullURL()
	hr := r.Request.Clone(r.Context())
	hr.Header.Set("Referer", at)
	res = web.Handler(func(*web.Request) *web.Response { return res }).Respond(r.WithHTTP(hr))
	if err := res.Cause(); err != nil {
		return live.Answer{}, err
	}
	to := res.Header.Get("Location")
	switch {
	case res.Status >= 300 && res.Status < 400 && to != "":
		a := live.Answer{Location: ownAddress(at, to)}
		if r.HasSession() {
			a.Shown = r.Session().AgeFlash
			a.Flash = flashed(r.Session(), false)
		}
		return a, nil
	case res.Status == http.StatusNoContent:
		return live.Answer{}, nil
	}
	return live.Answer{}, fmt.Errorf("livelaravel: a live event can't answer with content (%d %s): return a redirect, web.Back, web.Invalid or web.Fail, and link to a route for a file or a page", res.Status, res.Header.Get("Content-Type"))
}

// ownAddress is to without scheme and host when it is on at's host.
func ownAddress(at, to string) string {
	a, err := url.Parse(at)
	if err != nil {
		return to
	}
	u, err := url.Parse(to)
	if err != nil || u.Host == "" || u.Host != a.Host {
		return to
	}
	u.Scheme, u.Host, u.User = "", "", nil
	if u.Path == "" {
		u.Path = "/"
	}
	return u.String()
}
