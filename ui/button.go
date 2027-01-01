package ui

import (
	"html/template"

	live "github.com/liveforge/laravel-go-liveview"

	"github.com/liveforge/laravel-go-liveview/ui/internal/icon"
)

// Button is a <button> in the kit's look. Its children are the label;
// <slot:icon> goes before it and <slot:trailing> after it. Attributes the
// caller adds (@click, name, value, form, data-close) land on the <button>.
//
// It shows a spinner by itself while its request runs: liveview marks the
// button (or, for a submit button, its form) aria-busy until the server
// answers. Loading is for work the server tracks beyond that.
//
//	<Button @click="Save">Save</Button>
//	<Button variant="outline" size="sm" data-close>Cancel</Button>
//	<Button variant="ghost" size="icon" aria-label="Edit"><slot:icon>…</slot:icon></Button>
//	<Button>Next<slot:trailing>…</slot:trailing></Button>
//
// A link drawn as a button is <a class="lu-button lu-button-outline">.
type Button struct {
	live.Component
	live.Pure
	Variant  ButtonVariant `default:"primary"`
	Size     ButtonSize    `default:"md"`
	Type     ButtonType    `default:"button"`
	Disabled bool
	// Loading shows the spinner and disables the button until it is false
	// again, for work that outlasts the click's request.
	Loading bool
	// Pressed makes it a toggle button (aria-pressed): On or Off, as in a
	// ButtonGroup that picks a view. Left empty it's a plain button.
	Pressed Toggle
	// Icon (<slot:icon>) goes before the label, Trailing (<slot:trailing>)
	// after it.
	Icon     live.Node
	Trailing live.Node
	Children live.Node
}

// Classes are the button's classes by its variant and size: lu-button is
// the primary, medium look.
func (b *Button) Classes() string {
	c := "lu-button"
	if b.Variant != Primary && b.Variant != "" {
		c += " lu-button-" + string(b.Variant)
	}
	if b.Size != Medium && b.Size != "" {
		c += " lu-button-" + string(b.Size)
	}
	return c
}

// ButtonVariant is how a Button looks.
type ButtonVariant string

const (
	Primary     ButtonVariant = "primary"     // the main action of a page or dialog
	Secondary   ButtonVariant = "secondary"   // a quieter action beside the main one
	Outline     ButtonVariant = "outline"     // bordered, for actions of equal weight
	Ghost       ButtonVariant = "ghost"       // no border or fill until hovered, for toolbars
	Destructive ButtonVariant = "destructive" // deletes, or can't be undone
	Link        ButtonVariant = "link"        // reads as a link, acts as a button
)

func (ButtonVariant) Values() []ButtonVariant {
	return []ButtonVariant{Primary, Secondary, Outline, Ghost, Destructive, Link}
}

// ButtonSize is how big a Button is.
type ButtonSize string

const (
	Small    ButtonSize = "sm"   // in tables and dense toolbars
	Medium   ButtonSize = "md"   // the usual size
	Large    ButtonSize = "lg"   // a page's one main call to action
	IconOnly ButtonSize = "icon" // a square for an icon alone; give it aria-label
)

func (ButtonSize) Values() []ButtonSize { return []ButtonSize{Small, Medium, Large, IconOnly} }

// ButtonType is what a Button does in a form.
type ButtonType string

const (
	Plain  ButtonType = "button" // runs its @click, never sends a form
	Submit ButtonType = "submit" // sends its form
	Reset  ButtonType = "reset"  // puts its form's fields back
)

func (ButtonType) Values() []ButtonType { return []ButtonType{Plain, Submit, Reset} }

// Spinner shows while the button is busy.
func (b *Button) Spinner() template.HTML { return icon.SVG("spinner", "lu-spinner") }

// Toggle is a toggle button's state.
type Toggle string

const (
	On  Toggle = "true"  // pressed: the current choice
	Off Toggle = "false" // not pressed
)

func (Toggle) Values() []Toggle { return []Toggle{On, Off} }
