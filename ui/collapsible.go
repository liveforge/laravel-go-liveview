package ui

import (
	"context"
	"html/template"

	live "github.com/liveforge/laravel-go-liveview"

	"github.com/liveforge/laravel-go-liveview/ui/internal/icon"
)

// Collapsible shows and hides its children under a trigger: the Title,
// or <slot:trigger> for richer content. It is the browser's <details>, so
// it opens without JavaScript and the browser's find-in-page opens it.
// Open opens it: a plain value from the server, or a live.State[bool]
// (:open="ShowShipping", or a page script's ref) that the user's opening
// and closing writes. What the user opened stays open while the page
// updates. @toggle runs the caller's handler, with whether it is now
// open, when the user opens or closes it.
//
//	<Collapsible title="Shipping details">…</Collapsible>
//	<Collapsible title="History" :open="ShowHistory" @toggle="LoadHistory">…</Collapsible>
type Collapsible struct {
	live.LiveComponent
	Title    string
	Open     live.State[bool] `json:"open"`
	Trigger  live.Node
	Children live.Node
}

// Toggle is the script's when the user opens or closes it and the caller
// has @toggle: it writes Open, and emits "toggle" with it.
func (c *Collapsible) Toggle(ctx context.Context, v struct {
	Open bool `json:"open"`
}) error {
	c.Open.Set(v.Open)
	return live.Emit(ctx, "toggle", v.Open)
}

// Chevron turns as the collapsible opens.
func (c *Collapsible) Chevron() template.HTML {
	return icon.SVG("chevron-down", "lu-collapsible-chevron")
}
