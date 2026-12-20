package ui

import live "github.com/liveforge/laravel-go-liveview"

// Separator is a line between groups of content, across or down, with an
// optional label in its middle ("or").
//
//	<Separator />
//	<Separator label="or" />
//	<Separator orientation="vertical" />
type Separator struct {
	live.Component
	Orientation Orientation `default:"horizontal"`
	Label       string
}

// Orientation is which way a Separator or ButtonGroup runs.
type Orientation string

const (
	Horizontal Orientation = "horizontal" // across: between stacked content
	Vertical   Orientation = "vertical"   // down: between items in a row
)

func (Orientation) Values() []Orientation { return []Orientation{Horizontal, Vertical} }
