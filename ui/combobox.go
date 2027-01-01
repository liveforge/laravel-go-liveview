package ui

import live "github.com/liveforge/laravel-go-liveview"

// Option is one choice of a Combobox: what the form sends and what the
// user reads. Hint is a second, quieter line (a code, a region).
type Option struct {
	Value string `json:"value"`
	Label string `json:"label"`
	Hint  string `json:"hint,omitempty"`
}

// Combobox picks one option from a list the user can search: local
// Options for a short list, or URL for a long one, searched on the
// server. Before its script runs it is a plain <select>, so the form
// works without JavaScript. Like Input it shows the form's error for its
// Name by itself (Error, NoError and Bag as on Input).
//
// URL is asked for GET url?q=<typed>, and answers a JSON list of
// {value, label, hint}, or {data: [...]}. With URL, Selected is the
// label of the current Value, which the page knows and the list may not
// have loaded. URL may name other fields of the form as {name}: it is
// asked with their values, and when one changes the Combobox empties, so
// a district follows its region.
//
//	<Combobox label="Country" name="country" :options="Countries" :value="Form.Country" />
//	<Combobox label="Supplier" name="supplier" url="/api/suppliers" :value="Form.Supplier" :selected="SupplierName" />
//	<Combobox label="District" name="district" url="/regions/{region}/districts" fetch="once" />
type Combobox struct {
	live.Component
	live.Pure
	Label   string
	Name    string
	Value   string   `json:"value"`
	Options []Option `json:"options"`
	URL     string   `json:"url"`
	// Fetch is how URL is asked: search (each search goes to the server)
	// or once (the whole list, searched here).
	Fetch ComboboxFetch `json:"fetch" default:"search"`
	// Waiting shows in place of the list while a field URL names, as
	// {name}, is empty.
	Waiting     string `json:"waiting" default:"Choose the field above first."`
	Selected    string `json:"selected"`
	Placeholder string `json:"placeholder" default:"Select…"`
	// Search is the hint in the search box; Empty what shows when nothing
	// matches.
	Search   string `json:"search" default:"Search…"`
	Empty    string `json:"empty" default:"No results."`
	Help     string
	Required bool
	Disabled bool
	// Clearable lets the user empty a chosen value.
	Clearable bool `json:"clearable"`
	Error     string
	NoError   bool
	Bag       string
	ID        string
}

func (c *Combobox) InputID() string { return fieldID(c.ID, "lu-combobox-", c.Name) }

// Message is the field's error, given formError, the form's for its Name.
func (c *Combobox) Message(formError string) string {
	return fieldMessage(c.Error, c.NoError, formError)
}

// Note is what's under the field: its error, else its hint.
func (c *Combobox) Note(msg string) string {
	if msg != "" {
		return msg
	}
	return c.Help
}

// Choices are the <select>'s options before the script runs: the local
// list, or for a URL the current value alone.
func (c *Combobox) Choices() []Option {
	if c.URL == "" || c.Value == "" || c.Value == "0" && c.Selected == "" {
		return c.Options // an id of 0 is none chosen
	}
	label := c.Selected
	if label == "" {
		label = c.Value
	}
	return []Option{{Value: c.Value, Label: label}}
}

// ComboboxFetch is how a Combobox asks its URL.
type ComboboxFetch string

const (
	FetchSearch ComboboxFetch = "search" // each search goes to the server, as ?q=
	FetchOnce   ComboboxFetch = "once"   // the whole list once, searched in the browser
)

func (ComboboxFetch) Values() []ComboboxFetch { return []ComboboxFetch{FetchSearch, FetchOnce} }
