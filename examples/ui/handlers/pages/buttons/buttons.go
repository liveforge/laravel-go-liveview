package buttons

import (
	"context"
	"time"

	live "github.com/liveforge/laravel-go-liveview"

	_ "github.com/liveforge/laravel-go-liveview/ui"
)

// Buttons shows Button's variants, sizes and states: busy while a
// handler runs, and loading while a job the server tracks runs.
type Buttons struct {
	live.LiveComponent
	Saves     int
	Sends     int
	Importing bool
}

// Pause is how long Save and Send take, so the spinner shows.
var Pause = 1200 * time.Millisecond

// Save is slow, as a real save can be; the button is busy until it ends.
func (b *Buttons) Save(context.Context) error { time.Sleep(Pause); b.Saves++; return nil }

// Send is a form's handler; its submit button is busy until it ends.
func (b *Buttons) Send(context.Context) error { time.Sleep(Pause); b.Sends++; return nil }

// Import starts a job the server tracks; Loading holds the spinner.
func (b *Buttons) Import(context.Context) error { b.Importing = true; return nil }

// Finish ends it.
func (b *Buttons) Finish(context.Context) error { b.Importing = false; return nil }
