package livelaravel

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"sync"

	live "github.com/paulmanoni/laravel-go-liveview"
)

// manifests are where a Vite build writes its manifest, under public/.
var manifests = []string{"build/.vite/manifest.json", "build/manifest.json"}

// publicDir is where the Vite manifest and hot file are read: public/
// when it has a build or a running dev server, else a copy of the
// manifest from the embedded public directory (Config.Public, else the
// one live.Public registered), so a binary deployed alone still loads
// its assets.
type publicDir struct {
	fsys fs.FS
	base string // the app's public directory; "" is public

	once sync.Once
	tmp  string
}

// files is the embedded public directory, looked up when first needed:
// the package that registers it may initialize after New runs.
func (d *publicDir) files() fs.FS {
	if d == nil {
		return nil
	}
	if d.fsys != nil {
		return d.fsys
	}
	return live.PublicFiles()
}

func (d *publicDir) path() string {
	if d == nil || d.base == "" {
		return "public"
	}
	return d.base
}

func (d *publicDir) dir() string {
	base := d.path()
	fsys := d.files()
	if fsys == nil || onDisk(base) {
		return base
	}
	d.once.Do(func() {
		for _, m := range manifests {
			b, err := fs.ReadFile(fsys, m)
			if err != nil {
				continue
			}
			tmp, err := os.MkdirTemp("", "livelaravel-public")
			if err != nil {
				return
			}
			p := filepath.Join(tmp, filepath.FromSlash(m))
			if os.MkdirAll(filepath.Dir(p), 0o755) == nil && os.WriteFile(p, b, 0o644) == nil {
				d.tmp = tmp
			}
			return
		}
	})
	if d.tmp != "" {
		return d.tmp
	}
	return base
}

// materialize writes the embedded manifest into the app's public
// directory when the binary runs without one, as deployed alone: the
// framework's own {{vite}} (Inertia's pages) reads it from there, and
// serves the files from the embed. A public directory that exists, as
// in a checkout, is left alone.
func (d *publicDir) materialize() error {
	base := d.path()
	fsys := d.files()
	if fsys == nil {
		return nil
	}
	if _, err := os.Stat(base); !errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	for _, m := range manifests {
		b, err := fs.ReadFile(fsys, m)
		if err != nil {
			continue
		}
		p := filepath.Join(base, filepath.FromSlash(m))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			return err
		}
		return os.WriteFile(p, b, 0o644)
	}
	return nil
}

// onDisk reports whether dir has a Vite build or a dev server's hot file.
func onDisk(dir string) bool {
	for _, p := range append([]string{"hot"}, manifests...) {
		if _, err := os.Stat(filepath.Join(dir, filepath.FromSlash(p))); err == nil {
			return true
		}
	}
	return false
}
