package ui

import live "github.com/liveforge/laravel-go-liveview"

// Card is a panel with a header (Title and Description, or <slot:header>),
// a <slot:action> at the header's end, its children, and a <slot:footer>.
// Flush drops the body's padding, for a Table or a list that runs edge to
// edge.
//
//	<Card title="Orders" description="Placed this week">
//	  <slot:action><Button variant="outline" size="sm">Export</Button></slot:action>
//	  …
//	</Card>
type Card struct {
	live.Component
	live.Pure
	Title       string
	Description string
	Flush       bool
	Header      live.Node
	Action      live.Node
	Children    live.Node
	Footer      live.Node
}

// HasHeader is whether the card draws a header.
func (c *Card) HasHeader() bool {
	return c.Title != "" || c.Description != "" || c.Header != "" || c.Action != ""
}
