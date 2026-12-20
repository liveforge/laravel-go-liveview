package live

import (
	"context"
	"fmt"
	"sort"
)

// <form lv-action="orders.store"> posts to a named route of the app: the
// browser sends the form there itself, as it would without JavaScript
// (the template sets action="{{route "orders.store"}}" and method
// "post"), asking for JSON. A 422's errors come back to the page as
// ActionEvent, so {{error "field"}} shows them; a success clears them
// and runs the form's lv-success handler, or follows the route's
// redirect.

// ActionEvent is the event an lv-action form sends once its route has
// answered: args name (the route), errors (field -> messages, on a 422)
// and then (the lv-success handler).
const ActionEvent = "$action"

func (s *Session) actionDone(ctx context.Context, target any, args map[string]any) (map[string][]string, error) {
	name, _ := args["name"].(string)
	fields := map[string][]string{}
	if m, ok := args["errors"].(map[string]any); ok {
		keys := make([]string, 0, len(m))
		for k := range m {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			switch v := m[k].(type) {
			case []any:
				for _, x := range v {
					fields[k] = append(fields[k], fmt.Sprint(x))
				}
			case string:
				fields[k] = []string{v}
			}
		}
	}
	if len(fields) > 0 {
		s.setErrors(name, fields)
		return fields, nil
	}
	s.setErrors(name, nil)
	if then, _ := args["then"].(string); then != "" {
		if err := s.e.browserMayCall(target, then); err != nil {
			return nil, err
		}
		return nil, s.call(ctx, target, then, nil)
	}
	return nil, nil
}
