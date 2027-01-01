package ui

import (
	"html/template"

	live "github.com/liveforge/laravel-go-liveview"

	"github.com/liveforge/laravel-go-liveview/ui/internal/icon"
)

// DropdownMenu is a button that opens a list of actions: MenuItems,
// MenuLinks, MenuLabels and MenuSeparators as its children. The button shows Label,
// or <slot:trigger> (an icon, an avatar), in Button's look. The menu
// opens below (above when there's no room), aligned to the button's
// Align edge, and works by keyboard: arrows, Home, End, typing a letter,
// Escape. Before its script runs the items show as a plain list.
//
//	<DropdownMenu label="Actions" variant="outline">
//	  <MenuLabel>Order #1042</MenuLabel>
//	  <MenuItem @click="Edit">Edit</MenuItem>
//	  <MenuLink href="/orders/1042/invoice">Download invoice</MenuLink>
//	  <MenuSeparator />
//	  <MenuItem tone="danger" @click="Delete">Delete</MenuItem>
//	</DropdownMenu>
type DropdownMenu struct {
	live.Component
	live.Pure
	Label    string
	Variant  ButtonVariant `default:"outline"`
	Size     ButtonSize    `default:"md"`
	Align    MenuAlign     `json:"align" default:"start"`
	Trigger  live.Node
	Children live.Node
}

// MenuAlign is which edge of its button a DropdownMenu lines up with.
type MenuAlign string

const (
	AlignStart MenuAlign = "start" // its left edge with the button's
	AlignEnd   MenuAlign = "end"   // its right edge: for a button at the end of a row
)

func (MenuAlign) Values() []MenuAlign { return []MenuAlign{AlignStart, AlignEnd} }

// ButtonClasses are the trigger's classes, as a Button of Variant and Size.
func (d *DropdownMenu) ButtonClasses() string {
	return (&Button{Variant: d.Variant, Size: d.Size}).Classes()
}

func (d *DropdownMenu) Chevron() template.HTML { return icon.SVG("chevron-down", "lu-menu-chevron") }

// MenuItem is one action of a DropdownMenu, a button: @click and other
// attributes land on it. <slot:icon> goes before the label and Shortcut
// after it.
type MenuItem struct {
	live.Component
	Tone     MenuTone `default:"neutral"`
	Shortcut string
	Disabled bool
	Icon     live.Node
	Children live.Node
}

// MenuLink is a DropdownMenu item that goes to Href, with MenuItem's
// look and props.
type MenuLink struct {
	live.Component
	Href     string   `live:",required"`
	Tone     MenuTone `default:"neutral"`
	Shortcut string
	Disabled bool
	Icon     live.Node
	Children live.Node
}

// MenuTone marks a MenuItem that destroys something.
type MenuTone string

const (
	NeutralItem MenuTone = "neutral"
	DangerItem  MenuTone = "danger" // red: delete, remove, revoke
)

func (MenuTone) Values() []MenuTone { return []MenuTone{NeutralItem, DangerItem} }

// MenuLabel is a heading over a group of MenuItems.
type MenuLabel struct {
	live.Component
	Children live.Node
}

// MenuSeparator divides groups of MenuItems.
type MenuSeparator struct {
	live.Component
}
