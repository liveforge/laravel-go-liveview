package layout

import (
	live "github.com/liveforge/laravel-go-liveview"

	_ "github.com/liveforge/laravel-go-liveview/ui"
)

// Layout shows Row and Col: an order's page on the twelve-column grid.
type Layout struct {
	live.Component
}

// Spans are the widths a row of twelve can hold one after another.
func (Layout) Spans() []int { return []int{12, 6, 6, 4, 4, 4, 3, 3, 3, 3} }
