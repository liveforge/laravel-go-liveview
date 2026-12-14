package live

import "context"

// Event is one event a browser sent, as middleware sees it.
type Event struct {
	// Page is the page's struct; Target the struct whose handler runs:
	// the page, or a live component in it.
	Page, Target any
	// Name is the handler, like "Save"; "$set" writes a bound field,
	// "$validate" checks a form field as the user types.
	Name string
	// Args are the event's arguments as the browser sent them.
	Args map[string]any
}

// HandlerFunc runs an event.
type HandlerFunc func(ctx context.Context, e Event) error

// chain wraps h in the middleware, the first outermost, as net/http
// middleware nests.
func chain(h HandlerFunc, mw []func(HandlerFunc) HandlerFunc) HandlerFunc {
	for i := len(mw) - 1; i >= 0; i-- {
		h = mw[i](h)
	}
	return h
}
