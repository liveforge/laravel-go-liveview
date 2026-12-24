package ui

import (
	"context"
	"html/template"

	live "github.com/liveforge/laravel-go-liveview"
)

// AlertDialog asks the user to confirm something that can't be taken
// back: a delete, a send. It shows while :open is true, with its
// <slot:title>, its children as the explanation, and two buttons: Cancel
// (Escape too) closes it, and the action emits "confirm" to the caller,
// whose handler does the work while the button spins, then closes it.
// A danger tone makes the action red. A click outside does nothing.
// @close runs the caller's handler when the user cancels.
//
//	<AlertDialog :open="Deleting" tone="danger" action="Delete order" @confirm="Delete">
//	  <slot:title>Delete order #1042?</slot:title>
//	  The customer won't be notified, and this can't be undone.
//	</AlertDialog>
type AlertDialog struct {
	live.LiveComponent
	Open     live.State[bool] `live:",show,ahead"`
	Tone     AlertTone        `default:"neutral"`
	Action   string           `default:"Continue"`
	Cancel   string           `default:"Cancel"`
	Title    live.Node
	Children live.Node
}

// AlertTone is how serious an AlertDialog's action is.
type AlertTone string

const (
	NeutralAlert AlertTone = "neutral" // reversible, or merely important: the primary button
	DangerAlert  AlertTone = "danger"  // destroys something: a red button
)

func (AlertTone) Values() []AlertTone { return []AlertTone{NeutralAlert, DangerAlert} }

// Confirm emits "confirm" to the caller and closes once its handler is
// done. When the handler fails the dialog stays, so the user can retry.
func (a *AlertDialog) Confirm(ctx context.Context) error {
	if err := live.Emit(ctx, "confirm"); err != nil {
		return err
	}
	a.Open.Set(false)
	return nil
}

// Close is the script's when the user cancels and the caller has
// @close: it closes, and emits "close" to the caller.
func (a *AlertDialog) Close(ctx context.Context) error {
	a.Open.Set(false)
	return live.Emit(ctx, "close")
}

// ActionClasses are the action button's: Button's, red for danger.
func (a *AlertDialog) ActionClasses() string {
	b := &Button{Variant: Primary}
	if a.Tone == DangerAlert {
		b.Variant = Destructive
	}
	return b.Classes()
}

func (a *AlertDialog) Spinner() template.HTML { return (&Button{}).Spinner() }
