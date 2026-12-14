package pages

import live "github.com/paulmanoni/laravel-go-liveview"

// SiteLayout wraps the pages of this folder; admin/ has its own.
type SiteLayout struct {
	live.Layout
	Title    string
	Children live.Node
}

var _ = live.Register[SiteLayout]()
