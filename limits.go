package live

import (
	"log/slog"
	"net/http"
	"sort"
	"sync"
	"time"
)

// Limits. A process holds at most MaxSessions sessions, a browser sends
// at most EventRate messages a second (bursts of EventBurst), and each
// message is at most MaxMessage bytes: a bot rendering pages in a loop,
// or a page firing events as fast as it can, can't take the server's
// memory or time.

const (
	defaultMaxSessions = 10000
	defaultEventRate   = 20
	defaultEventBurst  = 60
	defaultMaxMessage  = 1 << 20
)

// errTooMany is what a message over the event rate answers.
var errTooMany = &PublicError{Msg: "Too many events."}

func (e *Engine) maxSessions() int64 {
	if e.cfg.MaxSessions == 0 {
		return defaultMaxSessions
	}
	return int64(e.cfg.MaxSessions)
}

func (e *Engine) maxMessage() int64 {
	if e.cfg.MaxMessage <= 0 {
		return defaultMaxMessage
	}
	return e.cfg.MaxMessage
}

// eventRate is the messages a second a browser may send and the burst;
// a rate of 0 is no limit.
func (e *Engine) eventRate() (float64, float64) {
	rate, burst := e.cfg.EventRate, float64(e.cfg.EventBurst)
	if rate < 0 {
		return 0, 0
	}
	if rate == 0 {
		rate = defaultEventRate
	}
	if burst <= 0 {
		burst = max(defaultEventBurst, rate)
	}
	return rate, burst
}

// admit counts a new session in, making room under MaxSessions; false
// when there is none, logged once until a page is admitted again.
func (e *Engine) admit() bool {
	limit := e.maxSessions()
	for {
		n := e.live.Load()
		if limit < 0 || n < limit {
			if e.live.CompareAndSwap(n, n+1) {
				e.full.Store(false)
				return true
			}
			continue
		}
		if !e.evict(limit) {
			if e.full.CompareAndSwap(false, true) {
				slog.Warn("live: MaxSessions reached, refusing new pages", "max", limit)
			}
			return false
		}
	}
}

// evict drops the oldest sessions no browser has reached, or expired
// ones the sweep hasn't dropped yet: a sixteenth of limit at once, so a
// full engine doesn't scan its sessions for every page. It reports
// whether there is room now.
func (e *Engine) evict(limit int64) bool {
	e.evictMu.Lock()
	defer e.evictMu.Unlock()
	if e.live.Load() < limit {
		return true // another page made room
	}
	type held struct {
		k, v any
		born time.Time
	}
	var cands []held
	now := time.Now()
	e.pending.Range(func(k, v any) bool {
		if p := v.(*pendingSession); !p.s.reached.Load() || now.After(p.expires) {
			cands = append(cands, held{k, v, p.s.born})
		}
		return true
	})
	sort.Slice(cands, func(i, j int) bool { return cands[i].born.Before(cands[j].born) })
	n := max(1, int(limit/16))
	dropped := false
	for _, c := range cands[:min(n, len(cands))] {
		if e.pending.CompareAndDelete(c.k, c.v) {
			e.release(c.v.(*pendingSession).s)
			dropped = true
		}
	}
	return dropped
}

// release ends a session no longer held: its listeners, files and
// background work go, and it no longer counts against MaxSessions.
func (e *Engine) release(s *Session) {
	hub.drop(s, nil)
	s.dropFiles()
	s.stopAsync(nil)
	e.live.Add(-1)
}

// eventLimit is a session's token bucket for EventRate. strikes counts
// refused messages, less one per allowed one: past the burst, the
// browser is flooding.
type eventLimit struct {
	mu      sync.Mutex
	tokens  float64
	last    time.Time
	strikes int
}

// allow takes a token for a message from the browser: ok when it may
// run, flood when the browser keeps sending over the limit and its
// connection should close.
func (s *Session) allow() (ok, flood bool) {
	rate, burst := s.e.eventRate()
	if rate == 0 {
		return true, false
	}
	l := &s.limit
	l.mu.Lock()
	defer l.mu.Unlock()
	now := time.Now()
	if l.last.IsZero() {
		l.tokens = burst
	} else {
		l.tokens = min(burst, l.tokens+now.Sub(l.last).Seconds()*rate)
	}
	l.last = now
	if l.tokens >= 1 {
		l.tokens--
		l.strikes = max(0, l.strikes-1)
		return true, false
	}
	l.strikes++
	return false, float64(l.strikes) > burst
}

// tooMany answers a message refused for the event rate.
func (s *Session) tooMany(ref int) serverMsg {
	return serverMsg{T: "ok", Ref: ref, Patch: Patch{Error: s.e.errorText(errTooMany), Status: http.StatusTooManyRequests}}
}
