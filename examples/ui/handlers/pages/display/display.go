package display

import (
	live "github.com/liveforge/laravel-go-liveview"

	_ "github.com/liveforge/laravel-go-liveview/ui"
)

// Display shows the components that only present: Badge, Card, Empty,
// Separator, Skeleton, Heading and Typography, and Table.
type Display struct {
	live.Component
}

type Sales struct {
	Country string
	Orders  int
	Shipped int
	Status  string
	Tone    string
}

func (Display) Sales() []Sales {
	return []Sales{
		{"Germany", 412, 380, "On track", "success"},
		{"Japan", 655, 512, "Behind", "warning"},
		{"Kenya", 230, 230, "Shipped", "info"},
		{"Brazil", 98, 41, "Delayed", "danger"},
	}
}
