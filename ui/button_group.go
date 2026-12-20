package ui

import live "github.com/liveforge/laravel-go-liveview"

// ButtonGroup joins Buttons into one control: a toolbar's related
// actions, a split button, a segmented choice. Give it an aria-label.
//
//	<ButtonGroup aria-label="Page">
//	  <Button variant="outline">Previous</Button>
//	  <Button variant="outline">Next</Button>
//	</ButtonGroup>
type ButtonGroup struct {
	live.Component
	Orientation Orientation `default:"horizontal"`
	Children    live.Node
}
