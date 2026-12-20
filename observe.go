package live

import (
	"context"
	"encoding/json"
	"fmt"
	"html/template"
	"log/slog"
	"net/http"
	"reflect"
	"sort"
	"strings"
	"sync"
	"time"
)

// Observer hears every event a page runs, for metrics: Config.Observer.
// The liveotel package adapts one to OpenTelemetry.
type Observer interface {
	Event(ctx context.Context, e EventStats)
}

// EventStats is one event as it ran.
type EventStats struct {
	Session   string        // the session's id
	Page      string        // the page's type, like "*orders.List"
	Component string        // the live component's DOM id, "" for the page
	Handler   string        // like "Save"; "$set" for a bound field
	Duration  time.Duration // the handler and the render
	Bytes     int           // the reply's size, as JSON
	Error     string        // the visitor's text when it failed
}

// observe reports an event to slog (at Debug) and Config.Observer, and
// keeps it for the debug page.
func (s *Session) observe(ctx context.Context, cid, name string, start time.Time, p Patch) {
	debug := slog.Default().Enabled(ctx, slog.LevelDebug)
	if s.e.cfg.Observer == nil && !debug && !s.e.cfg.Dev {
		return
	}
	b, _ := json.Marshal(p)
	st := EventStats{Session: s.id, Page: fmt.Sprintf("%T", s.page), Component: cid, Handler: name, Duration: time.Since(start), Bytes: len(b), Error: p.Error}
	if debug {
		attrs := []any{"page", st.Page, "handler", st.Handler, "took", st.Duration, "bytes", st.Bytes}
		if cid != "" {
			attrs = append(attrs, "component", cid)
		}
		if st.Error != "" {
			attrs = append(attrs, "error", st.Error)
		}
		slog.DebugContext(ctx, "live event", attrs...)
	}
	if s.e.cfg.Observer != nil {
		s.e.cfg.Observer.Event(ctx, st)
	}
	s.e.recent.add(st, time.Now())
}

// recentEvents are the last events, for the debug page.
type recentEvents struct {
	mu   sync.Mutex
	list []recentEvent
}

type recentEvent struct {
	EventStats
	At time.Time
}

const recentMax = 200

func (r *recentEvents) add(st EventStats, at time.Time) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.list = append(r.list, recentEvent{st, at})
	if len(r.list) > recentMax {
		r.list = r.list[len(r.list)-recentMax:]
	}
}

func (r *recentEvents) of(sid string) []recentEvent {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []recentEvent
	for i := len(r.list) - 1; i >= 0; i-- {
		if sid == "" || r.list[i].Session == sid {
			out = append(out, r.list[i])
		}
	}
	return out
}

// Debug serves a page about the engine's sessions, mounted as pprof is:
//
//	http.Handle("/_live/debug/", lv.Debug())
//
// It lists the sessions, and for each its components, its page's
// fields and its recent events (handler, time, bytes). Field values are
// the app's data, so it answers only with Config.Dev; elsewhere it is
// a 404.
func (e *Engine) Debug() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !e.cfg.Dev {
			http.NotFound(w, r)
			return
		}
		var s *Session
		if id := r.URL.Query().Get("s"); id != "" {
			if s = e.sessionByID(id); s == nil {
				http.NotFound(w, r)
				return
			}
		}
		e.securePage(w)
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		_ = debugTmpl.ExecuteTemplate(w, "head", nonceOf(e.withNonce(r).Context()))
		if s != nil {
			_ = debugTmpl.ExecuteTemplate(w, "session", e.describeSession(s))
			return
		}
		_ = debugTmpl.ExecuteTemplate(w, "list", map[string]any{"Sessions": e.sessionList(), "Events": e.recent.of("")})
	})
}

func (e *Engine) sessionByID(id string) *Session {
	for _, m := range []*sync.Map{&e.sockets, &e.pending} {
		if v, ok := m.Load(id); ok {
			return v.(*pendingSession).s
		}
	}
	return nil
}

type debugSession struct {
	ID, Page, Transport string
	Expires             string
	Components          []debugComponent
	Fields              []debugField
	Events              []recentEvent
}

type debugComponent struct{ Path, CID, Type string }

type debugField struct{ Name, Type, Value string }

func (e *Engine) sessionList() []debugSession {
	var out []debugSession
	seen := map[string]bool{}
	for _, m := range []*sync.Map{&e.sockets, &e.pending} {
		m.Range(func(k, v any) bool {
			p := v.(*pendingSession)
			if seen[p.s.id] {
				return true
			}
			seen[p.s.id] = true
			d := debugSession{ID: p.s.id, Page: fmt.Sprintf("%T", p.s.page), Transport: p.s.tr}
			if m == &e.sockets {
				d.Transport = "websocket (open)"
			} else if !p.expires.IsZero() {
				d.Expires = time.Until(p.expires).Round(time.Second).String()
			}
			out = append(out, d)
			return true
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

func (e *Engine) describeSession(s *Session) debugSession {
	s.mu.Lock()
	d := debugSession{ID: s.id, Page: fmt.Sprintf("%T", s.page), Transport: s.tr, Fields: fieldsOf(s.page)}
	for path, en := range s.comps {
		d.Components = append(d.Components, debugComponent{Path: path, CID: en.cid, Type: fmt.Sprintf("%T", en.inst.Interface())})
	}
	s.mu.Unlock()
	sort.Slice(d.Components, func(i, j int) bool { return d.Components[i].Path < d.Components[j].Path })
	d.Events = e.recent.of(s.id)
	return d
}

// fieldsOf lists a struct's exported fields and their values.
func fieldsOf(v any) []debugField {
	rv := reflect.ValueOf(v)
	for rv.Kind() == reflect.Pointer && !rv.IsNil() {
		rv = rv.Elem()
	}
	if rv.Kind() != reflect.Struct {
		return nil
	}
	var out []debugField
	for i := 0; i < rv.NumField(); i++ {
		f := rv.Type().Field(i)
		if !f.IsExported() || f.Anonymous {
			continue
		}
		val := fmt.Sprintf("%+v", rv.Field(i).Interface())
		if len(val) > 500 {
			val = val[:500] + "…"
		}
		out = append(out, debugField{Name: f.Name, Type: f.Type.String(), Value: val})
	}
	return out
}

var debugTmpl = template.Must(template.New("").Funcs(template.FuncMap{
	"ago":   func(t time.Time) string { return time.Since(t).Round(time.Millisecond).String() },
	"short": func(id string) string { return strings.TrimSpace(id[:min(8, len(id))]) },
}).Parse(`
{{define "head"}}<!doctype html><meta charset="utf-8"><title>live debug</title>
<style{{with .}} nonce="{{.}}"{{end}}>body{font:14px system-ui;margin:2em;color:#222}table{border-collapse:collapse;margin:1em 0}td,th{border-bottom:1px solid #ddd;padding:4px 10px;text-align:left;vertical-align:top}code{font:12px ui-monospace,monospace}.err{color:#b00}</style>{{end}}
{{define "events"}}<table><tr><th>ago</th><th>handler</th><th>component</th><th>took</th><th>bytes</th><th>error</th></tr>
{{range .}}<tr><td>{{ago .At}}</td><td><code>{{.Handler}}</code></td><td>{{.Component}}</td><td>{{.Duration}}</td><td>{{.Bytes}}</td><td class="err">{{.Error}}</td></tr>{{end}}</table>{{end}}
{{define "list"}}<h1>Live sessions</h1>
<table><tr><th>session</th><th>page</th><th>transport</th><th>expires in</th></tr>
{{range .Sessions}}<tr><td><a href="?s={{.ID}}"><code>{{short .ID}}</code></a></td><td><code>{{.Page}}</code></td><td>{{.Transport}}</td><td>{{.Expires}}</td></tr>{{else}}<tr><td colspan="4">none</td></tr>{{end}}</table>
<h2>Recent events</h2>{{template "events" .Events}}{{end}}
{{define "session"}}<p><a href="?">All sessions</a></p><h1><code>{{.Page}}</code></h1>
<p>Session <code>{{.ID}}</code>, {{.Transport}}</p>
<h2>Fields</h2><table>{{range .Fields}}<tr><td><code>{{.Name}}</code></td><td><code>{{.Type}}</code></td><td><code>{{.Value}}</code></td></tr>{{end}}</table>
<h2>Live components</h2><table><tr><th>path</th><th>id</th><th>type</th></tr>{{range .Components}}<tr><td><code>{{.Path}}</code></td><td>{{.CID}}</td><td><code>{{.Type}}</code></td></tr>{{else}}<tr><td colspan="3">none</td></tr>{{end}}</table>
<h2>Recent events</h2>{{template "events" .Events}}{{end}}`))
