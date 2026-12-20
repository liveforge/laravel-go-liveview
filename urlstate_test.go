package live

import (
	"context"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
)

type tableQuery struct {
	Search string
	Sort   string `url:"order"`
	Page   int
}

type UserTable struct {
	LiveComponent
	Query tableQuery `live:"url"`
	Seen  string
}

func (c *UserTable) Mount(ctx context.Context) error { c.Seen = c.Query.Search; return nil }
func (c *UserTable) Find(ctx context.Context, q string) error {
	c.Query.Search, c.Query.Page = q, 0
	return nil
}
func (c *UserTable) Next(ctx context.Context) error { c.Query.Page++; return nil }

var _ = Register[UserTable]()

type usersPage struct {
	Tab string `live:"url=tab"`
}

func (p *usersPage) Template() string                         { return "users" }
func (p *usersPage) Show(ctx context.Context, t string) error { p.Tab = t; return nil }

// A live:"url" field is read from the address before Mount, and an event
// that changes it replaces the address.
func TestURLFields(t *testing.T) {
	e, err := engineWith(t, map[string]string{
		"components/user_table.html": `<div>{{.Seen}}|{{.Query.Search}}|{{.Query.Sort}}|{{.Query.Page}}</div>`,
		"users.html":                 `<script setup>import UserTable from "./components/user_table"</script><p>{{.Tab}}</p><UserTable />`,
	})
	if err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	e.Page(Proto(&usersPage{})).ServeHTTP(rec, httptest.NewRequest("GET", "/users?search=bo&order=name&page=2&tab=admins&other=1", nil))
	body := rec.Body.String()
	if !strings.Contains(body, "<p>admins</p>") || !strings.Contains(body, ">bo|bo|name|2</div>") {
		t.Fatalf("first render: %s", body)
	}
	id := regexp.MustCompile(`data-lv-session="([^"]+)"`).FindStringSubmatch(body)[1]
	s := e.borrow(id, sameBrowser(httptest.NewRequest("GET", "/", nil), rec))
	s.Render()

	urlOf := func(p Patch) string {
		for _, c := range p.JS {
			if c.Op == "url" {
				return c.Arg.(string)
			}
		}
		return ""
	}
	p := s.ComponentEvent(context.Background(), "c1", "Find", map[string]any{"$args": []any{"al"}})
	if got := urlOf(p); got != "/users?order=name&other=1&search=al&tab=admins" {
		t.Fatalf("after Find: %q %+v", got, p)
	}
	p = s.Event(context.Background(), "Show", map[string]any{"$args": []any{"all"}})
	if got := urlOf(p); got != "/users?order=name&other=1&search=al&tab=all" {
		t.Fatalf("after Show: %q", got)
	}
	if p = s.Event(context.Background(), "Show", map[string]any{"$args": []any{"all"}}); urlOf(p) != "" {
		t.Fatalf("no change, yet the address moved: %+v", p.JS)
	}
	// Back: a patch to the old address sets the fields again; a key it
	// doesn't have (order) leaves its field as it is.
	p = s.patchTo(context.Background(), "/users?search=bo&page=2&tab=admins")
	if p.Error != "" || !strings.Contains(s.html(), "<p>admins</p>") || !strings.Contains(s.html(), "|bo|name|2</div>") {
		t.Fatalf("patch back: %+v %s", p, s.html())
	}
}
