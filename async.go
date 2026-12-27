package live

import (
	"context"
	"fmt"
	"reflect"
	"sync"
)

// Async is a field whose value loads in the background: a slow query, a
// call to another service. Start runs the work in its own goroutine, so
// the page keeps answering events while it runs, and patches the result
// in when it returns:
//
//	type Report struct{ Sales live.Async[[]Sale] }
//
//	func (p *Report) Refresh(ctx context.Context) error {
//		p.Sales.Start(ctx, func(ctx context.Context) ([]Sale, error) {
//			return p.db.Sales(ctx)
//		})
//		return nil
//	}
//
//	{{if .Sales.Loading}}…{{else if .Sales.Err}}{{.Sales.Err}}{{else}}{{range .Sales.Value}}…{{end}}{{end}}
//
// The work gets its inputs as arguments or a closure and returns its
// result: it must not change the page, which other events change while
// it runs. Its ctx has the request's values and is cancelled when the
// work is started again, cancelled, or its page or component goes.
//
// The zero value is ready to use and has not started. Started for the
// first paint (in Mount or a component's Init), the work runs once the
// browser joins; until then the field is loading.
type Async[T any] struct {
	value   T
	err     error
	loading bool
	done    bool
	gen     uint64
	pending func(context.Context) (T, error) // started before the join
	run     *asyncRun
	then    func(ctx context.Context, v T, err error) // runs with the result, under s.mu (asyncmount.go)
}

// Loading reports whether the work runs (or waits for the browser).
func (a Async[T]) Loading() bool { return a.loading }

// Value is the last run's result; the zero T before one finished. A new
// run keeps the old value until it finishes.
func (a Async[T]) Value() T { return a.value }

// Err is the last run's error, nil when it succeeded.
func (a Async[T]) Err() error { return a.err }

// Done reports whether a run finished and no other runs now.
func (a Async[T]) Done() bool { return a.done && !a.loading }

// Start runs fn in the background, cancelling the run before it, if any.
// Call it from an event handler, Connected, a listener, Mount or a
// component's Init.
func (a *Async[T]) Start(ctx context.Context, fn func(ctx context.Context) (T, error)) {
	a.Cancel()
	a.gen++
	a.loading = true
	s, _ := ctx.Value(sessionKey{}).(*Session)
	if s == nil || !s.painted {
		a.pending = fn
		return
	}
	path, _ := ctx.Value(componentKey{}).(string)
	a.start(ctx, s, path, fn)
}

// Cancel stops the run, keeping the last value. Loading is false after.
func (a *Async[T]) Cancel() {
	a.pending = nil
	a.loading = false
	if a.run != nil {
		a.run.stop()
		a.run = nil
	}
}

// Set gives the field its value at once, as a finished run, cancelling
// any run.
func (a *Async[T]) Set(v T, err error) {
	a.Cancel()
	a.value, a.err, a.done = v, err, true
}

func (a *Async[T]) start(ctx context.Context, s *Session, path string, fn func(context.Context) (T, error)) {
	gen := a.gen
	// The work keeps the request's values, but not the session: it runs
	// outside the session's lock.
	vals := context.WithValue(context.WithoutCancel(ctx), sessionKey{}, nil)
	rctx, cancel := context.WithCancel(vals)
	r := &asyncRun{cancel: cancel, path: path}
	a.run = r
	s.addAsync(r)
	l := &listener{s: s, path: path, topic: fmt.Sprintf("Async[%s]", reflect.TypeFor[T]())}
	if b, ok := ctx.Value(baseKey{}).(base); ok {
		l.base = &base{r: b.r}
	}
	s.e.background(rctx, func(context.Context) {
		v, err := runAsync(rctx, fn)
		if rctx.Err() != nil {
			s.removeAsync(r)
			return // cancelled: nobody waits for it
		}
		l.fn = func(ctx context.Context, _ any) error {
			s.removeAsync(r)
			if a.gen != gen || a.run != r {
				return nil // started again, or cancelled
			}
			a.value, a.err, a.loading, a.done, a.run = v, err, false, true, nil
			if err != nil {
				// The template shows its error state; the app's log and,
				// in development, the error's page get it too.
				s.caughtError(ctx, err)
			}
			if a.then != nil {
				a.then(ctx, v, err)
			}
			return nil
		}
		s.deliver(rctx, l, struct{}{})
	})
}

func runAsync[T any](ctx context.Context, fn func(context.Context) (T, error)) (v T, err error) {
	defer func() {
		if r := recover(); r != nil {
			err = recovered("live: an Async's work panicked: %v", r)
		}
	}()
	return fn(ctx)
}

// startPending starts work Start left for the join.
func (a *Async[T]) startPending(ctx context.Context, s *Session, path string) {
	if fn := a.pending; fn != nil {
		a.pending = nil
		a.start(ctx, s, path, fn)
	}
}

func (a *Async[T]) hasPending() bool { return a.pending != nil }

// pendingAsync is an Async field, whatever its T.
type pendingAsync interface {
	startPending(ctx context.Context, s *Session, path string)
	hasPending() bool
}

// asyncRun is one running Start.
type asyncRun struct {
	once   sync.Once
	cancel context.CancelFunc
	path   string // the live component's identity path, "" for the page
}

func (r *asyncRun) stop() { r.once.Do(r.cancel) }

func (s *Session) addAsync(r *asyncRun) {
	s.asyncMu.Lock()
	defer s.asyncMu.Unlock()
	if s.asyncs == nil {
		s.asyncs = map[*asyncRun]bool{}
	}
	s.asyncs[r] = true
}

func (s *Session) removeAsync(r *asyncRun) {
	s.asyncMu.Lock()
	defer s.asyncMu.Unlock()
	delete(s.asyncs, r)
}

// running reports whether background work runs, whose result reaches the
// browser outside a reply.
func (s *Session) running() bool {
	s.asyncMu.Lock()
	defer s.asyncMu.Unlock()
	return len(s.asyncs) > 0
}

// stopAsync cancels the runs that keep(path) rejects; nil keep cancels
// them all.
func (s *Session) stopAsync(keep func(path string) bool) {
	s.asyncMu.Lock()
	defer s.asyncMu.Unlock()
	for r := range s.asyncs {
		if keep == nil || !keep(r.path) {
			r.stop()
			delete(s.asyncs, r)
		}
	}
}

// asyncFields calls fn with each Async field of v, a pointer to a page or
// a component, and of the structs it embeds.
func asyncFields(v reflect.Value, fn func(pendingAsync)) {
	for v.Kind() == reflect.Pointer || v.Kind() == reflect.Interface {
		if v.IsNil() {
			return
		}
		v = v.Elem()
	}
	if v.Kind() != reflect.Struct || !v.CanAddr() {
		return
	}
	for i := 0; i < v.NumField(); i++ {
		f := v.Field(i)
		if f.Kind() != reflect.Struct {
			continue
		}
		if p, ok := reflect.NewAt(f.Type(), f.Addr().UnsafePointer()).Interface().(pendingAsync); ok {
			fn(p)
		} else if v.Type().Field(i).Anonymous {
			asyncFields(f.Addr(), fn)
		}
	}
}

// pendingWork reports whether the page or a live component started work
// before the browser joined; s.mu is held.
func (s *Session) pendingWork() bool {
	found := false
	check := func(p pendingAsync) { found = found || p.hasPending() }
	asyncFields(reflect.ValueOf(s.page), check)
	for _, en := range s.comps {
		asyncFields(en.inst, check)
		check(&en.load)
	}
	return found
}

// startPendingWork starts what pendingWork found, now that the browser
// joined; s.mu is held.
func (s *Session) startPendingWork(ctx context.Context) {
	asyncFields(reflect.ValueOf(s.page), func(p pendingAsync) {
		p.startPending(context.WithValue(ctx, componentKey{}, ""), s, "")
	})
	for path, en := range s.comps {
		start := func(p pendingAsync) { p.startPending(context.WithValue(ctx, componentKey{}, path), s, path) }
		asyncFields(en.inst, start)
		start(&en.load)
	}
}
