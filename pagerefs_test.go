package live

import (
	"context"
	"testing"
	"testing/fstest"
	"time"
)

// A page's refs are its template's as it is now: those of a page that
// didn't load when the app started, and one added since.
func TestRefsFollowTheTemplate(t *testing.T) {
	at := time.Now()
	files := fstest.MapFS{}
	write := func(name, src string) {
		at = at.Add(time.Second)
		files[name] = &fstest.MapFile{Data: []byte(src), ModTime: at}
	}
	const head = "<script setup>\nconst editing = ref(1)\n"
	write("script.html", head+"</script>\n<p title=\"{{print 'name'}}\">{{ editing }}</p>")
	e, err := New(Config{Templates: files, Dev: true})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.checkHandlers(&scriptPage{}); err != nil {
		t.Fatal(err)
	}
	s, _ := newSession(e, &scriptPage{})
	send := func(ref string) string {
		return s.Event(context.Background(), refsEvent, map[string]any{ref: 2.0}).Error
	}

	if msg := send("editing"); msg == "" || msg == `live: the page's script has no ref "editing"` {
		t.Errorf("a broken template's own error isn't told: %q", msg)
	}
	write("script.html", head+"</script>\n<p title=\"{{print \"x\"}}\">{{ editing }}</p>")
	if msg := send("editing"); msg != "" {
		t.Errorf("once fixed: %s", msg)
	}
	if msg := send("later"); msg == "" {
		t.Error("a ref there isn't was taken")
	}
	write("script.html", head+"const later = ref(0)\n</script>\n<p>{{ editing }}{{ later }}</p>")
	if msg := send("later"); msg != "" {
		t.Errorf("a ref added since: %s", msg)
	}
}
