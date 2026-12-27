package live

import (
	"context"
	"errors"
	"fmt"
	"html/template"
	"reflect"
	"sort"
	"strings"
)

// Forms. A handler whose argument has a Rules method (a framework form,
// as r.Validate takes) gets it validated first, with Config.Validate:
//
//	func (p *Levels) Save(ctx context.Context, f LevelForm) error { … }
//
// An invalid form doesn't reach the handler; its errors show with
// {{error "name"}} and {{errors "name"}}, and the inputs of those names get
// aria-invalid. A handler reports errors it finds itself with Invalid.

// InvalidError is a form's failing fields: their messages by field name.
type InvalidError struct{ Fields map[string][]string }

func (e *InvalidError) Error() string {
	names := make([]string, 0, len(e.Fields))
	for n := range e.Fields {
		names = append(names, n)
	}
	sort.Strings(names)
	return "live: invalid " + strings.Join(names, ", ")
}

// Invalid is the error for a handler to return when field is invalid,
// as a failed rule is: message shows with {{error field}}.
func Invalid(field, message string) error {
	return &InvalidError{Fields: map[string][]string{field: {message}}}
}

// ValidateEvent is the event a form with validate="blur" sends as a field
// is left: args "handler", "fields" (those touched) and "data".
const ValidateEvent = "$validate"

// validates reports whether a handler's argument type is a form to
// validate: it, or its pointer, has a Rules or Authorize method.
func (e *Engine) validates(t reflect.Type) bool {
	if e.cfg.Validate == nil {
		return false
	}
	base := t
	if base.Kind() == reflect.Pointer {
		base = base.Elem()
	}
	if base.Kind() != reflect.Struct {
		return false
	}
	return hasRules(base, map[reflect.Type]bool{})
}

// hasRules reports whether a form struct, or a struct in its fields (a
// row of a slice), has Rules or Authorize.
func hasRules(t reflect.Type, seen map[reflect.Type]bool) bool {
	for t.Kind() == reflect.Pointer || t.Kind() == reflect.Slice || t.Kind() == reflect.Array {
		t = t.Elem()
	}
	if t.Kind() != reflect.Struct || seen[t] {
		return false
	}
	seen[t] = true
	pt := reflect.PointerTo(t)
	if _, ok := pt.MethodByName("Rules"); ok {
		return true
	}
	if _, ok := pt.MethodByName("Authorize"); ok {
		return true
	}
	for i := 0; i < t.NumField(); i++ {
		if f := t.Field(i); f.IsExported() && nestable(f.Type) && hasRules(f.Type, seen) {
			return true
		}
	}
	return false
}

// bindForm binds args into a new form of type t and validates it; the
// failing fields come back as an *InvalidError.
func (s *Session) bindForm(ctx context.Context, t reflect.Type, args map[string]any) (reflect.Value, error) {
	v, bad := bindStruct(t, args, true)
	ptr := v
	if t.Kind() != reflect.Pointer {
		ptr = v.Addr()
	}
	fields, err := s.e.cfg.Validate(ctx, ptr.Interface(), expandKeys(args))
	if err != nil {
		return reflect.Value{}, err
	}
	// A value that didn't convert is reported as such, not as missing.
	for k, msgs := range bad {
		if fields == nil {
			fields = map[string][]string{}
		}
		fields[k] = msgs
	}
	if len(fields) > 0 {
		return reflect.Value{}, &InvalidError{Fields: fields}
	}
	return v, nil
}

// fieldErrors is err's failing fields, when it reports some: an
// *InvalidError, or what Config.FieldErrors finds in it.
func (e *Engine) fieldErrors(err error) map[string][]string {
	var inv *InvalidError
	if errors.As(err, &inv) {
		return inv.Fields
	}
	if e.cfg.FieldErrors != nil {
		return e.cfg.FieldErrors(err)
	}
	return nil
}

// setErrors records a form's errors, by its handler; s.mu is held.
func (s *Session) setErrors(handler string, fields map[string][]string) {
	if s.errs == nil {
		s.errs = map[string]*formFailure{}
	}
	if len(fields) == 0 {
		delete(s.errs, handler)
	} else {
		s.errs[handler] = &formFailure{id: newID(), fields: fields}
	}
	s.lastForm = handler
}

// FormErrors are a form's failing fields: their messages by name.
type FormErrors map[string][]string

// Messages are field's messages, nil when it passed.
func (e FormErrors) Messages(field string) []string { return e[field] }

// Has reports whether field failed.
func (e FormErrors) Has(field string) bool { return len(e[field]) > 0 }

// form is the errors of the form bag names (its handler), else of the
// last form submitted, else of any form.
func (s *Session) form(bag ...string) FormErrors {
	if s == nil {
		return nil
	}
	if len(bag) > 0 && bag[0] != "" {
		if f := s.errs[bag[0]]; f != nil {
			return f.fields
		}
		return nil
	}
	if e := s.errs[s.lastForm]; e != nil {
		return e.fields
	}
	names := make([]string, 0, len(s.errs))
	for n := range s.errs {
		names = append(names, n)
	}
	sort.Strings(names)
	out := FormErrors{}
	for _, n := range names {
		for k, v := range s.errs[n].fields {
			if _, ok := out[k]; !ok {
				out[k] = v
			}
		}
	}
	return out
}

// Errors are the form errors a render shows, from ctx's session: of the
// form whose handler bag names, else of the last one submitted.
func Errors(ctx context.Context, bag ...string) FormErrors {
	s, _ := ctx.Value(sessionKey{}).(*Session)
	return s.form(bag...)
}

// ResetErrors drops the form errors ctx's session shows: of the forms
// whose handlers the bags name, else of every form. Use it to start a
// new edit when the form stays mounted with the same identity. Removing it or
// closing its dialog clears its feedback automatically.
//
//	func (p *Orders) Discard(ctx context.Context) error {
//		p.Form = p.Saved
//		live.ResetErrors(ctx, "Save")
//		return nil
//	}
func ResetErrors(ctx context.Context, bags ...string) {
	s, _ := ctx.Value(sessionKey{}).(*Session)
	if s == nil {
		return
	}
	if len(bags) == 0 {
		clear(s.errs)
		return
	}
	for _, b := range bags {
		delete(s.errs, b)
	}
}

// validateField answers a ValidateEvent: the touched fields of handler's
// form are checked, without calling it; s.mu is held.
func (s *Session) validateField(ctx context.Context, target any, args map[string]any) (map[string][]string, error) {
	handler, _ := args["handler"].(string)
	m := reflect.ValueOf(target).MethodByName(handler)
	own, fields := s.ownForm(target, handler)
	if fields != nil && m.IsValid() && m.Type().NumIn() != lead(m.Type(), 0) {
		own, fields = nil, nil
	}
	if fields == nil && (handler == "" || !m.IsValid() || !eventShape(m.Type()) || lead(m.Type(), 0) == 0 && !s.names(target, handler) ||
		m.Type().NumIn() != lead(m.Type(), 0)+1 || !s.e.validates(m.Type().In(lead(m.Type(), 0)))) {
		return nil, &PublicError{Msg: fmt.Sprintf("live: %s takes no form to validate", handler)}
	}
	data, _ := args["data"].(map[string]any)
	touched := map[string]bool{}
	if list, ok := args["fields"].([]any); ok {
		for _, f := range list {
			if name, ok := f.(string); ok {
				touched[name] = true
			}
		}
	}
	var err error
	if fields != nil {
		_, err = s.checkOwn(ctx, own, fields, data)
	} else {
		_, err = s.bindForm(ctx, m.Type().In(lead(m.Type(), 0)), data)
	}
	shown := map[string][]string{}
	var inv *InvalidError
	if errors.As(err, &inv) {
		for k, msgs := range inv.Fields {
			if touched[k] {
				shown[k] = msgs
			}
		}
	} else if err != nil {
		return nil, err
	}
	s.setErrors(handler, shown)
	s.keepInput(handler, target, data)
	return shown, nil
}

// formFuncs read the session's form errors in a render.
func formFuncs(ctx context.Context) template.FuncMap {
	return template.FuncMap{
		// error is field's first message, "" when it passed.
		"error": func(field string, bag ...string) string {
			if m := Errors(ctx, bag...).Messages(field); len(m) > 0 {
				return m[0]
			}
			return ""
		},
		// old is what was typed in field when the form failed, else the
		// value given, as a Laravel form's is.
		"old": func(field string, value ...any) string {
			if v, ok := OldInput(ctx, field); ok {
				return formValue(v)
			}
			if len(value) > 0 {
				return formValue(value[0])
			}
			return ""
		},
		// errors are a form's failing fields: {{(errors).Messages "name"}}.
		"errors": func(bag ...string) FormErrors { return Errors(ctx, bag...) },
	}
}

// withFormFuncs puts the form functions under the app's context ones,
// which win on a clash.
func withFormFuncs(app func(ctx context.Context) template.FuncMap) func(ctx context.Context) template.FuncMap {
	return func(ctx context.Context) template.FuncMap {
		m := formFuncs(ctx)
		if app != nil {
			for k, v := range app(ctx) {
				m[k] = v
			}
		}
		return m
	}
}
