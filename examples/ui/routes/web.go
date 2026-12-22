package routes

import (
	"net/http"

	"go.laravel.com/config"
	"go.laravel.com/routing"
	"go.laravel.com/web"

	"app/handlers/pages/actions"
	"app/handlers/pages/buttons"
	"app/handlers/pages/dates"
	"app/handlers/pages/display"
	"app/handlers/pages/fields"
	"app/handlers/pages/home"
	"app/handlers/pages/inputs"
	"app/handlers/pages/layout"
	"app/handlers/pages/overlays"
	"app/handlers/pages/products"
	"app/handlers/pages/tables"

	livelaravel "github.com/liveforge/laravel-go-liveview/laravel"
)

func Web(route *routing.Router, cfg *config.Config) {
	route.Get("/", livelaravel.Page(&home.Home{})).Name("home")
	route.Get("/buttons", livelaravel.Page(&buttons.Buttons{})).Name("buttons")
	route.Get("/inputs", livelaravel.Page(&inputs.Inputs{})).Name("inputs")
	route.Get("/dates", livelaravel.Page(&dates.Dates{})).Name("dates")
	route.Get("/fields", livelaravel.Page(&fields.Fields{})).Name("fields")
	route.Get("/fields/suppliers", fields.Search).Name("suppliers.search")
	route.Get("/fields/countries/{country}/cities", fields.Cities).Name("cities.index")
	route.Get("/display", livelaravel.Page(&display.Display{})).Name("display")
	route.Get("/actions", livelaravel.Page(&actions.Actions{})).Name("actions")
	route.Get("/tables", livelaravel.Page(&tables.Tables{})).Name("tables")
	route.Get("/overlays", livelaravel.Page(&overlays.Overlays{})).Name("overlays")
	route.Get("/layout", livelaravel.Page(&layout.Layout{})).Name("layout")
	route.Get("/products", livelaravel.Page(&products.Products{})).Name("products")
	route.Post("/products", products.Store).Name("products.store")
	route.Put("/products/{product}", products.Update).Name("products.update")
	route.Delete("/products/{product}", products.Destroy).Name("products.destroy")

	route.Fallback(func(*web.Request) *web.Response {
		return web.Abort(http.StatusNotFound)
	})
}
