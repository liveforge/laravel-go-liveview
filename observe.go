package live

import (
	"context"
	"encoding/json"
	"fmt"
	"html/template"
	"log/slog"
	"maps"
	"net/http"
	"reflect"
	"regexp"
	"slices"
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
func (s *Session) observe(ctx context.Context, cid, owner, name string, start time.Time, p Patch) {
	debug := slog.Default().Enabled(ctx, slog.LevelDebug)
	if s.e.cfg.Observer == nil && !debug && !s.e.cfg.Dev {
		return
	}
	page := s.address() // before the lock below
	b, _ := json.Marshal(p)
	st := EventStats{Session: s.id, Page: fmt.Sprintf("%T", s.page), Component: cid, Handler: name, Duration: time.Since(start), Bytes: len(b), Error: p.Error}
	if s.e.cfg.Dev {
		s.logLine(ctx, page, owner, st, p)
	} else if debug {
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

// logLine logs an event in development as a request is logged, since a
// page's requests all go to one address and don't say what ran:
//
//	LIVE    422  /products ProductForm.Save [name price]  2.1ms
//
// That is how go.laravel.com's console shows a record of this shape. What
// the runtime sends itself ($set, $refs) is logged at Debug.
func (s *Session) logLine(ctx context.Context, page, owner string, st EventStats, p Patch) {
	level := slog.LevelInfo
	if strings.HasPrefix(st.Handler, "$") {
		level = slog.LevelDebug
	}
	what := owner + "." + st.Handler
	status := http.StatusOK
	switch {
	case p.Error != "":
		status = p.Status
		if status == 0 {
			status = http.StatusInternalServerError
		}
	case len(p.Errors) > 0:
		status = http.StatusUnprocessableEntity
		what += fmt.Sprintf(" %v", slices.Sorted(maps.Keys(p.Errors)))
	}
	path, _, _ := strings.Cut(page, "?")
	if path == "" {
		path = "-" // a session no page load made
	}
	slog.Log(ctx, level, fmt.Sprintf("LIVE %s %s %d", path, what, status),
		"status", status, "duration_ms", float64(st.Duration.Microseconds())/1000, "bytes", st.Bytes)
}

// ownerName is the type an event of cid goes to, such as ProductForm: the
// page's for "".
func (s *Session) ownerName(cid string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	name := fmt.Sprintf("%T", s.page)
	for _, en := range s.comps {
		if cid != "" && en.cid == cid {
			name = en.inst.Type().String()
		}
	}
	return name[strings.LastIndex(name, ".")+1:]
}

// browserError is an error a page's script threw, as live.js reports it.
type browserError struct {
	Where, Message, Stack, URL string
}

// serveBrowserError logs a browser's script error on the server, in
// development only: it shows in the terminal, and on the debug page, to
// whoever is looking there and not at the browser's console.
func (e *Engine) serveBrowserError(w http.ResponseWriter, r *http.Request) {
	if !e.cfg.Dev {
		http.NotFound(w, r)
		return
	}
	var be browserError
	if !sameOrigin(r) || json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&be) != nil {
		http.Error(w, "live: bad request", http.StatusBadRequest)
		return
	}
	slog.ErrorContext(r.Context(), fmt.Sprintf("browser: %s: %s", be.Where, be.Message), "path", be.URL, "stack", be.Stack)
	e.recent.add(EventStats{Page: be.URL, Handler: "browser: " + be.Where, Error: be.Message}, time.Now())
	w.WriteHeader(http.StatusNoContent)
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

// MarshalJSON is the event as the debug page's JSON has it.
func (r recentEvent) MarshalJSON() ([]byte, error) {
	return json.Marshal(struct {
		At        time.Time `json:"at"`
		Session   string    `json:"session,omitempty"`
		Page      string    `json:"page"`
		Component string    `json:"component,omitempty"`
		Handler   string    `json:"handler"`
		Took      string    `json:"took"`
		Bytes     int       `json:"bytes"`
		Error     string    `json:"error,omitempty"`
	}{r.At, r.Session, r.Page, r.Component, r.Handler, r.Duration.String(), r.Bytes, r.Error})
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
// fields and its recent events (handler, time, bytes, error). A request
// that accepts application/json gets the same as JSON. Field values are
// the app's data, so it answers only with Config.Dev; elsewhere it is
// a 404. Fields named for a password, secret or token don't show theirs.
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
		if strings.Contains(r.Header.Get("Accept"), "application/json") {
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("Cache-Control", "no-store")
			enc := json.NewEncoder(w)
			enc.SetEscapeHTML(false)
			enc.SetIndent("", "  ")
			if s != nil {
				_ = enc.Encode(e.describeSession(s))
				return
			}
			_ = enc.Encode(map[string]any{"sessions": e.sessionList(), "events": e.recent.of("")})
			return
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
	ID         string           `json:"id"`
	Page       string           `json:"page"`
	Address    string           `json:"address"`
	Transport  string           `json:"transport"`
	Expires    string           `json:"expires,omitempty"`
	Components []debugComponent `json:"components,omitempty"`
	Fields     []debugField     `json:"fields,omitempty"`
	Events     []recentEvent    `json:"events,omitempty"`
}

type debugComponent struct {
	Path   string       `json:"path"`
	CID    string       `json:"cid"`
	Type   string       `json:"type"`
	Fields []debugField `json:"fields,omitempty"`
}

type debugField struct {
	Name  string `json:"name"`
	Type  string `json:"type"`
	Value string `json:"value"`
}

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
			d := debugSession{ID: p.s.id, Page: fmt.Sprintf("%T", p.s.page), Address: p.s.address(), Transport: p.s.tr}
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
	at := s.address()
	s.mu.Lock()
	d := debugSession{ID: s.id, Page: fmt.Sprintf("%T", s.page), Address: at, Transport: s.tr, Fields: fieldsOf(s.page)}
	for path, en := range s.comps {
		d.Components = append(d.Components, debugComponent{Path: path, CID: en.cid, Type: fmt.Sprintf("%T", en.inst.Interface()), Fields: fieldsOf(en.inst.Interface())})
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
		if secretField.MatchString(f.Name) && val != "" {
			val = "(hidden)"
		}
		if len(val) > 500 {
			val = val[:500] + "…"
		}
		out = append(out, debugField{Name: f.Name, Type: f.Type.String(), Value: val})
	}
	return out
}

var secretField = regexp.MustCompile(`(?i)password|secret|token`)

var debugTmpl = template.Must(template.New("").Funcs(template.FuncMap{
	"ago":   func(t time.Time) string { return time.Since(t).Round(time.Millisecond).String() },
	"short": func(id string) string { return strings.TrimSpace(id[:min(8, len(id))]) },
}).Parse(`
{{define "head"}}<!doctype html><meta charset="utf-8"><title>live debug</title>
<style{{with .}} nonce="{{.}}"{{end}}>body{font:14px system-ui;margin:2em;color:#222}table{border-collapse:collapse;margin:1em 0}td,th{border-bottom:1px solid #ddd;padding:4px 10px;text-align:left;vertical-align:top}code{font:12px ui-monospace,monospace}.err{color:#b00}</style>{{end}}
{{define "events"}}<table><tr><th>ago</th><th>handler</th><th>component</th><th>took</th><th>bytes</th><th>error</th></tr>
{{range .}}<tr><td>{{ago .At}}</td><td><code>{{.Handler}}</code></td><td>{{.Component}}</td><td>{{.Duration}}</td><td>{{.Bytes}}</td><td class="err">{{.Error}}</td></tr>{{end}}</table>{{end}}
{{define "list"}}<h1>Live sessions</h1>
<table><tr><th>session</th><th>page</th><th>address</th><th>transport</th><th>expires in</th></tr>
{{range .Sessions}}<tr><td><a href="?s={{.ID}}"><code>{{short .ID}}</code></a></td><td><code>{{.Page}}</code></td><td>{{.Address}}</td><td>{{.Transport}}</td><td>{{.Expires}}</td></tr>{{else}}<tr><td colspan="5">none</td></tr>{{end}}</table>
<h2>Recent events</h2>{{template "events" .Events}}{{end}}
{{define "session"}}<p><a href="?">All sessions</a></p><h1><code>{{.Page}}</code></h1>
<p>Session <code>{{.ID}}</code>, {{.Transport}}</p>
<h2>Fields</h2><table>{{range .Fields}}<tr><td><code>{{.Name}}</code></td><td><code>{{.Type}}</code></td><td><code>{{.Value}}</code></td></tr>{{end}}</table>
<h2>Live components</h2>{{range .Components}}<h3><code>{{.Type}}</code> {{.CID}}</h3><p><code>{{.Path}}</code></p><table>{{range .Fields}}<tr><td><code>{{.Name}}</code></td><td><code>{{.Type}}</code></td><td><code>{{.Value}}</code></td></tr>{{end}}</table>{{else}}<p>none</p>{{end}}
<h2>Recent events</h2>{{template "events" .Events}}{{end}}`))
