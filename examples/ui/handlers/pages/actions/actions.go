package actions

import (
	"context"

	live "github.com/liveforge/laravel-go-liveview"

	"github.com/liveforge/laravel-go-liveview/ui"
)

// Actions shows ButtonGroup, Collapsible, Tooltip and the Toaster, with
// handlers that send toasts.
type Actions struct {
	live.LiveComponent
	View  string
	Rules bool
	// Events are the order's history, loaded the first time it's opened.
	Events []string
}

func (a *Actions) Show(ctx context.Context, view string) error {
	a.View = view
	return nil
}

func (a *Actions) Send(ctx context.Context) error {
	return live.Send(ctx, ui.Toast{Title: "Invoice sent", Description: "The customer will get it by email.", Tone: ui.Success})
}

func (a *Actions) Fail(ctx context.Context) error {
	return live.Send(ctx, ui.Toast{Title: "Couldn't reach the payment provider", Description: "Nothing was charged. Try again in a minute.", Tone: ui.Danger})
}

func (a *Actions) Note(ctx context.Context) error {
	return live.Send(ctx, ui.Toast{Title: "Draft saved"})
}

// History is the history Collapsible's @toggle: the first opening
// loads it.
func (a *Actions) History(ctx context.Context, open bool) error {
	if open && a.Events == nil {
		a.Events = []string{"Placed on 2 May", "Paid by card", "Packed in Berlin"}
	}
	return nil
}

// ToggleRules opens or closes the rules from the server.
func (a *Actions) ToggleRules(ctx context.Context) error {
	a.Rules = !a.Rules
	return nil
}

func (a *Actions) Current() string {
	if a.View == "" {
		return "list"
	}
	return a.View
}

// Pressed is a view button's aria-pressed.
func (a *Actions) Pressed(view string) ui.Toggle {
	if a.Current() == view {
		return ui.On
	}
	return ui.Off
}
