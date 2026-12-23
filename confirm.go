package live

import (
	"context"
	"fmt"
	"reflect"
	"unicode"
)

// Ask is what Confirm asks: Text, and optionally a Title and the
// confirming button's Label ("OK" when empty).
type Ask struct {
	Title string `json:"title,omitempty"`
	Text  string `json:"text"`
	Label string `json:"label,omitempty"`
}

type confirmCmd struct {
	Ask
	C    string `json:"c"`
	Name string `json:"name"`
	Args []any  `json:"args"`
}

// Confirm asks the visitor, in a modal dialog, before handler runs with
// args on the page or live component whose handler is running; nothing
// runs when they cancel. It holds no state: no open flag, no fields for
// the question. It fails when handler isn't a handler of that page or
// component.
//
//	func (p *Users) Remove(ctx context.Context, id int) error {
//		return live.Confirm(ctx, live.Ask{Title: "Remove user", Text: "They lose access at once.", Label: "Remove"}, "RemoveNow", id)
//	}
//
// The dialog is a <dialog class="lv-confirm"> to restyle. In a template,
// lv-confirm="Remove this user?" on an element with an event asks the
// same before the event is sent.
func Confirm(ctx context.Context, ask Ask, handler string, args ...any) error {
	s, ok := ctx.Value(sessionKey{}).(*Session)
	if !ok {
		return nil
	}
	c, target := "", s.page
	if path, _ := ctx.Value(componentKey{}).(string); path != "" {
		if en := s.comps[path]; en != nil {
			c, target = en.cid, en.inst.Interface()
		}
	}
	m := reflect.ValueOf(target).MethodByName(handler)
	if handler == "" || !unicode.IsUpper(rune(handler[0])) || reservedMethods[handler] || !m.IsValid() || !eventShape(m.Type()) {
		return &NoHandlerError{Name: handler, Page: fmt.Sprintf("%T", target)}
	}
	if args == nil {
		args = []any{}
	}
	if lead(m.Type(), 0) == 0 {
		if s.asks == nil {
			s.asks = map[string]bool{}
		}
		s.asks[c+" "+handler] = true // the server's own question opens it
	}
	s.js = append(s.js, Command{Op: "confirm", Arg: confirmCmd{Ask: ask, C: c, Name: handler, Args: args}})
	return nil
}

// Flash shows the visitor a short message after the handler that calls
// it, such as "Saved": a toast, <div class="lv-toast lv-flash-kind">, gone
// after a few seconds. kind ("success", "error", "info"…) is yours to
// style. It works on every event, where a session flash shows only on the
// next page load. A listener of the lv:flash DOM event (detail: {kind,
// text}) that calls preventDefault shows it its own way instead.
//
//	live.Push(ctx, js.Close("#transfer"))
//	live.Flash(ctx, "success", "Transferred")
func Flash(ctx context.Context, kind, text string) {
	if s, ok := ctx.Value(sessionKey{}).(*Session); ok {
		s.js = append(s.js, Command{Op: "flash", Arg: map[string]string{"kind": kind, "text": text}})
	}
}

// asked reports whether live.Confirm asked to call handler name of
// target, once per question.
func (s *Session) asked(target any, name string) bool {
	c := ""
	if target != s.page {
		for _, en := range s.comps {
			if en.inst.Interface() == target {
				c = en.cid
			}
		}
	}
	key := c + " " + name
	ok := s.asks[key]
	delete(s.asks, key)
	return ok
}
