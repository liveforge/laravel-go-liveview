package ui_test

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
	"testing/fstest"

	live "github.com/liveforge/laravel-go-liveview"
	"github.com/liveforge/laravel-go-liveview/ui"
)

// How fast a page like an app's draws and answers: a table of rows, plain
// and with the kit's components. Run it before and after a change to how
// pages render:
//
//	LIVE_VERIFY=0 go test -run xxx -bench . -benchmem ./ui

type person struct {
	ID                            int
	Name, Email, Region, State, T string
}
type realPage struct {
	Clicks int
	Pg     int
	N      int
}

func (*realPage) Template() string { return "real" }
func (p *realPage) Rows(ctx context.Context) (ui.Rows[person], error) {
	var out []person
	for i := range p.N {
		k := p.Pg*p.N + i
		out = append(out, person{k, fmt.Sprint("Person ", k), fmt.Sprintf("p%d@example.com", k), "Dodoma", "Started", "09:00"})
	}
	return ui.Rows[person]{Items: out, Total: p.N * 10, Query: ui.TableQuery{Page: p.Pg + 1, PerPage: p.N}}, nil
}
func (p *realPage) Click() { p.Clicks++ }
func (p *realPage) Turn(ctx context.Context) error {
	p.Pg = (p.Pg + 1) % 9
	live.Reload(ctx, "Rows")
	return nil
}
func (p *realPage) Del(id int) {}

const realTpl = `<script setup>
import { Badge, Button, DataTable, DropdownMenu, MenuItem, MenuSeparator } from "live/ui"
</script>
<main><h1>People</h1><p>{{ Clicks }}</p><Button @click="Click">Click</Button><Button @click="Turn">Turn</Button>
<DataTable :rows="Rows" noun="person">
<slot:column key="name" label="Name" sortable v-slot="{ row }">{{ row.Name }}</slot:column>
<slot:column key="email" label="Email" sortable v-slot="{ row }">{{ row.Email }}</slot:column>
<slot:column key="region" label="Region" v-slot="{ row }">{{ row.Region }}</slot:column>
<slot:column key="state" label="State" v-slot="{ row }"><Badge tone="success">{{ row.State }}</Badge></slot:column>
<slot:column key="time" label="Time" v-slot="{ row }">{{ row.T }}</slot:column>
<slot:column label="Actions" v-slot="{ row }"><DropdownMenu><slot:trigger>Actions</slot:trigger>
<MenuItem @click="Del(row.ID)">Details</MenuItem><MenuItem @click="Del(row.ID)">Edit</MenuItem><MenuSeparator /><MenuItem tone="danger" @click="Del(row.ID)">Delete</MenuItem></DropdownMenu></slot:column>
</DataTable></main>`

const plainTpl = `<script setup>
const open = ref(false)
</script>
<main><button id="ref" @click="open = !open">r</button><i id="o">{{ open ? "yes" : "no" }}</i><h1>People</h1><p>{{ Clicks }}</p><button @click="Click">Click</button><button @click="Turn">Turn</button>
<table><tr :for="_, row := range Rows.Items" id="r{{ row.ID }}"><td>{{ row.Name }}</td><td>{{ row.Email }}</td><td>{{ row.Region }}</td><td><span class="badge">{{ row.State }}</span></td><td>{{ row.T }}</td>
<td><div class="menu"><button>Actions</button><div><button @click="Del(row.ID)">Details</button><button @click="Del(row.ID)">Edit</button><button @click="Del(row.ID)">Delete</button></div></div></td></tr></table></main>`

func realApp(b *testing.B, tpl string, n, extra int) http.Handler {
	fs := fstest.MapFS{"real.html": {Data: []byte(tpl)}}
	for i := range extra {
		fs[fmt.Sprintf("aa%03d.html", i)] = &fstest.MapFile{Data: []byte("<p>x</p>")}
	}
	e, err := live.New(live.Config{Templates: fs, NoOwnerCookie: true, MaxSessions: -1, EventRate: -1})
	if err != nil {
		b.Fatal(err)
	}
	mux := http.NewServeMux()
	mux.Handle("/", e.Page(func() any { return &realPage{N: n} }))
	mux.Handle("/_live/", e.Runtime())
	return mux
}

func get(h http.Handler) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", "/", nil))
	return w
}

func bothWays(b *testing.B, fn func(b *testing.B, tpl string, n int)) {
	for _, k := range []struct {
		name, tpl string
	}{{"plain", plainTpl}, {"kit", realTpl}} {
		for _, n := range []int{10, 50} {
			b.Run(fmt.Sprint(k.name, n), func(b *testing.B) { fn(b, k.tpl, n) })
		}
	}
}

func BenchmarkFirst(b *testing.B) {
	bothWays(b, func(b *testing.B, tpl string, n int) {
		h := realApp(b, tpl, n, 0)
		w := get(h)
		b.ReportMetric(float64(w.Body.Len()), "bytes")
		b.ReportAllocs()
		b.ResetTimer()
		for range b.N {
			if get(h).Code != 200 {
				b.Fatal("code")
			}
		}
		b.ReportMetric(float64(w.Body.Len()), "bytes")
	})
}

func BenchmarkFirstAmong200Templates(b *testing.B) {
	h := realApp(b, realTpl, 10, 200)
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		get(h)
	}
}

var sidRe = regexp.MustCompile(`data-lv-session="([^"]+)"`)

func event(b *testing.B, name string) {
	bothWays(b, func(b *testing.B, tpl string, n int) {
		h := realApp(b, tpl, n, 0)
		sid := sidRe.FindStringSubmatch(get(h).Body.String())[1]
		ref, size := 0, 0
		post := func(msg string) {
			ref++
			r := httptest.NewRequest("POST", "/_live/s/"+sid, strings.NewReader(fmt.Sprintf(msg, ref)))
			r.Header.Set("Content-Type", "application/json")
			w := httptest.NewRecorder()
			h.ServeHTTP(w, r)
			if w.Code != 200 || bytes.Contains(w.Body.Bytes(), []byte(`"error"`)) {
				x, _ := io.ReadAll(w.Body)
				b.Fatal(w.Code, string(x))
			}
			size = w.Body.Len()
		}
		post(`{"t":"join","ref":%d}`)
		b.ReportAllocs()
		b.ResetTimer()
		for range b.N {
			post(`{"t":"event","name":"` + name + `","ref":%d,"args":{}}`)
		}
		b.ReportMetric(float64(size), "bytes")
	})
}

func BenchmarkClick(b *testing.B) { event(b, "Click") }
func BenchmarkNext(b *testing.B) {
	event(b, "Turn")
}
