package livelaravel

import (
	"context"

	live "github.com/liveforge/laravel-go-liveview"
	"go.laravel.com/auth"
	"go.laravel.com/view"
)

// Guarded is a live page or component that needs a permission to load
// (its Mount, Update and HandleParams) and for its every event, as a
// route behind a permission middleware does:
//
//	func (*OrderRefunds) Permission() string { return "orders.refund" }
//
// The page route's middleware still run first. Then the signed-in user's
// Can(string) bool, the check {{if can "orders.refund"}} makes, decides;
// without the permission the load or the event is refused with the
// framework's 403, "This action is unauthorized.", and no hook or handler
// runs. A component without those hooks still draws, for its events alone
// are guarded; what a data method of it returns isn't.
type Guarded interface {
	Permission() string
}

// GuardedBy is a live page or component whose events (not its Mount,
// which the list may follow) need every
// permission Permissions names, which may follow its state:
//
//	func (c *DocumentRemoval) Permissions(ctx context.Context) ([]string, error) {
//		if c.Kind == "certificate" {
//			return []string{"certificates.delete"}, nil
//		}
//		return []string{"attachments.remove", "certificates.delete"}, nil
//	}
//
// It runs on the instance the event is for, before the handler, so it may
// read the fields the server sets (props, what Mount loaded) and look
// things up through ctx. A condition must not read a live.State or a field
// tagged live:"client": the browser writes those. An error stops the
// event; an empty list asks for nothing. A type that is also Guarded
// needs both.
type GuardedBy interface {
	Permissions(ctx context.Context) ([]string, error)
}

// permissions is the event middleware New puts first: it refuses an event
// on a Guarded or GuardedBy page or component the user may not use.
func permissions(next live.HandlerFunc) live.HandlerFunc {
	return func(ctx context.Context, e live.Event) error {
		var needs []string
		if g, ok := e.Target.(Guarded); ok {
			needs = append(needs, g.Permission())
		}
		if g, ok := e.Target.(GuardedBy); ok {
			more, err := g.Permissions(ctx)
			if err != nil {
				return err
			}
			needs = append(needs, more...)
		}
		if err := userMay(ctx, needs); err != nil {
			return err
		}
		return next(ctx, e)
	}
}

// guardLoad is the engine's Config.Guard: a Guarded page or component
// loads nothing for a user without its permission. A GuardedBy's list may
// follow what Mount loads, so it guards the events alone.
func guardLoad(ctx context.Context, target any) error {
	if g, ok := target.(Guarded); ok {
		return userMay(ctx, []string{g.Permission()})
	}
	return nil
}

// userMay is the framework's 403 unless the signed-in user has every
// permission in needs.
func userMay(ctx context.Context, needs []string) error {
	if len(needs) == 0 {
		return nil
	}
	var user any
	if f, ok := view.Funcs(ctx)["user"].(func() any); ok {
		user = f()
	}
	for _, name := range needs {
		allowed, err := userCan(user, name)
		if err != nil {
			return err
		}
		if err := auth.Allow(allowed); err != nil {
			return err
		}
	}
	return nil
}
