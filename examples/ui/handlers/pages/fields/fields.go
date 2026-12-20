package fields

import (
	"context"
	"fmt"
	"strings"

	live "github.com/liveforge/laravel-go-liveview"
	"go.laravel.com/web"

	"github.com/liveforge/laravel-go-liveview/ui"
)

// Fields shows Checkbox, Switch, Textarea, Input's start and end slots
// and Combobox, and a form whose handler checks them.
type Fields struct {
	live.LiveComponent
	Got string
}

// Countries are a short list, searched in the browser.
var Countries = []ui.Option{
	{Value: "ar", Label: "Argentina"}, {Value: "au", Label: "Australia"},
	{Value: "br", Label: "Brazil"}, {Value: "ca", Label: "Canada"},
	{Value: "de", Label: "Germany", Hint: "EU"}, {Value: "in", Label: "India"},
	{Value: "jp", Label: "Japan"}, {Value: "ke", Label: "Kenya"},
	{Value: "mx", Label: "Mexico"}, {Value: "nl", Label: "Netherlands", Hint: "EU"},
	{Value: "ng", Label: "Nigeria"}, {Value: "tz", Label: "Tanzania"},
	{Value: "gb", Label: "United Kingdom"},
}

// Suppliers stand in for a table too long to send: Search answers the
// Combobox's url.
var Suppliers = func() []ui.Option {
	names := []string{"Northwind Traders", "Contoso Supplies", "Fabrikam Goods", "Blue Yonder Imports",
		"Harbor Packaging", "Summit Paper Co.", "Evergreen Textiles", "Atlas Hardware",
		"Brightside Lighting", "Coastal Ceramics", "Riverbend Foods", "Silverline Electronics",
		"Maple & Oak Furniture", "Granite Tools", "Sunrise Stationery", "Willow Garden Supply"}
	out := make([]ui.Option, len(names))
	for i, n := range names {
		out[i] = ui.Option{Value: fmt.Sprint(100 + i), Label: n, Hint: fmt.Sprintf("SUP-%d", 100+i)}
	}
	return out
}()

// Search is the suppliers' list for the Combobox: GET ?q=, at most 8.
func Search(r *web.Request) *web.Response {
	q := strings.ToLower(r.URL.Query().Get("q"))
	found := []ui.Option{}
	for _, e := range Suppliers {
		if strings.Contains(strings.ToLower(e.Label), q) && len(found) < 8 {
			found = append(found, e)
		}
	}
	return web.JSON(found)
}

// Cities answers a Combobox that follows the country: the whole list of
// the country's cities, which the Combobox searches itself (fetch="once").
func Cities(r *web.Request) *web.Response {
	found := []ui.Option{}
	for _, c := range cities[r.PathValue("country")] {
		found = append(found, ui.Option{Value: strings.ToLower(c), Label: c})
	}
	return web.JSON(found)
}

var cities = map[string][]string{
	"ke": {"Eldoret", "Kisumu", "Mombasa", "Nairobi", "Nakuru"},
	"tz": {"Arusha", "Dar es Salaam", "Dodoma", "Mbeya", "Mwanza", "Tanga", "Zanzibar"},
	"gb": {"Birmingham", "Edinburgh", "Leeds", "London", "Manchester"},
	"nl": {"Amsterdam", "Eindhoven", "Rotterdam", "The Hague", "Utrecht"},
}

// QuoteForm is the form Request takes.
type QuoteForm struct {
	Country  string `json:"country"`
	Supplier string `json:"supplier"`
	Details  string `json:"details"`
	Budget   string `json:"budget"`
	Terms    string `json:"terms"`
	Updates  string `json:"updates"`
}

// Request checks the form as a handler would and shows what it read.
func (f *Fields) Request(ctx context.Context, q QuoteForm) error {
	switch {
	case q.Country == "":
		return live.Invalid("country", "Pick the country to ship to.")
	case q.Supplier == "":
		return live.Invalid("supplier", "Pick a supplier.")
	case len([]rune(strings.TrimSpace(q.Details))) < 20:
		return live.Invalid("details", "Say a little more: at least 20 characters.")
	case q.Terms == "":
		return live.Invalid("terms", "Accept the terms to send the request.")
	}
	f.Got = fmt.Sprintf("country=%s supplier=%s budget=%s updates=%t details=%q", q.Country, q.Supplier, q.Budget, q.Updates != "", q.Details)
	return nil
}

// Compact is the Switch's @change: a checkbox sends whether it's on.
func (f *Fields) Compact(ctx context.Context, v struct {
	Dark bool `json:"dark"`
}) error {
	f.Got = fmt.Sprintf("compact=%t", v.Dark)
	return nil
}

// Pick is the Combobox's @change: the option the user picked.
func (f *Fields) Pick(ctx context.Context, v struct {
	Country string `json:"country_demo"`
}) error {
	f.Got = "country=" + v.Country
	return nil
}

func (f *Fields) Countries() []ui.Option { return Countries }
