// Package watchhook joins livelaravel to the engine's watches: it says
// which model changed, and asks how far the changes have come.
package watchhook

import (
	"context"
	"reflect"
)

var (
	// Changed is live.Changed for a type known at run time.
	Changed func(ctx context.Context, t reflect.Type, ids []any)
	// Seq counts the changes this process has heard of.
	Seq func() uint64
	// Watch says a page or component type exists, for a process that
	// serves no pages (a queue worker) and still changes what they show.
	Watch func(t reflect.Type)
	// SetBus gives such a process the app's live.Bus, so what it
	// publishes reaches the servers.
	SetBus func(bus any)
)
