package livelaravel

import (
	"context"
	"errors"
	"reflect"

	"go.laravel.com/validation"
	"go.laravel.com/web"
)

// validateForm checks a live handler's form as r.Validate checks a
// request's: Authorize(r) first, then its Rules() or Rules(r), with the
// page's request.
func validateForm(ctx context.Context, form any, data map[string]any) (map[string][]string, error) {
	r := Request(ctx)
	if a, ok := form.(interface{ Authorize(*web.Request) error }); ok && r != nil {
		if err := a.Authorize(r); err != nil {
			return nil, err
		}
	}
	failed, err := validation.Validator{}.Validate(ctx, validation.Input{Target: form, Data: data, RuleResolver: requestRules{r}})
	if err != nil {
		return nil, err
	}
	return fieldMap(failed), nil
}

// fieldErrors finds the framework's validation error in a handler's.
func fieldErrors(err error) map[string][]string {
	var inv *web.InputError
	if errors.As(err, &inv) {
		return fieldMap(inv.Fields)
	}
	return nil
}

func fieldMap(errs validation.Errors) map[string][]string {
	if len(errs) == 0 {
		return nil
	}
	out := make(map[string][]string, len(errs))
	for _, fe := range errs {
		out[fe.Field] = fe.Messages
	}
	return out
}

// requestRules calls a form's Rules(r *web.Request), as r.Validate does.
type requestRules struct{ r *web.Request }

var requestRulesType = reflect.TypeFor[interface {
	Rules(r *web.Request) (validation.Rules, error)
}]()

func (rr requestRules) SupportsRules(t reflect.Type) bool {
	return rr.r != nil && t.Implements(requestRulesType)
}

func (rr requestRules) ResolveRules(target any) (validation.Rules, error) {
	return target.(interface {
		Rules(r *web.Request) (validation.Rules, error)
	}).Rules(rr.r)
}
