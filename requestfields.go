package live

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"reflect"
	"sync"

	"github.com/liveforge/laravel-go-liveview/internal/requestfield"
)

type addressKey struct{}

type dependencyFields struct {
	urls, requests []int
	err            error
}

var dependencyCache sync.Map

// injectedField is a field the engine fills, or reads as a Watch: no
// prop, and never the browser's.
func injectedField(f reflect.StructField) bool {
	return f.IsExported() && (isWatch(f.Type) || f.Type == pureT || f.Tag.Get("live") != "-" && (f.Type == urlType || requestfield.Is(f.Type)))
}

func dependencies(t reflect.Type) dependencyFields {
	if t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	if t.Kind() != reflect.Struct {
		return dependencyFields{}
	}
	if v, ok := dependencyCache.Load(t); ok {
		return v.(dependencyFields)
	}
	var d dependencyFields
	for i := 0; i < t.NumField(); i++ {
		f := t.Field(i)
		if !injectedField(f) || isWatch(f.Type) || f.Type == pureT {
			continue
		}
		if f.Tag.Get("live") != "" || f.Tag.Get("default") != "" {
			d.err = fmt.Errorf("live: %s.%s is injected and cannot be bound or given a default; use live:\"-\" to keep it application-owned", t.Name(), f.Name)
			break
		}
		if f.Type == urlType {
			d.urls = append(d.urls, i)
		} else {
			d.requests = append(d.requests, i)
		}
	}
	dependencyCache.Store(t, d)
	return d
}

// An injected address belongs to one field for one operation. The live
// session is the only authority for navigation.
func injectFields(ctx context.Context, v reflect.Value, u *url.URL) {
	d := dependencies(v.Type())
	for _, i := range d.urls {
		f := v.Elem().Field(i)
		if u == nil {
			f.SetZero()
			continue
		}
		snapshot := *u
		f.Set(reflect.ValueOf(&snapshot))
	}
	for _, i := range d.requests {
		f := v.Elem().Field(i)
		f.SetZero()
		if ctx != nil {
			if req := ctx.Value(requestfield.Key{}); req != nil {
				f.Set(reflect.ValueOf(req))
			}
		}
	}
}

// bindRequest makes ctx's request carry ctx itself, so the live session
// is reached through either.
func bindRequest(ctx context.Context) context.Context {
	req := ctx.Value(requestfield.Key{})
	if req == nil {
		return ctx
	}
	return context.WithValue(ctx, requestfield.Key{}, requestfield.WithContext(req, ctx))
}

// injectRequest gives target's request fields ctx's request.
func injectRequest(ctx context.Context, target any) {
	v := reflect.ValueOf(target)
	req := ctx.Value(requestfield.Key{})
	if req == nil {
		return
	}
	for _, i := range dependencies(v.Type()).requests {
		v.Elem().Field(i).Set(reflect.ValueOf(req))
	}
}

func (s *Session) refreshFields(ctx context.Context, u *url.URL) {
	injectFields(ctx, reflect.ValueOf(s.page), u)
	for _, en := range s.comps {
		injectFields(ctx, en.inst, u)
	}
}

// Release request references before unlocking, including on errors. Keep
// a clean address snapshot even if the handler edited its own copy.
func (s *Session) finishFields() {
	var u *url.URL
	if s.req != nil {
		u = s.req.URL
	}
	s.refreshFields(nil, u)
}

func (s *Session) renderContext(ctx context.Context) context.Context {
	if s.req == nil {
		return ctx
	}
	s.refreshFields(ctx, s.req.URL)
	return context.WithValue(s.e.injecting(ctx), addressKey{}, s.req.URL)
}

// pageRequest keeps only what the session needs to resolve addresses.
// In particular, do not retain the request body, headers or middleware context.
func pageRequest(r *http.Request) *http.Request {
	u := *r.URL
	return &http.Request{URL: &u, Host: r.Host, RequestURI: r.RequestURI, Method: r.Method}
}
