package live

import (
	"io/fs"
	"sync/atomic"
)

var public atomic.Pointer[fs.FS]

// Public registers the app's public directory, embedded, for a binary
// deployed without it. laravel live:dev and live:build find the
// embed.FS variable in public/ and write the call into its
// zz_live_register.go, so an app needn't make it:
//
//	//go:embed all:*
//	var files embed.FS
//	var _ = live.Public(files)
//
// Config.Public, when set, wins.
func Public(fsys fs.FS) struct{} {
	public.Store(&fsys)
	return struct{}{}
}

// PublicFiles is the public directory Public registered, or nil.
func PublicFiles() fs.FS {
	if p := public.Load(); p != nil {
		return *p
	}
	return nil
}
