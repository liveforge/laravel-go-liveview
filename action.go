package live

import (
	"cmp"
	"context"
)

// A live form posts in the background to its action, and the app's
// answer comes back with a signed receipt (receipt.go). The client
// hands the receipt and the body to the page as ActionEvent; the page
// verifies them, then shows a 422's errors on the form's fields and runs
// the form's lv-success or lv-error handler. A redirect without
// lv-success never comes here: the browser follows it, the page
// rendering again in its session with what the route flashed.

// ActionEvent is the event the client sends once a live form's route
// has answered: args form (the form's key), receipt and body.
const ActionEvent = "$action"

// formInfo is a live form as its template has it.
type formInfo struct {
	route, success, fail string
}

// formsOf are the live forms the templates hold, by key.
func formsOf(handlers map[string][]handlerUse) *map[string]formInfo {
	out := map[string]formInfo{}
	for _, uses := range handlers {
		for _, u := range uses {
			if u.nargs == formUse {
				out[u.form] = formInfo{route: u.route, success: u.success, fail: u.fail}
			}
		}
	}
	return &out
}

// receiptOnly reports whether handler name is named only by forms'
// lv-success or lv-error: it runs on a verified receipt, never when the
// browser asks for it by name.
func (e *Engine) receiptOnly(name string) bool {
	if named := e.named.Load(); named != nil && (*named)[name] {
		return false
	}
	forms := e.forms.Load()
	if forms == nil {
		return false
	}
	for _, f := range *forms {
		if f.success == name || f.fail == name {
			return true
		}
	}
	return false
}

func (s *Session) actionDone(ctx context.Context, target any, args map[string]any) (map[string][]string, error) {
	token, _ := args["receipt"].(string)
	body, _ := args["body"].(string)
	rc, err := s.e.verifyReceipt(token, []byte(body), s.id)
	if err != nil {
		return nil, err
	}
	var info formInfo
	if forms := s.e.forms.Load(); forms != nil {
		f, ok := (*forms)[rc.Form]
		if !ok {
			return nil, errBadReceipt
		}
		info = f
	}
	if info.route != "" && rc.Route != "" && info.route != rc.Route {
		return nil, errBadReceipt // the answer of another route than the form's
	}
	bag, _ := args["bag"].(string)
	bag = cmp.Or(bag, rc.Route, rc.Path)
	res := Response{Status: rc.Status, Route: rc.Route, Redirect: rc.Redirect, flash: rc.Flash, body: []byte(body)}
	run := func(name string) error {
		if name == "" {
			return nil
		}
		a := map[string]any{"$response": res}
		return s.call(ctx, target, name, a)
	}
	switch {
	case rc.Status == 422:
		fields, err := formFieldErrors(res.body)
		if err != nil {
			return nil, &PublicError{Msg: err.Error()}
		}
		res.Errors = fields
		s.setErrors(bag, fields)
		if f := s.errs[bag]; f != nil {
			f.routeForm = rc.Form
		}
		if err := run(info.fail); err != nil {
			return nil, err
		}
		return fields, nil
	case rc.Status >= 400:
		if info.fail == "" {
			return nil, &PublicError{Msg: formMessage(rc.Status, res.body)}
		}
		return nil, run(info.fail)
	}
	s.setErrors(bag, nil)
	return nil, run(info.success)
}
