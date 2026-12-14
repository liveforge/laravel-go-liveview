// Package testhook lets livetest reach a session's structs. The engine
// records its sessions only once livetest is linked in and turned it on.
package testhook

import (
	"sync"
	"sync/atomic"
)

// On is set by livetest.
var On atomic.Bool

var sessions sync.Map // session id -> func(cid string) (any, bool)

// Put records a session's state reader.
func Put(sid string, state func(cid string) (any, bool)) { sessions.Store(sid, state) }

// Drop forgets a session.
func Drop(sid string) { sessions.Delete(sid) }

// State is the page's struct (cid "") or a live component's.
func State(sid, cid string) (any, bool) {
	f, ok := sessions.Load(sid)
	if !ok {
		return nil, false
	}
	return f.(func(string) (any, bool))(cid)
}

// Render renders one component with an engine, for livetest.Render:
// set by the engine's package.
var Render func(engine, component any) (string, error)
