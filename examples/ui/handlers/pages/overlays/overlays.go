package overlays

import (
	"context"
	"fmt"
	"strings"

	live "github.com/liveforge/laravel-go-liveview"

	"github.com/liveforge/laravel-go-liveview/ui"
)

// Overlays shows Dialog, AlertDialog, DropdownMenu and Tabs on one order.
// Whether a dialog is open is the page script's (editing, deleting):
// it opens and closes in the browser, without a round trip.
type Overlays struct {
	live.LiveComponent
	Tab     live.State[string]
	Product string
	// Form is what the dialog shows: the order, then what was sent, so a
	// failed save keeps it.
	Form ProductForm
	// Saved is the last form saved, which a discarded edit goes back to.
	Saved   ProductForm `live:"-"`
	Deleted bool
	Log     []string
}

func (o *Overlays) Mount(ctx context.Context) error {
	o.Product = "Canvas tote"
	o.Form = ProductForm{Product: o.Product, Country: "de"}
	o.Saved = o.Form
	o.Tab.Set("details")
	return nil
}

// ProductForm is what the edit dialog sends.
type ProductForm struct {
	Product string `json:"product"`
	Country string `json:"country"`
	Ships   string `json:"ships"`
}

// Save is the edit form's, from the script's await Save(ctx): an error
// keeps the dialog open with it in place; the script closes it otherwise.
func (o *Overlays) Save(ctx context.Context, f ProductForm) error {
	o.Form = f
	if strings.TrimSpace(f.Product) == "" {
		return live.Invalid("product", "Name the product.")
	}
	o.Product = f.Product
	o.Saved = f
	o.Log = append(o.Log, fmt.Sprintf("saved product=%q country=%s ships=%s", f.Product, f.Country, f.Ships))
	return live.Send(ctx, ui.Toast{Title: "Order updated", Tone: ui.Success})
}

// Discard is the edit dialog's @close: the user closed it without saving
// (Escape, ×, Cancel), so what they typed, or a failed save and its
// errors, is dropped.
func (o *Overlays) Discard(ctx context.Context) error {
	o.Form = o.Saved
	live.ResetErrors(ctx, "Save")
	o.Log = append(o.Log, "edit discarded")
	return nil
}

// Delete is the AlertDialog's confirm.
func (o *Overlays) Delete(ctx context.Context) error {
	o.Deleted = true
	o.Log = append(o.Log, "deleted")
	return nil
}

func (o *Overlays) Duplicate(ctx context.Context) error {
	o.Log = append(o.Log, "duplicated")
	return nil
}

// Period is the segment Tabs' @select: the period the user picked.
func (o *Overlays) Period(ctx context.Context, period string) error {
	o.Log = append(o.Log, "period="+period)
	return nil
}

// ShowHistory switches the tab from the server.
func (o *Overlays) ShowHistory(ctx context.Context) error {
	o.Tab.Set("history")
	return nil
}

func (o *Overlays) Countries() []ui.Option {
	return []ui.Option{{Value: "de", Label: "Germany"}, {Value: "jp", Label: "Japan"}, {Value: "ke", Label: "Kenya"}, {Value: "br", Label: "Brazil"}}
}
