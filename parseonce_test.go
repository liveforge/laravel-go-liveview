package live

import (
	"context"
	"testing"
)

// Reported is a page that is a registered type, as laravel live:dev and
// live register make every one: it loads Rows and holds a State.
type Reported struct {
	Component
	Open State[bool] `live:"-"`
}

func (*Reported) Rows(ctx context.Context) ([]string, error) { return []string{"a"}, nil }
func (*Reported) Template() string                           { return "reported" }

var _ = Register[Reported]()

// Naming a registered page doesn't parse every template again: an app of
// forty pages would start forty parses later.
func TestARegisteredPageDoesntParseAgain(t *testing.T) {
	for _, dev := range []bool{false, true} {
		e, err := engineWith(t, map[string]string{"reported.html": `{{range .Rows}}<b>{{.}}</b>{{end}}{{if .Open}}open{{end}}`})
		if err != nil {
			t.Fatal(err)
		}
		e.cfg.Dev = dev
		first, err := e.templates()
		if err != nil {
			t.Fatal(err)
		}
		e.Page(func() any { return &Reported{} })
		if again, err := e.templates(); err != nil || again != first {
			t.Errorf("Dev %v: the page's names parsed the templates again (%v)", dev, err)
		}
	}
}
