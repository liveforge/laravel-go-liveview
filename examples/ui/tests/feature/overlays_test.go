package feature

import (
	"net/url"
	"strings"
	"testing"

	"app/tests"

	"github.com/liveforge/laravel-go-liveview/laravel/livetest"
	"github.com/liveforge/laravel-go-liveview/ui"
)

func TestTheDialogEditsTheOrderAndKeepsWhatWasSentOnAnError(t *testing.T) {
	page := livetest.Visit(t, tests.New(t).Client, "/overlays").AssertOK()
	if page.Count("dialog.lu-dialog") != 0 {
		t.Fatal("a dialog is drawn before it opens")
	}
	// Edit's @click="editing = true" runs in the browser: set the ref.
	page = page.SetRef("editing", true)
	if page.Count("dialog.lu-dialog.lu-dialog-md") != 1 {
		t.Fatal("the editing ref didn't open the dialog")
	}
	page.AssertSee("Edit order")
	if page.Find("#lu-input-product").Attr("value") != "Canvas tote" {
		t.Error("the dialog doesn't show the order")
	}

	// The form's @submit="save" is the script's, which sends the form
	// with await Save(ctx): the fields, as @submit="Save" would.
	page = page.Submit("Save", url.Values{"product": {" "}, "country": {"ke"}})
	page.AssertInvalid("product").AssertSee("Name the product.")
	if page.Find("#lu-combobox-country option[selected]").Attr("value") != "ke" {
		t.Error("the country sent was lost on the error")
	}

	page = page.Submit("Save", url.Values{"product": {"Linen shirt"}, "country": {"ke"}})
	page.AssertSent(ui.Toast{Title: "Order updated", Tone: ui.Success})
	if !strings.Contains(page.Find("[data-product]").Text(), "Linen shirt") || !strings.Contains(page.Find("[data-log]").Text(), "country=ke") {
		t.Error("the save didn't reach the page")
	}
	// The script closes the dialog once Save succeeds.
	if page.SetRef("editing", false).Count("dialog.lu-dialog") != 0 {
		t.Error("the dialog stayed after closing")
	}
}

func TestTheAlertDialogConfirmsBeforeDeleting(t *testing.T) {
	page := livetest.Visit(t, tests.New(t).Client, "/overlays")
	// The menu's Delete is @click="deleting = true", the browser's.
	page = page.SetRef("deleting", true)
	if page.Count("dialog.lu-alert-dialog[role=alertdialog]") != 1 {
		t.Fatal("the alert didn't open")
	}
	if page.Count(".lu-alert-dialog .lu-button-destructive") != 1 || page.Count(".lu-alert-dialog [data-close]") == 0 {
		t.Error("the alert's buttons")
	}
	// Its Confirm sets its Open from Go, which writes the page's ref.
	page = page.Find(".lu-alert-dialog").Component().Call("Confirm")
	if page.Count("dialog.lu-alert-dialog") != 0 || page.Ref("deleting") != false {
		t.Error("the alert stayed after confirming")
	}
	page.AssertSee("Deleted")
}

func TestTheMenuAndTabsRender(t *testing.T) {
	page := livetest.Visit(t, tests.New(t).Client, "/overlays")
	if page.Count(".lu-menu [role=menu] [role=menuitem]") != 4 || page.Count(".lu-menu a[role=menuitem][href]") != 1 {
		t.Error("menu items")
	}
	if page.Count(".lu-menu .lu-menu-danger") != 1 || page.Count(".lu-menu [role=menuitem][disabled]") != 1 {
		t.Error("the danger and disabled items")
	}
	// Each item's own <slot:icon>, inside the DropdownMenu's children.
	if n := page.Count(".lu-menu [role=menuitem] svg"); n != 3 {
		t.Errorf("items with an icon: %d", n)
	}
	page.Call("Duplicate").AssertSee("duplicated")

	if page.Count(".lu-tabs-line [role=tabpanel]") != 4 || page.Count(".lu-tabs-segment [role=tabpanel]") != 3 {
		t.Error("tab panels")
	}
	if page.Count("[role=tabpanel][data-disabled]") != 1 {
		t.Error("Returns isn't disabled")
	}
	page.AssertSee(`tab “details”`)
	page.Call("ShowHistory").AssertSee(`tab “history”`)

	// The segment tabs have @select: the script sends the user's pick to
	// Select, which tells the page.
	if props := page.Find(".lu-tabs-segment").Attr("data-lv-props"); !strings.Contains(props, `"$on":["select"]`) {
		t.Fatalf("the tabs don't know their @select is handled: %s", props)
	}
	page = page.Find(".lu-tabs-segment").Component().Call("Select", map[string]any{"value": "month"})
	page.AssertSee("period=month")
}

func TestClosingTheDialogDiscardsTheEdit(t *testing.T) {
	page := livetest.Visit(t, tests.New(t).Client, "/overlays").SetRef("editing", true)
	// The caller has @close, so the dialog's script knows to tell it.
	if !strings.Contains(page.Find("dialog.lu-dialog").Attr("data-lv-props"), `"$on":["close"]`) {
		t.Fatalf("the dialog doesn't know its @close is handled: %s", page.Find("dialog.lu-dialog").Attr("data-lv-props"))
	}
	page = page.Submit("Save", url.Values{"product": {" "}, "country": {"jp"}})
	page.AssertInvalid("product")

	// Escape, ×, or Cancel: the script runs the dialog's Close.
	page = page.Find("dialog.lu-dialog").Component().Call("Close")
	if page.Count("dialog.lu-dialog") != 0 || page.Ref("editing") != false {
		t.Fatal("the dialog stayed after closing")
	}
	page.AssertSee("edit discarded")

	// Opened again, it shows the order, not the failed save.
	page = page.SetRef("editing", true)
	if page.Find("#lu-input-product").Attr("value") != "Canvas tote" || page.Find("#lu-combobox-country option[selected]").Attr("value") != "de" {
		t.Error("the discarded edit came back")
	}
	if strings.Contains(page.Find("dialog.lu-dialog").Text(), "Name the product") || page.Count(".lu-input-invalid") != 0 {
		t.Error("the failed save's error came back")
	}
}
