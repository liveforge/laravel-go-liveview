// Package requestfield bridges the adapter and the engine without a
// framework dependency or a package initialization order requirement.
package requestfield

import (
	"context"
	"reflect"
)

// Key carries the adapter's *web.Request for the current operation.
type Key struct{}

// Is recognizes the exact named type, even when an app registers its
// components before the Laravel adapter initializes.
func Is(t reflect.Type) bool { return isWeb(t, "Request") }

// IsResponse recognizes *web.Response.
func IsResponse(t reflect.Type) bool { return isWeb(t, "Response") }

func isWeb(t reflect.Type, name string) bool {
	return t.Kind() == reflect.Pointer && t.Name() == "" && t.Elem().PkgPath() == "go.laravel.com/web" && t.Elem().Name() == name
}

// WithContext is req, a *web.Request, carrying ctx.
func WithContext(req any, ctx context.Context) any {
	if !Is(reflect.TypeOf(req)) {
		return req
	}
	return reflect.ValueOf(req).MethodByName("WithContext").Call([]reflect.Value{reflect.ValueOf(ctx)})[0].Interface()
}
