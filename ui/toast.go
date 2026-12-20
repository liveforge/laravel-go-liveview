package ui

import live "github.com/liveforge/laravel-go-liveview"

// Toast is a short message that slides in and goes by itself. A handler
// sends one with live.Send; the page's Toaster shows it.
//
//	live.Send(ctx, components.Toast{Title: "Invoice sent", Tone: components.Success})
type Toast struct {
	Title       string `json:"title"`
	Description string `json:"description,omitempty"`
	Tone        Tone   `json:"tone,omitempty"`
	// Duration is how long it stays, in milliseconds; 0 is the Toaster's.
	Duration int `json:"duration,omitempty"`
}

// Toaster shows the Toasts handlers send, stacked in a corner. Put one in
// the layout. Flash shows a message the server set before a redirect (a
// session flash), so it works without JavaScript too.
//
//	<Toaster :flash='session("status")' />
//
// Browser code shows one with LiveUI.toast({ title, description, tone }).
type Toaster struct {
	live.Component
	Position ToastPosition `default:"bottom-right"`
	// Duration is how long a toast stays, in milliseconds.
	Duration  int `json:"duration" default:"5000"`
	Flash     string
	FlashTone Tone `default:"success"`
}

// ToastPosition is the corner a Toaster stacks its toasts in.
type ToastPosition string

const (
	BottomRight  ToastPosition = "bottom-right"
	BottomCenter ToastPosition = "bottom-center"
	TopRight     ToastPosition = "top-right"
	TopCenter    ToastPosition = "top-center"
)

func (ToastPosition) Values() []ToastPosition {
	return []ToastPosition{BottomRight, BottomCenter, TopRight, TopCenter}
}
