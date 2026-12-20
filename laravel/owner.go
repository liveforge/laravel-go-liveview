package livelaravel

import (
	"fmt"
	"net/http"

	"go.laravel.com/config"
	"go.laravel.com/crypt"
	"go.laravel.com/middleware"
	"go.laravel.com/session"
)

// owner is the default Config.Owner: the browser session, and the user
// when one is signed in, so a sign-in or sign-out strands no page.
func owner(r *http.Request) string {
	wr := Request(r.Context())
	if wr == nil {
		return ""
	}
	s := wr.Session()
	if s == nil {
		return ""
	}
	return ownerOf(s)
}

func ownerOf(s *session.Session) string {
	return fmt.Sprintf("%s|%v", s.ID(), s.Get(session.UserIDKey))
}

// ownerValid is the default Config.OwnerValid: the session an open
// websocket joined with is still in the session store, with the same
// user. A sign-out invalidates the session and a sign-in regenerates it,
// so both destroy the session the socket names. A session kept in its
// cookie (SESSION_DRIVER=cookie) has no store to ask, and stays valid.
func (p *Package) ownerValid(r *http.Request, o string) bool {
	store := p.sessionStore()
	wr := Request(r.Context())
	if store == nil || wr == nil || wr.Session() == nil {
		return true
	}
	ctx := r.Context()
	id := wr.Session().ID()
	stored, err := store.Read(ctx, id)
	if err != nil || stored == nil {
		return false
	}
	if config.From(ctx).Session.Encrypt {
		// As StartSession reads it: a payload it can't decrypt starts
		// the session empty.
		enc, err := crypt.From(ctx)
		if err != nil {
			return false
		}
		plain, err := enc.DecryptString(string(stored))
		stored = []byte(plain)
		if err != nil {
			stored = nil
		}
	}
	return ownerOf(session.New(id, stored)) == o
}

// sessionStore is the store of the app's StartSession; nil for cookie
// sessions, or an app without one.
func (p *Package) sessionStore() session.Store {
	if p.mw == nil {
		return nil
	}
	for _, m := range p.mw.Web {
		switch m := m.(type) {
		case middleware.StartSession:
			return m.Store
		case *middleware.StartSession:
			return m.Store
		}
	}
	return nil
}
