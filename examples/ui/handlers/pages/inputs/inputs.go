package inputs

import (
	"context"
	"strings"

	live "github.com/liveforge/laravel-go-liveview"

	_ "github.com/liveforge/laravel-go-liveview/ui"
)

// Inputs shows Input's states, and a form whose handler's error shows
// under its field.
type Inputs struct {
	live.LiveComponent
	Sent string
}

// ReceiptForm is the form Send takes.
type ReceiptForm struct {
	Email string `json:"email"`
}

// Send checks the email, as any handler validating a form does.
func (i *Inputs) Send(ctx context.Context, f ReceiptForm) error {
	if !strings.Contains(f.Email, "@") {
		return live.Invalid("email", "Enter an email address, like name@example.com.")
	}
	i.Sent = f.Email
	return nil
}
