package live

import (
	"context"
	"strings"
	"testing"
)

type Fold struct {
	LiveComponent
	Title    string
	Open     State[bool] `json:"open"`
	Children Node
}

var _ = Register[Fold]()

type foldPage struct {
	View  string
	Rules bool
}

func (p *foldPage) Template() string                         { return "folds" }
func (p *foldPage) Show(ctx context.Context, v string) error { p.View = v; return nil }

// A live component reading a State it owns (passed a plain value) keeps
// change tracking right when its parent draws again: a State hashes by
// its value, not its cell, whose version every assignment moves.
func TestTrackingAStateTheComponentOwns(t *testing.T) {
	for _, c := range []struct{ name, comp, page string }{
		{"from a field", `<details {{ if .Open }}open{{ end }}><summary>{{ .Title }}</summary>{{ .Children }}</details>`, `<p>{{ .View }}</p><Fold title="a" :open=".Rules"><i>x</i></Fold>`},
		{"from a literal", `<details {{ if .Open }}open{{ end }}><summary>{{ .Title }}</summary></details>`, `<p>{{ .View }}</p><Fold title="a" open="false"></Fold>`},
		{"with a script", `<details {{ if .Open }}open{{ end }}><summary>{{ .Title }}</summary></details><script setup>let o = !!props.open</script>`, `<p>{{ .View }}</p><Fold title="a" :open=".Rules"></Fold>`},
	} {
		t.Run(c.name, func(t *testing.T) {
			e, err := engineWith(t, map[string]string{
				"components/fold.html": c.comp,
				"folds.html":           `<script setup>import Fold from "./components/fold"</script><main>` + c.page + `</main>`,
			})
			if err != nil {
				t.Fatal(err)
			}
			e.Page(Proto(&foldPage{}))
			page := &foldPage{}
			s, _ := newSession(e, page)
			if _, err := s.renderRoot(context.Background()); err != nil {
				t.Fatal(err)
			}
			b := newBrowser()
			b.apply(t, s.Render().Trees)
			// Twice: the second event finds the part kept from the first.
			for _, v := range []string{"board", "list"} {
				p := s.Event(context.Background(), "Show", map[string]any{"$args": []any{v}})
				if p.Error != "" {
					t.Fatal(p.Error)
				}
				b.apply(t, p.Trees)
			}
			page.Rules = true
			p := s.Event(context.Background(), "Show", map[string]any{"$args": []any{"open"}})
			if p.Error != "" {
				t.Fatal(p.Error)
			}
			b.apply(t, p.Trees)
			if want := "<p>open</p>"; !strings.Contains(b.html("c0"), want) {
				t.Errorf("want %s in %s", want, b.html("c0"))
			}
		})
	}
}
