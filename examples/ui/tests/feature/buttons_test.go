package feature

import (
	"testing"

	"github.com/liveforge/laravel-go-liveview/laravel/livetest"

	"app/handlers/pages/buttons"
	"app/tests"
)

func TestButtonVariantsAndSizes(t *testing.T) {
	page := livetest.Visit(t, tests.New(t).Client, "/buttons").AssertOK()
	for sel, want := range map[string]int{
		"[data-example=variants] button.lu-button": 6,
		"button.lu-button-secondary":               2,
		"button.lu-button-destructive":             1,
		"button.lu-button-link":                    1,
		"button.lu-button-sm":                      1,
		"button.lu-button-lg":                      1,
		"button.lu-button-icon[aria-label=Add]":    1,
		"[data-example=states] button[disabled]":   2,
		"button[type=submit][data-send]":           1,
	} {
		if n := page.Count(sel); n != want {
			t.Errorf("%s: %d, want %d", sel, n, want)
		}
	}
	if c := page.Find("[data-example=variants] button").Attr("class"); c != "lu-button" {
		t.Errorf("the primary button's class %q", c)
	}
}

func TestButtonIcons(t *testing.T) {
	page := livetest.Visit(t, tests.New(t).Client, "/buttons")
	if page.Count("[data-example=icons] .lu-button-lead svg") != 1 || page.Count("[data-example=icons] .lu-button-trail svg") != 2 {
		t.Error("want one leading and two trailing icons")
	}
	if got := page.Find("[data-next]").Text(); got == "" || page.Count("[data-next] .lu-button-lead") != 0 {
		t.Errorf("Continue: %q, with no leading icon", got)
	}
}

func TestEveryButtonCarriesAHiddenSpinner(t *testing.T) {
	page := livetest.Visit(t, tests.New(t).Client, "/buttons")
	if b, s := page.Count("button.lu-button"), page.Count("button.lu-button .lu-button-spinner svg.lu-spinner"); b != s {
		t.Errorf("%d buttons, %d spinners: each shows its own while busy", b, s)
	}
	if page.Count("[aria-busy]") != 0 {
		t.Error("busy before any click")
	}
}

func TestAHandlerRunsWhileItsButtonIsBusy(t *testing.T) {
	buttons.Pause = 0
	page := livetest.Visit(t, tests.New(t).Client, "/buttons")
	page = page.Find("[data-save]").Click()
	page = page.Find("[data-example=busy] form").Submit()
	page.AssertSee("Saved 1, sent 1")
}

func TestLoadingHoldsTheSpinnerForAJob(t *testing.T) {
	page := livetest.Visit(t, tests.New(t).Client, "/buttons")
	page = page.Find("[data-import]").Click()
	if page.Count("[data-import][aria-busy=true][disabled]") != 1 {
		t.Error("while importing: want aria-busy and disabled")
	}
	page = page.Find("[data-finish]").Click()
	if page.Count("[data-import][aria-busy]") != 0 || page.Count("[data-import][disabled]") != 0 {
		t.Error("still loading after Finish")
	}
}
