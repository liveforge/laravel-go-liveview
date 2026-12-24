package ui

import (
	"context"
	"html/template"

	live "github.com/liveforge/laravel-go-liveview"

	"github.com/liveforge/laravel-go-liveview/ui/internal/icon"
)

// Dialog is a modal: the browser's <dialog>, with <slot:title>, an
// optional <slot:description>, its children as the body and buttons in
// <slot:footer>. It shows while the State given as :open is true and
// closes itself: Escape, its ×, any [data-close] button in it and, with
// backdrop="close", a click outside set that State false where its owner
// holds it, so the caller writes no Close handler and no {{ if }}. It stays
// open while a form in it is posting.
//
// close-on-save closes it once a form of a component in it was submitted
// and its handler succeeded.
//
// @close runs the caller's handler when the user closes it that way (not
// when the caller sets :open false itself): to reset a form, or note that
// they cancelled. Without @close a dialog bound to a ref closes in the
// browser, without a round trip; it opens there too, before the server has
// drawn it.
//
//	<Dialog :open="Editing" @close="Discard">
//	  <slot:title>Edit product</slot:title>
//	  …
//	  <slot:footer><Button variant="outline" data-close>Cancel</Button><Button type="submit" form="product">Save</Button></slot:footer>
//	</Dialog>
type Dialog struct {
	live.LiveComponent
	Open        live.State[bool] `live:",show,ahead"`
	CloseOnSave bool
	Size        DialogSize `default:"md"`
	Backdrop    Backdrop   `default:"static"`
	Title       live.Node
	Description live.Node
	Children    live.Node
	Footer      live.Node
}

// DialogSize is how wide a Dialog is at most; on a phone it takes the
// width less a margin.
type DialogSize string

const (
	SmallDialog  DialogSize = "sm"   // a question or a short form
	MediumDialog DialogSize = "md"   // most forms
	LargeDialog  DialogSize = "lg"   // a form in two columns, a list
	XLDialog     DialogSize = "xl"   // a table
	FullDialog   DialogSize = "full" // a document
)

func (DialogSize) Values() []DialogSize {
	return []DialogSize{SmallDialog, MediumDialog, LargeDialog, XLDialog, FullDialog}
}

// Backdrop is what a click outside a Dialog does.
type Backdrop string

const (
	StaticBackdrop Backdrop = "static" // nothing but a nudge: work in it isn't lost by a stray click
	CloseBackdrop  Backdrop = "close"  // closes it, for a dialog that only shows something
)

func (Backdrop) Values() []Backdrop { return []Backdrop{StaticBackdrop, CloseBackdrop} }

// Close is the script's when the user closes the dialog and the caller
// has @close: it closes, and emits "close" to the caller.
func (d *Dialog) Close(ctx context.Context) error {
	d.Open.Set(false)
	return live.Emit(ctx, "close")
}

func (d *Dialog) Cross() template.HTML { return icon.SVG("x", "") }
