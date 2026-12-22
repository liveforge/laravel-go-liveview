package devtool

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// A Go file under resources/ changes what unwatched reports, and nudge
// rewrites go.mod with the same content.
func TestUnwatchedNudge(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "resources", "views", "live")
	os.MkdirAll(dir, 0o755)
	os.WriteFile(filepath.Join(root, "go.mod"), []byte("module app\n"), 0o644)
	before := unwatched(root)
	os.WriteFile(filepath.Join(dir, "card.html"), []byte("<div></div>"), 0o644)
	if unwatched(root) != before {
		t.Fatal("a template changed unwatched")
	}
	os.WriteFile(filepath.Join(dir, "card.go"), []byte("package live\n"), 0o644)
	if unwatched(root) == before {
		t.Fatal("a Go file under resources/ went unseen")
	}
	old, _ := os.Stat(filepath.Join(root, "go.mod"))
	time.Sleep(10 * time.Millisecond)
	nudge(root)
	now, _ := os.Stat(filepath.Join(root, "go.mod"))
	b, _ := os.ReadFile(filepath.Join(root, "go.mod"))
	if string(b) != "module app\n" || !now.ModTime().After(old.ModTime()) {
		t.Fatalf("go.mod %q, %v -> %v", b, old.ModTime(), now.ModTime())
	}
	if _, err := os.Stat(filepath.Join(root, "go.mod.live")); err == nil {
		t.Fatal("left go.mod.live")
	}
}

// stamp tells every change apart: an edit, a file renamed with its time
// kept, one put back to an older version (git checkout), one removed.
func TestStamp(t *testing.T) {
	root := t.TempDir()
	at := time.Now().Add(-time.Hour)
	write := func(name, src string, at time.Time) {
		p := filepath.Join(root, name)
		os.WriteFile(p, []byte(src), 0o644)
		os.Chtimes(p, at, at)
	}
	write("a.go", "package a", at)
	write("b.go", "package a", at.Add(time.Minute))
	last := stamp(root)
	step := func(what string, change bool, do func()) {
		t.Helper()
		do()
		s := stamp(root)
		if (s != last) != change {
			t.Errorf("%s: changed is %v, want %v", what, s != last, change)
		}
		last = s
	}
	step("nothing", false, func() {})
	step("an older version", true, func() { write("a.go", "package a", at.Add(-time.Minute)) })
	step("a rename", true, func() { os.Rename(filepath.Join(root, "a.go"), filepath.Join(root, "c.go")) })
	step("another kind of file", false, func() { write("notes.txt", "x", time.Now()) })
	step("a removal", true, func() { os.Remove(filepath.Join(root, "c.go")) })
}

// The watch beside laravel dev reads the app's files when one changed,
// not at every tick.
func TestWatchReadsOnlyWhatChanged(t *testing.T) {
	root := t.TempDir()
	write := func(name, src string) {
		p := filepath.Join(root, name)
		os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("go.mod", "module app\n\ngo 1.27\n")
	write("main.go", "package main\n\nfunc main() {}\n")
	write("ui/card.go", "package ui\n\nimport live \"github.com/liveforge/laravel-go-liveview\"\n\ntype Card struct{ live.Component }\n")
	o := &overlay{root: root, dir: filepath.Join(t.TempDir(), "overlay")}
	tick := o.watch()
	tick()
	registered := func(name string) bool {
		found := false
		filepath.WalkDir(o.dir, func(p string, d os.DirEntry, err error) error {
			if b, _ := os.ReadFile(p); strings.Contains(string(b), "Register["+name+"]") {
				found = true
			}
			return nil
		})
		return found
	}
	if !registered("Card") {
		t.Fatal("the first tick registered nothing")
	}
	// A refresh would put this file back.
	kept := filepath.Join(o.dir, "root")
	settle := func() {
		for range 3 { // a nudge rewrites go.mod: one more read
			tick()
		}
	}
	settle()
	os.Remove(kept)
	tick()
	if exists(kept) {
		t.Fatal("a tick with nothing changed read the app again")
	}
	write("ui/badge.go", "package ui\n\nimport live \"github.com/liveforge/laravel-go-liveview\"\n\ntype Badge struct{ live.Component }\n")
	tick()
	if !registered("Badge") || !exists(kept) {
		t.Fatal("a new component wasn't registered")
	}
	settle()
	os.RemoveAll(o.dir)
	tick()
	if !registered("Badge") {
		t.Fatal("the overlay live clean removed wasn't written again")
	}
}
