// Package admin holds pages with a layout of their own folder.
package admin

import (
	"embed"

	live "github.com/paulmanoni/laravel-go-liveview"
)

// AdminLayout wraps the pages of this folder and below.
type AdminLayout struct {
	live.Layout
	Title    string
	Children live.Node
}

// Users is a page in the folder.
type Users struct {
	live.Component
}

//go:embed *.html
var files embed.FS

var (
	_ = live.Register[AdminLayout]()
	_ = live.Register[Users]()
	_ = live.Files(files)
)
