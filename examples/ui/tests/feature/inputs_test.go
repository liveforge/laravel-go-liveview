package feature

import (
	"testing"

	"github.com/liveforge/laravel-go-liveview/laravel/livetest"

	"app/tests"
)

func TestInputStates(t *testing.T) {
	page := livetest.Visit(t, tests.New(t).Client, "/inputs").AssertOK()
	phone := page.Find("#lu-input-phone")
	if phone.Attr("type") != "tel" || phone.Attr("aria-describedby") != "lu-input-phone-note" {
		t.Errorf("phone: type %q, describedby %q", phone.Attr("type"), phone.Attr("aria-describedby"))
	}
	if got := page.Find("label[for=lu-input-phone]").Text(); got != "Phone" {
		t.Errorf("phone's label %q", got)
	}
	if got := page.Find("[data-example=states] .lu-input-affix").Text(); got != "+1" {
		t.Errorf("phone's prefix %q", got)
	}
	page.AssertSee("USD")
	if got := page.Find("#lu-input-phone-note").Text(); got != "We'll text you when your order ships." {
		t.Errorf("phone's hint %q", got)
	}
	if page.Find("#lu-input-name").Attr("autocomplete") != "name" {
		t.Error("autocomplete didn't reach the <input>")
	}
	if v := page.Find("#lu-input-price").Attr("value"); v != "1200" {
		t.Errorf("price value %q", v)
	}
	for sel, want := range map[string]int{
		"#lu-input-check[readonly]":             1,
		"#lu-input-store[disabled]":             1,
		".lu-input-disabled":                    1,
		"#lu-input-nin[required][aria-invalid]": 1,
		".lu-input-invalid":                     1,
		"label[for=lu-input-nin] .lu-required":  1,
		"#lu-input-nin-note[role=alert]":        1,
	} {
		if n := page.Count(sel); n != want {
			t.Errorf("%s: %d, want %d", sel, n, want)
		}
	}
}

func TestAnInputShowsItsHandlersError(t *testing.T) {
	page := livetest.Visit(t, tests.New(t).Client, "/inputs")
	page = page.Find("#lu-input-email").Fill("asha").Find("[data-example=form] form").Submit()
	page.AssertInvalid("email").AssertSee("Enter an email address, like name@example.com.")
	if page.Count("#lu-input-email[aria-invalid]") != 1 || page.Count("#lu-input-email-note[role=alert]") != 1 {
		t.Error("the field isn't marked invalid, or its error isn't announced")
	}
	if got := page.Find("#lu-input-email-note").Text(); got != "Enter an email address, like name@example.com." {
		t.Errorf("the error should replace the hint: %q", got)
	}

	page = page.Find("#lu-input-email").Fill("asha@example.com").Find("[data-example=form] form").Submit()
	page.AssertValid("email").AssertSee("Sent to asha@example.com")
	if got := page.Find("#lu-input-email-note").Text(); got != "We'll send the receipt here." {
		t.Errorf("the hint should be back: %q", got)
	}
	if page.Count("#lu-input-email[aria-invalid]") != 0 {
		t.Error("still invalid")
	}
}

// @change on a field component lands on its <input> or <select>, so the
// page hears the user's change as from a plain field.
func TestFieldsTakeChangeHandlers(t *testing.T) {
	page := livetest.Visit(t, tests.New(t).Client, "/fields").AssertOK()
	page.Find("#lu-switch-dark").Check().AssertSee("compact=true")
	page.Find("#lu-combobox-country_demo").Fill("jp").AssertSee("country=jp")
}
