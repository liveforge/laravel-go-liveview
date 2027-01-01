package ui

import (
	"unicode/utf8"

	live "github.com/liveforge/laravel-go-liveview"
)

// Textarea is a labelled field for longer text, with Input's hint, error
// (found by Name), required mark and states. AutoGrow lets it grow with
// what is typed; MaxLength caps it and counts the characters left.
//
//	<Textarea label="Note" name="note" rows="4" max-length="500" help="The customer sees this." />
type Textarea struct {
	live.Component
	live.Pure
	Label       string
	Name        string
	Value       string
	Placeholder string
	Help        string
	Rows        int `default:"3"`
	MaxLength   int `json:"maxLength"`
	AutoGrow    bool
	Required    bool
	Disabled    bool
	ReadOnly    bool
	Error       string
	NoError     bool
	Bag         string
	ID          string
}

func (t *Textarea) InputID() string { return fieldID(t.ID, "lu-textarea-", t.Name) }

// Message is the field's error, given formError, the form's for its Name.
func (t *Textarea) Message(formError string) string {
	return fieldMessage(t.Error, t.NoError, formError)
}

// Note is what's under the field: its error, else its hint.
func (t *Textarea) Note(msg string) string {
	if msg != "" {
		return msg
	}
	return t.Help
}

// Count is the characters typed of MaxLength, as the counter shows them.
func (t *Textarea) Count() int { return utf8.RuneCountInString(t.Value) }
