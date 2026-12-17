package livelaravel

import (
	"context"

	live "github.com/liveforge/laravel-go-liveview"
	"go.laravel.com/auth"
	"go.laravel.com/view"
)

// Guarded is a live page or component whose every event needs a
// permission, as a route behind a permission middleware does:
//
//	func (*OrderRefunds) Permission() string { return "orders.refund" }
//
// The page route's middleware still run first. Then the signed-in user's
// Can(string) bool, the check {{if can "orders.refund"}} makes, decides;
// without the permission the event is refused with the framework's 403,
// "This action is unauthorized.", and the handler doesn't run.
type Guarded interface {
	Permission() string
}

// permissions is the event middleware New puts first: it refuses an event
// on a Guarded page or component the user may not use.
func permissions(next live.HandlerFunc) live.HandlerFunc {
	return func(ctx context.Context, e live.Event) error {
		g, ok := e.Target.(Guarded)
		if !ok {
			return next(ctx, e)
		}
		var user any
		if f, ok := view.Funcs(ctx)["user"].(func() any); ok {
			user = f()
		}
		allowed, err := userCan(user, g.Permission())
		if err != nil {
			return err
		}
		if err := auth.Allow(allowed); err != nil {
			return err
		}
		return next(ctx, e)
	}
}
