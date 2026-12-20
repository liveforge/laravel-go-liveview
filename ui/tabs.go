package ui

import (
	"context"

	live "github.com/liveforge/laravel-go-liveview"
)

// Tabs shows one of its TabPanels at a time, under a row of tabs made
// from their labels. Value is the panel shown: a plain value picks the
// first one shown, and a live.State[string] (:value="Tab") is written as
// the user switches, so the page knows the tab (to load it, or keep it in
// the URL) and can switch it. Arrows, Home and End move between tabs.
// Before its script runs the panels show one after another under their
// labels. @select runs the caller's handler, with the tab's value, when
// the user switches tabs (not when the page sets Value).
//
//	<Tabs :value="Tab" @select="LoadTab">
//	  <TabPanel value="details" label="Details">…</TabPanel>
//	  <TabPanel value="shipping" label="Shipping">…</TabPanel>
//	  <TabPanel value="history" label="History" count="12">…</TabPanel>
//	</Tabs>
type Tabs struct {
	live.LiveComponent
	Value    live.State[string] `json:"value"`
	Variant  TabsVariant        `default:"line"`
	Children live.Node
}

// Select is the script's when the user switches tabs and the caller has
// @select: it writes Value, and emits "select" with it.
func (t *Tabs) Select(ctx context.Context, v struct {
	Value string `json:"value"`
}) error {
	t.Value.Set(v.Value)
	return live.Emit(ctx, "select", v.Value)
}

// TabsVariant is how Tabs draws its row of tabs.
type TabsVariant string

const (
	LineTabs    TabsVariant = "line"    // underlined: a page's sections
	SegmentTabs TabsVariant = "segment" // a segmented control: views of the same thing
)

func (TabsVariant) Values() []TabsVariant { return []TabsVariant{LineTabs, SegmentTabs} }

// TabPanel is one panel of Tabs: Value names it, Label is its tab, and
// Count shows a number beside the label.
type TabPanel struct {
	live.Component
	Value    string `live:",required"`
	Label    string `live:",required"`
	Count    string
	Disabled bool
	Children live.Node
}
