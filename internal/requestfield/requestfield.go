// Package requestfield bridges the adapter and the engine without a
// framework dependency or a package initialization order requirement.
package requestfield

import "reflect"

// Key carries the adapter's *web.Request for the current operation.
type Key struct{}

// Is recognizes the exact named type, even when an app registers its
// components before the Laravel adapter initializes.
func Is(t reflect.Type) bool {
	return t.Kind() == reflect.Pointer && t.Name() == "" && t.Elem().PkgPath() == "go.laravel.com/web" && t.Elem().Name() == "Request"
}
