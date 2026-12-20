package ui

import live "github.com/liveforge/laravel-go-liveview"

// Table is an HTML table in the kit's look; its children are the
// <thead>, <tbody> and <tfoot>. It scrolls sideways when too wide. For a
// table the server searches, sorts and pages, use DataTable.
//
//	<Table caption="Orders by country">
//	  <thead><tr><th>Country</th><th class="lu-num">Orders</th></tr></thead>
//	  <tbody>{{ for _, c := range Countries }}<tr><td>{{ c.Name }}</td><td class="lu-num">{{ c.Orders }}</td></tr>{{ end }}</tbody>
//	</Table>
type Table struct {
	live.Component
	Caption string
	// Dense tightens the rows; Striped shades every other one.
	Dense    bool
	Striped  bool
	Children live.Node
}
