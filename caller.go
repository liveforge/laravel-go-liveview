package live

import (
	"errors"
	"reflect"
	"runtime"
	"strings"
)

// Where the app's code failed. An error a page's or component's method
// returns keeps where that method is, and a panic keeps the stack where
// it panicked, so an error page can point to the app's own code instead
// of the engine's. Both answer Callers, as runtime.Callers fills it:
//
//	var at interface{ Callers() []uintptr }
//	if errors.As(err, &at) {
//		frames := runtime.CallersFrames(at.Callers())
//		...
//	}

// callerError is an error the app's method fn returned.
type callerError struct {
	err error
	fn  uintptr // fn's entry
}

func (e *callerError) Error() string { return e.err.Error() }
func (e *callerError) Unwrap() error { return e.err }

// Callers is the method that returned the error. Its line is the
// method's first: a returned error carries no stack, so the line that
// returned it is gone.
func (e *callerError) Callers() []uintptr {
	// A Callers PC is a return address, which runtime.CallersFrames
	// steps back from; one past the entry steps back onto it.
	return []uintptr{e.fn + 1}
}

// Frame is where the app's code failed with err: the frame that
// panicked (the runtime's own frames aside), or the page's or component's method that returned err.
// ok is false when err doesn't say.
func Frame(err error) (f runtime.Frame, ok bool) {
	var at interface{ Callers() []uintptr }
	if !errors.As(err, &at) {
		return runtime.Frame{}, false
	}
	pcs := at.Callers()
	if len(pcs) == 0 {
		return runtime.Frame{}, false
	}
	frames := runtime.CallersFrames(pcs)
	for {
		f, more := frames.Next()
		if !strings.HasPrefix(f.Function, "runtime.") && f.File != "" {
			return f, true
		}
		if !more {
			return runtime.Frame{}, false
		}
	}
}

// returned is err as fn, an app's function or method, returned it:
// with fn's location, unless err already knows where it failed (it
// came from deeper in the app, or from a panic).
func returned(err error, fn reflect.Value) error {
	if err == nil || !fn.IsValid() || fn.Kind() != reflect.Func {
		return err
	}
	var at interface{ Callers() []uintptr }
	if errors.As(err, &at) {
		return err
	}
	pc := fn.Pointer()
	if generated(runtime.FuncForPC(pc)) {
		return err
	}
	return &callerError{err: err, fn: pc}
}

// returnedBy is err as v's method name returned it.
func returnedBy(err error, v reflect.Value, name string) error {
	if err == nil || !v.IsValid() {
		return err
	}
	// The type's method is the method's own code; v.MethodByName's is
	// reflect's trampoline.
	// A method of T found through *T is a wrapper; T's is the code.
	for t := v.Type(); ; t = t.Elem() {
		if t.Kind() == reflect.Interface {
			return err
		}
		if m, ok := t.MethodByName(name); ok && !generated(runtime.FuncForPC(m.Func.Pointer())) {
			return returned(err, m.Func)
		}
		if t.Kind() != reflect.Pointer {
			return err
		}
	}
}

// generated reports whether f is a compiler-made wrapper, such as the
// method of *T that calls T's: its location is no file of the app's.
func generated(f *runtime.Func) bool {
	if f == nil {
		return true
	}
	file, _ := f.FileLine(f.Entry())
	return file == "" || strings.HasPrefix(file, "<")
}
