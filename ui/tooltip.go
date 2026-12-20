package ui

import live "github.com/liveforge/laravel-go-liveview"

// Tooltip names or explains its child, a button or an icon, as the
// pointer rests on it or it takes focus; Escape hides it. Text is the tip,
// or <slot:content> for richer content. It is the child's description for
// screen readers too. A tooltip is for help, not for what the user must
// read: that goes on the page.
//
//	<Tooltip text="Download the invoice as PDF">
//	  <Button variant="ghost" size="icon" aria-label="Download">…</Button>
//	</Tooltip>
type Tooltip struct {
	live.Component
	Text     string
	Side     Side `json:"side" default:"top"`
	Content  live.Node
	Children live.Node
}

// Side is where a floating panel goes beside what it belongs to.
type Side string

const (
	Top    Side = "top"
	Right  Side = "right"
	Bottom Side = "bottom"
	Left   Side = "left"
)

func (Side) Values() []Side { return []Side{Top, Right, Bottom, Left} }
