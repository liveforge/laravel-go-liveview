package ui

import (
	"html/template"

	live "github.com/liveforge/laravel-go-liveview"

	"github.com/liveforge/laravel-go-liveview/ui/internal/icon"
)

// Empty is what a list or page shows when it has nothing: an icon, a
// title, a line on why, and its children as the actions that fix it.
//
//	<Empty title="No orders yet" description="Orders appear here once customers check out.">
//	  <Button>Add a product</Button>
//	</Empty>
type Empty struct {
	live.Component
	live.Pure
	Title       string
	Description string
	// Icon replaces the default inbox.
	Icon     live.Node
	Children live.Node
}

// Inbox is the icon shown when none is given.
func (e *Empty) Inbox() template.HTML { return icon.SVG("inbox", "") }
