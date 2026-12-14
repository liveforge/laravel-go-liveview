// Package js builds the browser commands a handler sends with live.Push:
//
//	live.Push(ctx, js.Show("#modal").Transition("fade"), js.Focus("#name"))
//
// Each runs in the browser at once, before the patch; the next patch
// sets the page as the server renders it. Templates spell the same
// commands lowercased: @click="js.show('#modal', 'fade')".
package js

import (
	"encoding/json"

	live "github.com/paulmanoni/laravel-go-liveview"
)

// Cmd is one browser command. Push takes it, and it marshals as JSON
// inside a live.Send message.
type Cmd struct{ c live.Command }

// JS is the command Push sends.
func (c Cmd) JS() []live.Command { return []live.Command{c.c} }

// MarshalJSON writes the command as the browser reads it.
func (c Cmd) MarshalJSON() ([]byte, error) { return json.Marshal(c.c) }

// Transition plays the CSS transition name while Show, Hide or Toggle
// runs: the classes name-enter-from, name-enter-active, name-enter-to on
// showing, name-leave-* on hiding, as lv-enter and lv-leave do.
func (c Cmd) Transition(name string) Cmd {
	switch c.c.Op {
	case "show", "hide", "toggle":
		c.c.Arg = name
	}
	return c
}

func cmd(op, target string, arg any) Cmd { return Cmd{live.Command{Op: op, Target: target, Arg: arg}} }

// Show shows the elements sel matches (removes hidden).
func Show(sel string) Cmd { return cmd("show", sel, nil) }

// Hide hides the elements sel matches.
func Hide(sel string) Cmd { return cmd("hide", sel, nil) }

// Toggle shows the elements sel matches if hidden, else hides them.
func Toggle(sel string) Cmd { return cmd("toggle", sel, nil) }

// AddClass adds class to the elements sel matches.
func AddClass(sel, class string) Cmd { return cmd("add_class", sel, class) }

// RemoveClass removes class from the elements sel matches.
func RemoveClass(sel, class string) Cmd { return cmd("remove_class", sel, class) }

// ToggleClass adds class where it is missing and removes it elsewhere.
func ToggleClass(sel, class string) Cmd { return cmd("toggle_class", sel, class) }

// SetAttr sets attribute name to value.
func SetAttr(sel, name, value string) Cmd { return cmd("set_attr", sel, []string{name, value}) }

// RemoveAttr removes attribute name.
func RemoveAttr(sel, name string) Cmd { return cmd("remove_attr", sel, name) }

// ToggleAttr adds attribute name (empty) where it is missing and removes
// it elsewhere: ToggleAttr("#menu", "open").
func ToggleAttr(sel, name string) Cmd { return cmd("toggle_attr", sel, name) }

// Open opens the <dialog> sel matches, modal: Escape and Close close it.
// Whether a dialog is open is the browser's: a patch keeps it, unless
// the server renders the dialog with the open attribute.
func Open(sel string) Cmd { return cmd("open", sel, nil) }

// Close closes the <dialog> sel matches.
func Close(sel string) Cmd { return cmd("close", sel, nil) }

// Focus focuses the element sel matches.
func Focus(sel string) Cmd { return cmd("focus", sel, nil) }

// FocusFirst focuses the first focusable element inside sel.
func FocusFirst(sel string) Cmd { return cmd("focus_first", sel, nil) }

// Dispatch fires a bubbling DOM event on the elements sel matches.
func Dispatch(sel, event string) Cmd { return cmd("dispatch", sel, event) }

// Navigate goes to url, in place when it is a live page with the same
// scripts and styles, as live.PushNavigate does.
func Navigate(url string) Cmd { return cmd("visit", "", url) }

// Patch changes the address to url on the same page, as live.PushPatch
// does: the page's Params runs again.
func Patch(url string) Cmd { return cmd("patch", "", url) }
