package live

import (
	"encoding/json"
	"strings"
	"testing"
)

// An attribute a component passes on to its root is checked as
// html/template checks one: a script URL never reaches the page.
func TestRenderAttrsRefusesScriptURLs(t *testing.T) {
	for _, u := range []string{"javascript:alert(1)", " JavaScript:alert(1)", "java\tscript:alert(1)", "data:text/html,<script>alert(1)</script>", "vbscript:x"} {
		data := map[string]any{"$attrs": map[string]any{"href": u, "src": u}, "$order": []string{"href", "src"}}
		got, err := renderAttrs(data, nil)
		if err != nil {
			t.Fatal(err)
		}
		if string(got) != `href="#ZgotmplZ" src="#ZgotmplZ"` {
			t.Errorf("%q: got %s", u, got)
		}
	}
	for _, u := range []string{"/orders?x=1", "orders/2", "https://shop.example/a", "mailto:a@shop.example", "#top"} {
		data := map[string]any{"$attrs": map[string]any{"href": u}, "$order": []string{"href"}}
		got, _ := renderAttrs(data, nil)
		if strings.Contains(string(got), "#ZgotmplZ") {
			t.Errorf("%q refused: %s", u, got)
		}
	}
	if _, err := renderAttrs(map[string]any{"$attrs": map[string]any{"srcdoc": "<script>x</script>"}, "$order": []string{"srcdoc"}}, nil); err == nil {
		t.Error("srcdoc passed through")
	}
	// A component's own default goes through the same check.
	if got, _ := renderAttrs(nil, []any{"href", "javascript:x"}); string(got) != `href="#ZgotmplZ"` {
		t.Errorf("default: %s", got)
	}
}

// A navigation to a script address is never sent, however it was made.
func TestNavigationRefusesScriptURLs(t *testing.T) {
	for _, op := range []string{"navigate", "visit", "patch", "url"} {
		b, _ := json.Marshal(Patch{JS: []Command{{Op: op, Arg: "javascript:alert(1)"}}})
		if strings.Contains(string(b), "javascript") || !strings.Contains(string(b), `"op":"noop"`) {
			t.Errorf("%s: sent %s", op, b)
		}
		b, _ = json.Marshal(Command{Op: op, Arg: "/orders/2?tab=items"})
		if string(b) != `{"op":"`+op+`","arg":"/orders/2?tab=items"}` {
			t.Errorf("%s: a safe address became %s", op, b)
		}
	}
	// Other commands' args are theirs.
	if b, _ := json.Marshal(Command{Op: "text", Target: "#m", Arg: "javascript: is a word"}); !strings.Contains(string(b), "javascript") {
		t.Errorf("text changed: %s", b)
	}
}
