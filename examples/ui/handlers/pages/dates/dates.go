package dates

import (
	"context"
	"fmt"
	"time"

	live "github.com/liveforge/laravel-go-liveview"

	_ "github.com/liveforge/laravel-go-liveview/ui"
)

// Dates shows DatePicker in each mode, on its own and through Input, and
// a form whose handler reads the ISO values the pickers send.
type Dates struct {
	live.LiveComponent
	Got string
}

// DeliveryForm is the form Book takes.
type DeliveryForm struct {
	Day    string `json:"day"`
	Starts string `json:"starts"`
	At     string `json:"at"`
	Month  string `json:"month"`
	Year   string `json:"year"`
}

// Book checks the dates as a handler would and shows what it read.
func (d *Dates) Book(ctx context.Context, f DeliveryForm) error {
	day, err := time.Parse(time.DateOnly, f.Day)
	if err != nil {
		return live.Invalid("day", "Pick the delivery day.")
	}
	if day.Weekday() == time.Saturday || day.Weekday() == time.Sunday {
		return live.Invalid("day", "We deliver Monday to Friday.")
	}
	if _, err := time.Parse("2006-01-02T15:04", f.Starts); err != nil {
		return live.Invalid("starts", "Pick when the call starts.")
	}
	d.Got = fmt.Sprintf("day=%s starts=%s at=%s month=%s year=%s", f.Day, f.Starts, f.At, f.Month, f.Year)
	return nil
}
