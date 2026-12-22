package live

import (
	"fmt"
	"regexp"
	"strings"
)

// nilFieldError is a template that read a field of a nil pointer, said by
// what is nil and how to check it. It wraps the template's own error.
type nilFieldError struct {
	msg string
	err error
}

func (e *nilFieldError) Error() string { return e.msg }
func (e *nilFieldError) Unwrap() error { return e.err }

// nilField matches text/template's error for one.
var nilField = regexp.MustCompile(`^template: (.+?:\d+):\d+: executing ".*" at <([^<>]*)>: nil pointer evaluating (\S+)\.(\w+)$`)

// explainNil is err, a render's, put plainly when it read a nil pointer's
// field.
func explainNil(err error) error {
	if err == nil {
		return nil
	}
	m := nilField.FindStringSubmatch(err.Error())
	if m == nil {
		return err
	}
	at, expr, typ, field := m[1], m[2], m[3], m[4]
	if whole, owner := nilOwner(expr, field); owner != "" {
		return &nilFieldError{fmt.Sprintf(`live: %s: %s: %s is nil (a %s). Check it first, as {{ %s != nil ? %s : "" }}, or draw this under :if="%s != nil"`, at, whole, owner, typ, owner, whole, owner), err}
	}
	return &nilFieldError{fmt.Sprintf(`live: %s: %s is read of a nil %s. Check that first, as {{ X != nil ? X.%s : "" }}, or draw this under :if="X != nil"`, at, field, typ, field), err}
}

// nilOwner is expr as a template writes it (Obj.Name for $.Obj.Name) up to
// field, and what field is read of. owner is "" when expr doesn't say:
// it is no plain chain, or has field twice.
func nilOwner(expr, field string) (whole, owner string) {
	for _, p := range []string{"$.", "$" + strings.TrimPrefix(partialVar, "$") + ".", ".", "$"} {
		if s, ok := strings.CutPrefix(expr, p); ok {
			expr = s
			break
		}
	}
	parts := strings.Split(expr, ".")
	at := -1
	for i, p := range parts {
		if p == "" || strings.ContainsAny(p, " ()\"`|") {
			return "", ""
		}
		if p == field && i > 0 {
			if at >= 0 {
				return "", ""
			}
			at = i
		}
	}
	if at < 0 {
		return "", ""
	}
	return strings.Join(parts[:at+1], "."), strings.Join(parts[:at], ".")
}
