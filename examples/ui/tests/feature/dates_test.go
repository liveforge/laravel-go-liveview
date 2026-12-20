package feature

import (
	"strings"
	"testing"

	"github.com/liveforge/laravel-go-liveview/laravel/livetest"

	"app/tests"
)

// Before its script runs, each mode is the browser's own field, holding
// ISO, so a form works without JavaScript.
func TestDatePickersAreNativeFieldsFirst(t *testing.T) {
	page := livetest.Visit(t, tests.New(t).Client, "/dates").AssertOK()
	for id, want := range map[string][2]string{
		"#lu-input-dob":           {"date", "1994-03-08"},
		"#lu-input-meeting":       {"datetime-local", "2026-12-18T09:30"},
		"#lu-input-opening":       {"time", ""},
		"#lu-input-billing_month": {"month", "2026-12"},
		"#lu-input-founded":       {"number", ""},
	} {
		el := page.Find(id)
		if el.Attr("type") != want[0] || el.Attr("value") != want[1] {
			t.Errorf("%s: type %q value %q, want %v", id, el.Attr("type"), el.Attr("value"), want)
		}
	}
	if el := page.Find("#lu-input-dob"); el.Attr("max") != "2008-12-31" || el.Attr("placeholder") != "dd/mm/yyyy" || el.Attr("aria-describedby") != "lu-input-dob-note" {
		t.Errorf("dob: max %q placeholder %q describedby %q", el.Attr("max"), el.Attr("placeholder"), el.Attr("aria-describedby"))
	}
	if el := page.Find("#lu-input-founded"); el.Attr("min") != "1980" || el.Attr("step") != "1" {
		t.Errorf("year: min %q step %q", el.Attr("min"), el.Attr("step"))
	}
	if page.Count("input[name=locked][disabled]") != 1 {
		t.Error("the disabled picker isn't disabled")
	}
}

func TestADatePickersFormSendsISO(t *testing.T) {
	page := livetest.Visit(t, tests.New(t).Client, "/dates")
	form := "[data-example=form] form"
	page = page.Find("#lu-input-day").Fill("2026-12-19").Find(form).Submit() // a Saturday
	page.AssertInvalid("day").AssertSee("We deliver Monday to Friday.")
	if page.Count("#lu-input-day[aria-invalid]") != 1 {
		t.Error("the picker isn't marked invalid")
	}

	page = page.Find("#lu-input-day").Fill("2026-12-18").
		Find("#lu-input-starts").Fill("2026-12-18T09:30").
		Find("#lu-input-at").Fill("08:45").
		Find("#lu-input-month").Fill("2026-12").
		Find("#lu-input-year").Fill("2027").
		Find(form).Submit()
	page.AssertValid("day")
	if got := page.Find("[data-got]").Text(); !strings.Contains(got, "day=2026-12-18 starts=2026-12-18T09:30 at=08:45 month=2026-12 year=2027") {
		t.Errorf("the handler read %q", got)
	}
}
