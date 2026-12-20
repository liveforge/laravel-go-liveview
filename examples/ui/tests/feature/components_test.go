package feature

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/liveforge/laravel-go-liveview/laravel/livetest"
	"github.com/liveforge/laravel-go-liveview/ui"

	"app/tests"
)

func TestDisplayComponentsRender(t *testing.T) {
	page := livetest.Visit(t, tests.New(t).Client, "/display").AssertOK()
	for sel, want := range map[string]int{
		".lu-badge.lu-badge-soft.lu-tone-success":     3, // two rows and the card
		".lu-badge.lu-badge-solid.lu-tone-danger":     1,
		".lu-badge-outline .lu-badge-dot":             5,
		"section.lu-card":                             3,
		".lu-card-footer .lu-button":                  1,
		".lu-empty .lu-empty-actions .lu-button":      2,
		"h1.lu-h1":                                    1,
		"blockquote.lu-quote":                         1,
		"[role=separator][aria-orientation=vertical]": 2,
		".lu-skeleton-line .lu-skeleton-last":         1,
		".lu-card-flush table.lu-table tbody tr":      4,
	} {
		if got := page.Count(sel); got != want {
			t.Errorf("%s: %d, want %d", sel, got, want)
		}
	}
}

// Before its script runs a Combobox is a <select>, so the form works
// without JavaScript; a remote one holds only its current value.
func TestAComboboxIsASelectFirst(t *testing.T) {
	page := livetest.Visit(t, tests.New(t).Client, "/fields").AssertOK()
	if n := page.Count("select#lu-combobox-country_demo option"); n != 14 {
		t.Errorf("local: %d options, want 13 and the placeholder", n)
	}
	if v := page.Find("select#lu-combobox-country_demo option[selected]").Attr("value"); v != "ke" {
		t.Errorf("local: selected %q", v)
	}
	if got := page.Find("select#lu-combobox-supplier_demo option[selected]").Text(); got != "Fabrikam Goods" {
		t.Errorf("remote: selected shows %q", got)
	}
	if page.Count("select#lu-combobox-supplier_demo option") != 2 {
		t.Error("remote: the select should hold the placeholder and the current value only")
	}
}

func TestTheSupplierSearchAnswersTheCombobox(t *testing.T) {
	res := tests.New(t).Client.Get("/fields/suppliers?q=co")
	res.AssertOK()
	var got []ui.Option
	if err := json.Unmarshal([]byte(res.Body), &got); err != nil {
		t.Fatal(err)
	}
	if len(got) != 3 || got[0].Label != "Contoso Supplies" || got[0].Hint == "" {
		t.Errorf("got %+v", got)
	}
}

func TestFormFieldsFindTheirErrors(t *testing.T) {
	page := livetest.Visit(t, tests.New(t).Client, "/fields")
	form := "[data-example=form] form"
	page = page.Find(form).Submit()
	page.AssertInvalid("country").AssertSee("Pick the country to ship to.")
	if page.Count("select#lu-combobox-country[aria-invalid]") != 1 {
		t.Error("the combobox isn't marked invalid")
	}

	page = page.Find("#lu-combobox-country").Fill("ke").
		Find("#lu-combobox-supplier").Fill("101").
		Find("#lu-textarea-details").Fill("Too short").
		Find(form).Submit()
	page.AssertInvalid("details")
	if page.Count("#lu-textarea-details[aria-invalid][aria-describedby=lu-textarea-details-note]") != 1 {
		t.Error("the textarea doesn't point at its error")
	}

	need := "Two hundred canvas totes in navy, printed on one side."
	page = page.Find("#lu-combobox-country").Fill("ke").
		Find("#lu-combobox-supplier").Fill("101").
		Find("#lu-textarea-details").Fill(need).Find(form).Submit()
	page.AssertInvalid("terms")
	if page.Count("#lu-check-terms[aria-invalid]") != 1 {
		t.Error("the checkbox isn't marked invalid")
	}

	page = page.Find("#lu-combobox-country").Fill("ke").
		Find("#lu-combobox-supplier").Fill("101").
		Find("#lu-textarea-details").Fill(need).
		Find("#lu-check-terms").Check().Find("#lu-switch-updates").Check().Find(form).Submit()
	page.AssertValid("country", "supplier", "details", "terms")
	if got := page.Find("[data-got]").Text(); !strings.Contains(got, "country=ke supplier=101") || !strings.Contains(got, "updates=true") {
		t.Errorf("the handler read %q", got)
	}
}

func TestTheTextareaCountsAndTheInputGroupHasSlots(t *testing.T) {
	page := livetest.Visit(t, tests.New(t).Client, "/fields")
	if got := page.Find("#lu-textarea-details").Attr("maxlength"); got != "300" {
		t.Errorf("maxlength %q", got)
	}
	if got := page.Find("[data-count]").Text(); got != "0/300" {
		t.Errorf("count %q", got)
	}
	if page.Count("[data-example=group] .lu-input-start svg") != 1 || page.Count("[data-example=group] .lu-input-end .lu-button") != 1 {
		t.Error("the input group's slots are missing")
	}
	if page.Count("input[role=switch]") < 2 {
		t.Error("switches aren't marked role=switch")
	}
}

func TestActionsSendToastsAndGroupButtons(t *testing.T) {
	page := livetest.Visit(t, tests.New(t).Client, "/actions").AssertOK()
	if page.Count("[role=group].lu-button-group-horizontal .lu-button") != 5 || page.Count(".lu-button-group-vertical .lu-button") != 2 {
		t.Error("button groups")
	}
	if strings.TrimSpace(page.Find("[aria-pressed=true]").Text()) != "List" {
		t.Error("List isn't pressed first")
	}
	page = page.Call("Show", "board")
	if strings.TrimSpace(page.Find("[aria-pressed=true]").Text()) != "Board" || !strings.Contains(page.Find("[data-view]").Text(), "board") {
		t.Error("Board isn't pressed after Show")
	}

	page.Call("Send").AssertSent(ui.Toast{Title: "Invoice sent", Description: "The customer will get it by email.", Tone: ui.Success})
	page.Call("Note").AssertSent(ui.Toast{Title: "Draft saved"})

	if page.Count("details.lu-collapsible[open]") != 0 {
		t.Error("a collapsible starts open")
	}
	if page.Call("ToggleRules").Count("details.lu-collapsible[open]") != 1 {
		t.Error("the server didn't open the rules")
	}
	if page.Count(".lu-tooltip-trigger [role=tooltip][hidden]") != 3 {
		t.Error("tooltips")
	}
}

func TestTheDataTablePagesSortsAndSearchesOnTheServer(t *testing.T) {
	client := tests.New(t).Client
	page := livetest.Visit(t, client, "/tables").AssertOK()
	if n := page.Count(".lu-data-table tbody tr"); n != 10 {
		t.Errorf("first page: %d rows", n)
	}
	page.AssertSee("1–10").AssertSee("57").AssertSee("orders")
	// Columns written as slots: one draws its cell, an empty one shows the field.
	if got := page.Find(".lu-data-table tbody tr td.lu-num").Text(); !strings.Contains(got, "$") {
		t.Errorf("the total's cell: %q", got)
	}
	page.AssertSee("Canvas tote")
	// v-slot: the number column reads the cell's index, and a menu in a
	// column keeps its own slots (its items' icons).
	if got := page.Find(".lu-data-table tbody tr td").Text(); strings.TrimSpace(got) != "1" {
		t.Errorf("the first row's number: %q", got)
	}
	if n := page.Count(".lu-data-table tbody [data-row-menu] a[role=menuitem] svg"); n != 10 {
		t.Errorf("row menus with an icon: %d", n)
	}

	table := page.Find(".lu-data-table").Component()
	page = table.Call("GoTo", 6)
	if n := page.Count(".lu-data-table tbody tr"); n != 7 {
		t.Errorf("last page: %d rows", n)
	}
	page.AssertPushed("patch").AssertSee("51–57")
	if got := page.Find(".lu-data-table tbody tr td").Text(); strings.TrimSpace(got) != "51" {
		t.Errorf("the last page's first number: %q", got)
	}

	page = page.Find(".lu-data-table").Component().Call("SortBy", "total")
	page = page.Find(".lu-data-table").Component().Call("SortBy", "total")
	if got := page.Find("th[aria-sort]").Attr("aria-sort"); got != "descending" {
		t.Errorf("aria-sort %q", got)
	}
	if got := page.Find(".lu-data-table tbody tr td.lu-num").Text(); got != "$193.34" {
		t.Errorf("top total %q", got)
	}

	page = page.Find(".lu-data-table input[name=q]").Fill("Nairobi")
	if n := page.Count(".lu-data-table tbody tr"); n == 0 || n > 10 {
		t.Errorf("search: %d rows", n)
	}
	page = page.Find(".lu-data-table input[name=q]").Fill("nobody at all")
	page.AssertSee("No orders match").AssertSee("Try another customer")

	// The URL opens the table as it was.
	again := livetest.Visit(t, client, "/tables?sort=customer&page=2&per_page=25")
	if n := again.Count(".lu-data-table tbody tr"); n != 25 {
		t.Errorf("from the URL: %d rows", n)
	}
	again.AssertSee("26–50")
}

// A Combobox whose url names another field ({country}) gets its list
// from that field's value, loaded once and searched in the browser.
func TestTheCityComboboxFollowsTheCountry(t *testing.T) {
	page := livetest.Visit(t, tests.New(t).Client, "/fields").AssertOK()
	page.AssertSee(`&#34;url&#34;:&#34;/fields/countries/%7Bcountry%7D/cities&#34;`).
		AssertSee(`&#34;fetch&#34;:&#34;once&#34;`).AssertSee(`&#34;waiting&#34;:&#34;Choose where to ship first.&#34;`)

	res := tests.New(t).Client.Get("/fields/countries/tz/cities")
	res.AssertOK()
	var got []ui.Option
	if err := json.Unmarshal([]byte(res.Body), &got); err != nil {
		t.Fatal(err)
	}
	if len(got) != 7 || got[1].Label != "Dar es Salaam" {
		t.Errorf("Tanzania's cities: %v", got)
	}
}

func TestTheCollapsibleTellsItsCallerWhenTheUserOpensIt(t *testing.T) {
	page := livetest.Visit(t, tests.New(t).Client, "/actions")
	// The caller has @toggle, so the script sends the user's opening to Toggle.
	if props := page.Find("details[data-order-history]").Attr("data-lv-props"); !strings.Contains(props, `"$on":["toggle"]`) {
		t.Fatalf("the collapsible doesn't know its @toggle is handled: %s", props)
	}
	if page.Count("[data-history] li") != 0 {
		t.Fatal("the history loaded before it was opened")
	}
	page = page.Find("details[data-order-history]").Component().Call("Toggle", map[string]any{"open": true})
	if page.Count("[data-history] li") != 3 || page.Count("details[data-order-history][open]") != 1 {
		t.Fatal("opening didn't load the history, or closed it")
	}
}
