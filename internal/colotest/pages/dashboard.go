// Package pages holds co-located pages for the colotest suite.
package pages

import (
	"context"
	"embed"

	live "github.com/liveforge/laravel-go-liveview"
)

// Dashboard is a live page: a live component like any other.
type Dashboard struct {
	live.LiveComponent
	Count int
}

func (d *Dashboard) Add(ctx context.Context) error { d.Count++; return nil }

// About is a stateless page.
type About struct {
	live.Component
	Title string
}

// Report is a page written in Go syntax, a prop and a bound attribute
// included.
type Report struct {
	live.Component
	Heading string
	Note    string
	Wide    bool
}

// Basket is a live page whose setup is a browser script (#147).
type Basket struct {
	live.LiveComponent
	Items []string
}

func (b *Basket) Place(ctx context.Context, f struct{ Item string }) error {
	b.Items = append(b.Items, f.Item)
	return nil
}

type PortalLayout struct{ live.Component }

var _ = live.Register[PortalLayout]()

//go:embed *.html
var files embed.FS

var (
	_ = live.Register[Dashboard]()
	_ = live.Register[About]()
	_ = live.Register[Report]()
	_ = live.Register[Basket]()
	_ = live.Files(files)
)
