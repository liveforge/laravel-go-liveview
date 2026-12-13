package live

import (
	"encoding/json"
	"testing"

	"github.com/paulmanoni/laravel-go-liveview/internal/treeclient"
)

// browser is what client/live.js does with trees, in Go: it applies
// replies to its own copy, so tests can check that the copy's HTML is
// the server's.
type browser struct{ *treeclient.Browser }

func newBrowser() *browser { return &browser{treeclient.New()} }

// apply takes a reply's entries, as JSON travels.
func (b *browser) apply(t *testing.T, entries []TreeEntry) {
	t.Helper()
	raw, _ := json.Marshal(entries)
	if err := b.Apply(raw); err != nil {
		t.Fatal(err)
	}
}

func (b *browser) html(id string) string { return b.HTML(id) }

// same checks the browser's page against the session's.
func (b *browser) same(t *testing.T, s *Session) {
	t.Helper()
	if got, want := b.html("c0"), s.html(); got != want {
		t.Fatalf("browser HTML differs:\n got %s\nwant %s", got, want)
	}
}

func jsonOf(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}
