package live

import (
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
)

// Markup commented out is inert: its component tags, props and actions
// aren't compiled, and the comment doesn't reach the page.
func TestCommentedOutMarkupIsInert(t *testing.T) {
	type Shelf struct {
		Component
		Open State[bool]
	}
	tpl := `<div>
  <!-- <Missing dialog :open="FormOpen" @success="Saved">
    <slot:title>{{ icon("add", "size-4") }} {{ Nothing.Here }}</slot:title>
  </Missing> -->
  <p>{{ Open }}</p>
  <script>const s = "<!-- kept -->"</script>
  <p>{{ "<!-- printed -->" }}</p>
</div>`
	lv, err := New(Config{Templates: fstest.MapFS{"shelf.html": {Data: []byte(tpl)}}})
	if err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	lv.Page(func() any { return &Shelf{} }).ServeHTTP(rec, httptest.NewRequest("GET", "/", nil))
	out := rec.Body.String()
	if rec.Code != 200 || strings.Contains(out, "Missing") || strings.Contains(out, "FormOpen") || !strings.Contains(out, "<p>false</p>") {
		t.Fatalf("%d\n%s", rec.Code, out)
	}
	if !strings.Contains(out, "-- kept --") || !strings.Contains(out, "&lt;!-- printed --&gt;") {
		t.Fatalf("a comment's text in a script or an action is not a comment:\n%s", out)
	}
}

func TestDropComments(t *testing.T) {
	for in, want := range map[string]string{
		"a<!-- x -->b":                    "ab",
		"a<!--\nx\n-->b":                  "a\n\nb",
		"<style>/*<!--*/</style><!--x-->": "<style>/*<!--*/</style>",
		`{{ "<!--" }}<!-- y -->z`:         `{{ "<!--" }}z`,
		"<textarea><!-- t --></textarea>": "<textarea><!-- t --></textarea>",
		"a<!-- open":                      "a",
	} {
		if got := dropComments(in); got != want {
			t.Errorf("dropComments(%q) = %q, want %q", in, got, want)
		}
	}
}
