package live

import (
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
)

// The minified script is of live.js as it is.
func TestMinifiedClientIsCurrent(t *testing.T) {
	sum := sha256.Sum256(clientJS)
	if first, _, _ := strings.Cut(string(clientMin), "\n"); first != "// live.js "+hex.EncodeToString(sum[:]) {
		t.Fatal("client/live.js changed: run go generate .")
	}
	for _, name := range []string{"__LIVE_PREFIX__", "__LIVE_MAX_UPLOAD__"} {
		if strings.Count(string(clientMin), name) != strings.Count(string(clientJS), name) {
			t.Errorf("%s isn't in the minified script as in the source", name)
		}
	}
}

// Development serves the script as written.
func TestDevServesTheClientAsWritten(t *testing.T) {
	for dev, want := range map[bool]bool{true: true, false: false} {
		e, err := New(Config{Dev: dev, Templates: fstest.MapFS{"page.html": {Data: []byte("<p>x</p>")}}})
		if err != nil {
			t.Fatal(err)
		}
		rec := httptest.NewRecorder()
		e.Runtime().ServeHTTP(rec, httptest.NewRequest("GET", "/_live/live.js", nil))
		if got := strings.Contains(rec.Body.String(), "// The page's Content-Security-Policy nonce"); rec.Code != http.StatusOK || got != want {
			t.Errorf("Dev %v: the source is served: %v", dev, got)
		}
	}
}
