package ui

import live "github.com/liveforge/laravel-go-liveview"

// DatePicker picks a date, a date and time, a time, a month or a year. It
// is the browser's own field until its script runs, so a form works
// without JavaScript; then it is a text box that takes what the user
// types (15/12/2026, 14:30, Dec 2026) with a calendar under it. Either
// way the form sends ISO: 2026-12-15, 2026-12-15T14:30, 14:30, 2026-12
// or 2026. Value, Min and Max are written the same way. Input draws one
// for its date and time types.
//
//	<DatePicker name="starts" mode="datetime" min="2026-01-01" />
type DatePicker struct {
	live.Component
	live.Pure
	Name  string
	Value string     `json:"value"`
	Mode  PickerMode `json:"mode" default:"date"`
	Min   string     `json:"min"`
	Max   string     `json:"max"`
	// MinuteStep is the gap between the minutes the picker lists; any
	// minute can still be typed.
	MinuteStep  int `json:"minuteStep" default:"5"`
	Placeholder string
	Required    bool
	Disabled    bool
	ReadOnly    bool
	// Invalid marks the field as failing; DescribedBy is the id of the
	// text that explains it. Input sets both.
	Invalid     bool
	DescribedBy string
	ID          string
}

// PickerMode is what a DatePicker picks.
type PickerMode string

const (
	DateMode     PickerMode = "date"     // a day: 2026-12-15
	DateTimeMode PickerMode = "datetime" // a day and a time: 2026-12-15T14:30
	TimeMode     PickerMode = "time"     // a time of day: 14:30
	MonthMode    PickerMode = "month"    // a month of a year: 2026-12
	YearMode     PickerMode = "year"     // a year: 2026
)

func (PickerMode) Values() []PickerMode {
	return []PickerMode{DateMode, DateTimeMode, TimeMode, MonthMode, YearMode}
}

// NativeType is the browser's field for the mode, drawn before the script
// runs.
func (p *DatePicker) NativeType() string {
	switch p.Mode {
	case DateTimeMode:
		return "datetime-local"
	case TimeMode, MonthMode:
		return string(p.Mode)
	case YearMode:
		return "number"
	}
	return "date"
}

// Hint is the placeholder: the one given, else the format to type.
func (p *DatePicker) Hint() string {
	if p.Placeholder != "" {
		return p.Placeholder
	}
	switch p.Mode {
	case DateTimeMode:
		return "dd/mm/yyyy hh:mm"
	case TimeMode:
		return "hh:mm"
	case MonthMode:
		return "mm/yyyy"
	case YearMode:
		return "yyyy"
	}
	return "dd/mm/yyyy"
}
