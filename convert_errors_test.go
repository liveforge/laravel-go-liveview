package live

import (
	"context"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
)

type tagsPage struct {
	Tags  []string
	Count int `live:"client"`
}

func (p *tagsPage) Template() string                                 { return "tags_page" }
func (p *tagsPage) SetTags(ctx context.Context, tags []string) error { p.Tags = tags; return nil }

// A value that doesn't convert shows plainly; the decoder's text, with
// Go's type names, only in Dev.
func TestConvertErrorPlain(t *testing.T) {
	for _, dev := range []bool{false, true} {
		e, err := New(Config{Dev: dev, Templates: fstest.MapFS{"tags_page.html": {Data: []byte(`<p @click="SetTags">{{len .Tags}}</p>`)}}})
		if err != nil {
			t.Fatal(err)
		}
		s, _ := newSession(e, &tagsPage{})
		s.renderRoot(context.Background())
		ctx := context.Background()
		for _, c := range []struct {
			name string
			args map[string]any
			want string
		}{
			{"SetTags", map[string]any{"$args": []any{"x"}}, "live: SetTags argument 1: must be a list"},
			{SetEvent, map[string]any{"field": "Count", "value": []any{1.0}}, "live: Count: must be a number"},
		} {
			p := s.Event(ctx, c.name, c.args)
			if dev {
				if !strings.Contains(p.Error, "json: cannot unmarshal") {
					t.Errorf("dev %s: %q", c.name, p.Error)
				}
			} else if p.Error != c.want {
				t.Errorf("%s: %q, want %q", c.name, p.Error, c.want)
			}
		}
	}
}

// Origin must match the request's scheme as well as its host, where the
// scheme is known: TLS, or a proxy's X-Forwarded-Proto.
func TestSameOriginScheme(t *testing.T) {
	for _, c := range []struct {
		url, origin, proto string
		ok                 bool
	}{
		{"http://app.test/", "http://app.test", "", true},
		{"http://app.test/", "https://app.test", "", true}, // scheme not known
		{"https://app.test/", "https://app.test", "", true},
		{"https://app.test/", "http://app.test", "", false},
		{"https://app.test/", "http://app.test", "http", false}, // TLS wins
		{"http://app.test/", "https://app.test", "https", true},
		{"http://app.test/", "http://app.test", "https", false},
		{"http://app.test/", "https://app.test", "HTTPS, http", true},
		{"http://app.test/", "http://evil.test", "", false},
	} {
		r := httptest.NewRequest("POST", c.url, nil)
		r.Header.Set("Origin", c.origin)
		if c.proto != "" {
			r.Header.Set("X-Forwarded-Proto", c.proto)
		}
		if got := sameOrigin(r); got != c.ok {
			t.Errorf("%s from %s (proto %q): %v, want %v", c.url, c.origin, c.proto, got, c.ok)
		}
	}
}
