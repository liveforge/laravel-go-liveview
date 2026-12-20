package tables

import (
	"cmp"
	"context"
	"fmt"
	"net/url"
	"slices"
	"strings"

	live "github.com/liveforge/laravel-go-liveview"

	"github.com/liveforge/laravel-go-liveview/ui"
)

// Tables shows DataTable over a list held in memory, as a database would
// answer it: one page at a time, its state in the URL.
type Tables struct {
	live.LiveComponent
	Query ui.TableQuery
	Rows  []Order
	Total int
}

type Order struct {
	ID       int
	Customer string
	Product  string
	City     string
	Total    int // in cents
	Status   string
}

// Amount is the order's total as money.
func (o Order) Amount() string { return fmt.Sprintf("$%d.%02d", o.Total/100, o.Total%100) }

// Tone is the badge tone of the order's status.
func (o Order) Tone() string {
	return map[string]string{"Paid": "success", "Processing": "info", "Pending": "warning", "Refunded": "danger"}[o.Status]
}

var orders = func() []Order {
	first := []string{"Asha", "Liam", "Mei", "Omar", "Sofia", "Noah", "Amara", "Lucas", "Priya", "Jonas", "Zara", "Diego"}
	last := []string{"Mushi", "Novak", "Tanaka", "Haddad", "Rossi", "Okafor", "Silva", "Berg", "Kapoor"}
	products := []string{"Canvas tote", "Ceramic mug", "Desk lamp", "Linen shirt", "Notebook set", "Wool scarf"}
	cities := []string{"Berlin", "Lisbon", "Nairobi", "Osaka", "Toronto", "Mumbai", "Lima"}
	status := []string{"Processing", "Paid", "Pending", "Refunded", "Paid"}
	out := make([]Order, 57)
	for i := range out {
		out[i] = Order{
			ID:       1000 + i,
			Customer: first[i%len(first)] + " " + last[(i*7)%len(last)],
			Product:  products[(i*5)%len(products)],
			City:     cities[(i*3)%len(cities)],
			Total:    1500 + (i*3701)%18000,
			Status:   status[(i*11)%len(status)],
		}
	}
	return out
}()

// HandleParams loads the page the URL asks for: a reload or a shared link
// opens the table as it was.
func (t *Tables) HandleParams(ctx context.Context, u *url.URL) error {
	t.load(ui.QueryOf(u.Query()))
	return nil
}

// Load answers the table's query, then moves the address to it.
func (t *Tables) Load(ctx context.Context, q ui.TableQuery) error {
	t.load(q)
	u := url.URL{Path: "/tables", RawQuery: q.Values().Encode()}
	live.PushPatch(ctx, u.String())
	return nil
}

func (t *Tables) load(q ui.TableQuery) {
	found := slices.DeleteFunc(slices.Clone(orders), func(o Order) bool {
		s := strings.ToLower(q.Search)
		return s != "" && !strings.Contains(strings.ToLower(o.Customer+" "+o.Product+" "+o.City+" "+fmt.Sprint(o.ID)), s)
	})
	by := map[string]func(a, b Order) int{
		"customer": func(a, b Order) int { return cmp.Compare(a.Customer, b.Customer) },
		"product":  func(a, b Order) int { return cmp.Compare(a.Product, b.Product) },
		"city":     func(a, b Order) int { return cmp.Compare(a.City, b.City) },
		"total":    func(a, b Order) int { return cmp.Compare(a.Total, b.Total) },
	}
	if f, ok := by[q.Sort]; ok {
		slices.SortStableFunc(found, f)
		if q.Desc {
			slices.Reverse(found)
		}
	}
	t.Query, t.Total = q, len(found)
	t.Rows = found[min(q.Offset(), len(found)):min(q.Offset()+q.Limit(), len(found))]
}
