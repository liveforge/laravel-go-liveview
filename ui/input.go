package ui

import live "github.com/liveforge/laravel-go-liveview"

// Input is a labelled text field: its label, the <input>, and below it a
// hint or its error. In a form sent with @submit, pass the error the
// handler returned for the field with the error helper. Attributes the
// caller adds (@input, autocomplete, min, maxlength) land on the <input>.
//
//	<form @submit="Save">
//	  <Input label="Email" name="email" type="email" required :error='error("email")'
//	         help="We'll send the receipt here." />
//	  <Input label="Phone" name="phone" prefix="+255" />
//	</form>
type Input struct {
	live.Component
	live.Pure
	Label       string
	Name        string
	Type        InputType `default:"text"`
	Value       string
	Placeholder string
	// Help is a hint under the field, hidden while there's an Error.
	Help string
	// Error is the field's error. Left out, the field shows the form's
	// error for its Name, as the handler or validation returned it; NoError
	// turns that off, and Bag picks the form's error bag when a page has
	// two forms with the same field names.
	Error    string
	NoError  bool
	Bag      string
	Required bool
	Disabled bool
	ReadOnly bool
	// Prefix and Suffix are text inside the field's edges, such as a
	// currency or a unit.
	Prefix string
	Suffix string
	// ID is the input's id; it defaults to one made from Name.
	ID string
	// Min and Max bound a number, or a date or time as ISO (2026-01-01).
	Min string
	Max string
	// Start and End (<slot:start>, <slot:end>) sit inside the box at its
	// edges: a search icon, a shortcut, a button. With them an Input is an
	// input group.
	Start live.Node
	End   live.Node
}

// Picks is whether the field is a DatePicker: the date and time types.
func (i *Input) Picks() bool {
	switch i.Type {
	case Date, DateTime, Time, Month, Year:
		return true
	}
	return false
}

// Mode is the DatePicker's mode for the type.
func (i *Input) Mode() PickerMode { return PickerMode(i.Type) }

// NoteID is the id of the text under the field when there is one.
func (i *Input) NoteID(msg string) string {
	if i.Note(msg) == "" || i.InputID() == "" {
		return ""
	}
	return i.InputID() + "-note"
}

// InputID is the <input>'s id, which the label and the hint point at.
func (i *Input) InputID() string {
	if i.ID != "" {
		return i.ID
	}
	if i.Name != "" {
		return "lu-input-" + i.Name
	}
	return ""
}

// Message is the field's error: Error when given, else formError, the
// form's error for its Name.
func (i *Input) Message(formError string) string {
	if i.Error != "" || i.NoError {
		return i.Error
	}
	return formError
}

// Note is what's under the field: its error, else its hint.
func (i *Input) Note(msg string) string {
	if msg != "" {
		return msg
	}
	return i.Help
}

// InputType is the kind of value an Input takes.
type InputType string

const (
	Text     InputType = "text"
	Email    InputType = "email"    // checked for an @ by the browser
	Password InputType = "password" // hidden as it's typed
	Number   InputType = "number"
	Tel      InputType = "tel" // phone keypad on mobile
	URL      InputType = "url"
	Search   InputType = "search"
	Date     InputType = "date"     // a DatePicker: 2026-12-15
	DateTime InputType = "datetime" // a DatePicker with a time: 2026-12-15T14:30
	Time     InputType = "time"     // a DatePicker's clock: 14:30
	Month    InputType = "month"    // a DatePicker's months: 2026-12
	Year     InputType = "year"     // a DatePicker's years: 2026
)

func (InputType) Values() []InputType {
	return []InputType{Text, Email, Password, Number, Tel, URL, Search, Date, DateTime, Time, Month, Year}
}
