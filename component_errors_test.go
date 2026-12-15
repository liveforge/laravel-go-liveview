package live

import (
	"context"
	"strings"
	"testing"
	"testing/fstest"
)

type ErrField struct {
	Component
	Name string
	Help string
}

func (f *ErrField) Hint() string { return f.Help }

var _ = Register[ErrField]()

type errFieldPage struct{ Saved string }

func (p *errFieldPage) Template() string { return "errpage" }

func (p *errFieldPage) Save(ctx context.Context, f levelForm) error {
	if f.Name == "taken" {
		return Invalid("name", "Already taken.")
	}
	p.Saved = f.Name
	return nil
}

// A component reads the page's errors: it draws again when they change,
// as a page's own {{error}} does.
func TestAComponentReadsTheFormsErrors(t *testing.T) {
	for name, tpl := range map[string]string{
		"helper":   `<p>{{ error(Name) ?: Hint }}</p>`,
		"variable": `{{ $e := error .Name }}<p {{ if $e }}class="bad"{{ end }}>{{ if $e }}{{ $e }}{{ else }}{{ Hint }}{{ end }}</p>`,
		"bag":      `<p>{{ if error(Name, "") != "" }}{{ error(Name, "") }}{{ else }}{{ Hint }}{{ end }}</p>`,
	} {
		t.Run(name, func(t *testing.T) {
			if name == "helper" {
				tpl = `<p>{{ if error(Name) != "" }}{{ error(Name) }}{{ else }}{{ Hint }}{{ end }}</p>`
			}
			e, err := New(Config{Templates: fstest.MapFS{
				"components/err_field.html": {Data: []byte(tpl)},
				"errpage.html": {Data: []byte(`<script setup>import ErrField from "./components/err_field"</script>` +
					`<form @submit="Save"><ErrField name="name" help="Your name" /><b>{{ Saved }}</b></form>`)},
			}})
			if err != nil {
				t.Fatal(err)
			}
			s, _ := newSession(e, &errFieldPage{})
			if _, err := s.renderRoot(context.Background()); err != nil {
				t.Fatal(err)
			}
			b := newBrowser()
			b.apply(t, s.Render().Trees)
			ctx := context.Background()
			for i, step := range []struct{ name, want string }{
				{"taken", "Already taken."},
				{"Asha", "<b>Asha</b>"},
				{"taken", "Already taken."},
				{"taken", "Already taken."},
				{"Juma", "Your name"},
			} {
				p := s.Event(ctx, "Save", map[string]any{"name": step.name, "level": "1"})
				if p.Error != "" {
					t.Fatalf("step %d: %s", i, p.Error)
				}
				b.apply(t, p.Trees)
				if got := b.html("c0"); !strings.Contains(got, step.want) {
					t.Fatalf("step %d (%s): want %s in %s", i, step.name, step.want, got)
				}
			}
		})
	}
}
