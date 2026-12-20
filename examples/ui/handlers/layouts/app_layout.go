package layouts

import live "github.com/liveforge/laravel-go-liveview"

// AppLayout is the document the live pages render in: the only layout,
// so every page uses it. The page is its Children.
type AppLayout struct {
	live.Layout
	Title    string
	Children live.Node
}
