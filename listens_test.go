package live

import (
	"context"
	"strings"
	"testing"
)

type Flyout struct {
	LiveComponent
	Name string
}

func (d *Flyout) Close(ctx context.Context) error { return Emit(ctx, "close") }

var _ = Register[Flyout]()

type flyoutPage struct{ Closed int }

func (p *flyoutPage) Template() string               { return "flyouts" }
func (p *flyoutPage) Gone(ctx context.Context) error { p.Closed++; return nil }

// A live component's script learns which of its events the caller
// handles ($on, for listens), so it sends one only when someone gets it.
func TestScriptsKnowWhichEventsTheCallerHandles(t *testing.T) {
	e, err := engineWith(t, map[string]string{
		"components/flyout.html": `<aside>{{ .Name }}</aside><script setup>if (listens("close")) push("Close")</script>`,
		"flyouts.html":           `<script setup>import Flyout from "./components/flyout"</script><main><Flyout name="heard" @close="Gone" /><Flyout name="unheard" /></main>`,
	})
	if err != nil {
		t.Fatal(err)
	}
	e.Page(Proto(&flyoutPage{}))
	s, _ := newSession(e, &flyoutPage{})
	html, err := s.renderRoot(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	heard, unheard, _ := strings.Cut(html, "unheard")
	_ = unheard
	if !strings.Contains(heard, `&#34;$on&#34;:[&#34;close&#34;]`) {
		t.Errorf("the handled close isn't listed in\n%s", heard)
	}
	if strings.Count(html, "$on") != 1 {
		t.Errorf("a flyout nobody listens to lists events:\n%s", html)
	}
}
