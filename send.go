package live

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
)

// Send sends msg to the page's browser code, outside the DOM: a chart's
// new points, a sound to play. The name of msg's type is the event's
// name and msg's JSON is its data:
//
//	type ChartPoints struct{ Points []float64 `json:"points"` }
//
//	live.Send(ctx, ChartPoints{Points: pts})
//
// A component's <script setup> hears it with on("ChartPoints", fn);
// islands and other scripts with Live.on("ChartPoints", fn). Sent from
// a live component, it reaches the scripts inside that component; from
// the page, every script on it. Live.on hears both.
//
// Send works where Push does: in an event handler, Connected, a
// listener, or an Async's work as it finishes. It fails outside them,
// for a msg whose type has no name, and for a msg json can't encode.
func Send(ctx context.Context, msg any) error {
	s, ok := ctx.Value(sessionKey{}).(*Session)
	if !ok {
		return errors.New("live: Send outside a live session: call it in an event handler, Connected or a listener")
	}
	name := sentName(msg)
	if name == "" {
		return fmt.Errorf("live: Send(%T): send a value of a named type; its name is the event's", msg)
	}
	data, err := json.Marshal(msg)
	if err != nil {
		return fmt.Errorf("live: Send(%s): %w", name, err)
	}
	target := ""
	if path, _ := ctx.Value(componentKey{}).(string); path != "" {
		if en := s.comps[path]; en != nil {
			target = `[data-lv-c="` + en.cid + `"]`
		}
	}
	s.js = append(s.js, Command{Op: "event", Target: target, Arg: sentEvent{Name: name, Data: data}})
	return nil
}

// sentEvent is a Send's message as the browser gets it.
type sentEvent struct {
	Name string          `json:"name"`
	Data json.RawMessage `json:"data"`
}

// sentName is the event name of a sent value: its type's name, through
// pointers.
func sentName(msg any) string {
	t := reflect.TypeOf(msg)
	for t != nil && t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	if t == nil {
		return ""
	}
	return t.Name()
}
