package live

import (
	"context"
	"fmt"
	"reflect"
)

// RecoverEvent is the event a browser sends after its session was lost
// and the page reloaded: a form's values as the user had typed them,
// args "handler" (the form's @submit) and "data".
const RecoverEvent = "$recover"

// recoverForm hands a form the browser kept across a lost session to
// the target's Recover method, when it has one taking the form's type:
//
//	func (p *OrderEdit) Recover(ctx context.Context, f OrderForm) error
//
// The browser puts the values back in the inputs itself; Recover is for
// state the form's values imply (rows the user added, a step reached).
func (s *Session) recoverForm(ctx context.Context, target any, args map[string]any) error {
	rm := reflect.ValueOf(target).MethodByName("Recover")
	if !rm.IsValid() {
		return nil
	}
	handler, _ := args["handler"].(string)
	hm := reflect.ValueOf(target).MethodByName(handler)
	if handler == "" || reservedMethods[handler] || !hm.IsValid() || hm.Type().NumIn() != 2 || hm.Type().In(1) != rm.Type().In(1) {
		return nil // a form of another type
	}
	data, _ := args["data"].(map[string]any)
	v, err := bindArg(rm.Type().In(1), data)
	if err != nil {
		return &PublicError{Msg: fmt.Sprintf("live: Recover: %v", err)}
	}
	out := rm.Call([]reflect.Value{reflect.ValueOf(ctx), v})
	if !out[0].IsNil() {
		return out[0].Interface().(error)
	}
	return nil
}

// checkRecover checks a Recover method's shape when the page is
// registered: func(ctx context.Context, f T) error.
func checkRecover(t reflect.Type) error {
	m, ok := t.MethodByName("Recover")
	if !ok {
		return nil
	}
	mt := m.Type // with the receiver
	if mt.NumIn() != 3 || mt.In(1) != ctxType || mt.NumOut() != 1 || mt.Out(0) != errType {
		return fmt.Errorf("live: %s.Recover is func(ctx context.Context, f T) error, with T a form's type; it is %s", typeName(t), mt)
	}
	return nil
}
