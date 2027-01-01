package ui

import live "github.com/liveforge/laravel-go-liveview"

// Checkbox is a box to tick, with its label beside it and an optional
// description under the label. Like Input it shows the form's error for
// its Name by itself (Error, NoError and Bag as on Input). Unticked, the
// form sends nothing for it; ticked, it sends Value ("on" when empty).
//
//	<Checkbox name="terms" label="I accept the terms" required />
//	<Checkbox name="notify" label="Email me" description="About new products in my size." checked />
type Checkbox struct {
	live.Component
	live.Pure
	Label       string
	Description string
	Name        string
	Value       string
	Checked     bool
	// Indeterminate shows a dash: some of what it stands for is ticked.
	Indeterminate bool `json:"indeterminate"`
	Required      bool
	Disabled      bool
	Error         string
	NoError       bool
	Bag           string
	ID            string
	Children      live.Node
}

func (c *Checkbox) InputID() string { return fieldID(c.ID, "lu-check-", c.Name) }

// Message is the field's error, given formError, the form's for its Name.
func (c *Checkbox) Message(formError string) string {
	return fieldMessage(c.Error, c.NoError, formError)
}

// Switch is an on/off control in a Checkbox's place, for a setting that
// takes effect as it changes. It takes the same props.
//
//	<Switch name="alerts" label="Stock alerts" description="A message when an item is back." checked />
type Switch struct {
	live.Component
	live.Pure
	Label       string
	Description string
	Name        string
	Value       string
	Checked     bool
	Required    bool
	Disabled    bool
	Error       string
	NoError     bool
	Bag         string
	ID          string
	Children    live.Node
}

func (s *Switch) InputID() string { return fieldID(s.ID, "lu-switch-", s.Name) }

// Message is the field's error, given formError, the form's for its Name.
func (s *Switch) Message(formError string) string {
	return fieldMessage(s.Error, s.NoError, formError)
}
