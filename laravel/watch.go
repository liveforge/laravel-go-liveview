package livelaravel

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"reflect"
	"regexp"
	"strings"
	"sync"
	"time"
	"unsafe"

	"github.com/liveforge/laravel-go-liveview/internal/watchhook"
	"go.laravel.com/db"
)

// live.Watch in an app: the framework's model events say what changed,
// and pages that load for the same change share one answer from the
// database.

// modelChanged tells live.Watch of a model.Created, Updated or Deleted.
// One listener takes every event, once its transaction committed.
func modelChanged(ctx context.Context, e any) error {
	v := reflect.ValueOf(e)
	i, _ := modelEvents.LoadOrStore(v.Type(), modelField(v.Type()))
	if field := i.(int); field >= 0 {
		m := v.Field(field)
		for m.Kind() == reflect.Pointer && !m.IsNil() {
			m = m.Elem()
		}
		var ids []any
		if m.Kind() == reflect.Struct {
			if id := m.FieldByName("ID"); id.IsValid() && id.CanInterface() {
				ids = append(ids, id.Interface())
			}
		}
		watchhook.Changed(ctx, v.Field(field).Type(), ids)
	}
	return nil
}

var modelEvents sync.Map // reflect.Type of an event -> int, its Model field or -1

func modelField(t reflect.Type) int {
	kind, _, generic := strings.Cut(t.Name(), "[")
	if t.Kind() != reflect.Struct || t.PkgPath() != "go.laravel.com/model" || !generic || kind != "Created" && kind != "Updated" && kind != "Deleted" {
		return -1
	}
	f, ok := t.FieldByName("Model")
	if !ok {
		return -1
	}
	return f.Index[0]
}

// shareReads is the default Config.WatchReads. Every page a change
// reaches loads again, and many ask the database the same thing: the same
// SQL with the same arguments is asked once, and its rows kept in memory
// for the others, for a second at most, and never for a change that came
// after the question. Only the app's own connection shares, outside a
// transaction. What an event, a first load or a save reads is always
// asked.
func shareReads(ctx context.Context, since uint64) (out context.Context) {
	out = ctx
	defer func() {
		if recover() != nil { // no application on ctx, so no database
			out = ctx
		}
	}()
	conn := db.From(ctx)
	if conn.InTransaction() || conn.Pool() == nil {
		return ctx
	}
	shared, ok := withPool(conn, sharedPoolOf(conn.Pool()))
	if !ok {
		return ctx
	}
	return shared.Context(context.WithValue(ctx, sinceKey{}, since))
}

type sinceKey struct{}

var sharedPools sync.Map // the app's *sql.DB -> the *sql.DB that shares its answers

func sharedPoolOf(pool *sql.DB) *sql.DB {
	if p, ok := sharedPools.Load(pool); ok {
		return p.(*sql.DB)
	}
	mine := sql.OpenDB(sharedConnector{&answers{pool: pool, by: map[string]*answer{}}})
	p, loaded := sharedPools.LoadOrStore(pool, mine)
	if loaded {
		_ = mine.Close()
	}
	return p.(*sql.DB)
}

// withPool is a copy of conn, with its driver, its encrypter and its
// logger, whose queries run on pool. The framework has no function for
// it, so the copy's two fields are written here; if a release renames
// them, ok is false and nothing is shared.
func withPool(conn *db.DB, pool *sql.DB) (out *db.DB, ok bool) {
	out = conn.WithMorphs(conn.Morphs()...) // copies what the connection is made of
	inner := reflect.ValueOf(out).Elem().FieldByName("database")
	if inner.Kind() != reflect.Pointer || inner.Pointer() == reflect.ValueOf(conn).Elem().FieldByName("database").Pointer() {
		return conn, unshared()
	}
	inner = inner.Elem()
	at, readers := inner.FieldByName("pool"), inner.FieldByName("readers")
	if !at.IsValid() || at.Type() != reflect.TypeFor[*sql.DB]() || !readers.IsValid() || readers.Type() != reflect.TypeFor[[]*sql.DB]() {
		return conn, unshared()
	}
	*(**sql.DB)(unsafe.Pointer(at.UnsafeAddr())) = pool
	// A replica may not have the change yet: the writer has.
	*(*[]*sql.DB)(unsafe.Pointer(readers.UnsafeAddr())) = nil
	return out, true
}

var unsharedOnce sync.Once

func unshared() bool {
	unsharedOnce.Do(func() {
		slog.Warn("live: this release of go.laravel.com keeps its database another way: pages that Watch the same rows each ask for them")
	})
	return false
}

// answers are the reads a pool's watching pages share.
type answers struct {
	pool *sql.DB
	mu   sync.Mutex
	by   map[string]*answer
}

type answer struct {
	began uint64 // the changes it is sure to have seen
	done  chan struct{}
	sets  []rowSet
	err   error
}

// answerKept is how long an answer is kept from when it was asked for.
const answerKept = time.Second

func (a *answers) read(ctx context.Context, since uint64, query string, args []any) ([]rowSet, error) {
	key, ok := answerKey(query, args)
	if !ok {
		return a.ask(ctx, query, args)
	}
	a.mu.Lock()
	if got := a.by[key]; got != nil && got.began >= since {
		a.mu.Unlock()
		select {
		case <-got.done:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
		if got.err == nil {
			return got.sets, nil
		}
		return a.ask(ctx, query, args)
	}
	mine := &answer{began: watchhook.Seq(), done: make(chan struct{})}
	a.by[key] = mine
	a.mu.Unlock()
	time.AfterFunc(answerKept, func() {
		a.mu.Lock()
		if a.by[key] == mine {
			delete(a.by, key)
		}
		a.mu.Unlock()
	})
	mine.err = errors.New("live: a shared read panicked")
	defer close(mine.done)
	// Others wait for it: it outlives the page that asked first.
	qctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
	defer cancel()
	mine.sets, mine.err = a.ask(qctx, query, args)
	return mine.sets, mine.err
}

func (a *answers) ask(ctx context.Context, query string, args []any) ([]rowSet, error) {
	rows, err := a.pool.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	return readSets(rows)
}

// Reads that lock, write, or answer differently each time aren't shared.
var unshareable = regexp.MustCompile(`(?i)\bfor\s+(update|share|no\s+key|key\s+share)\b|\block\s+in\b|\binto\b|\b(current|session)_user\b|\b(nextval|setval|set_config|current_setting|pg_\w*advisory\w*|get_lock|release_lock|pg_notify|random\w*|rand|gen_random_uuid|uuid\w*|last_insert\w*)\s*\(`)

// answerKey names a select and its arguments; false for one that isn't
// shared.
func answerKey(query string, args []any) (string, bool) {
	q := strings.TrimLeft(query, " \t\r\n(")
	if len(q) < 7 || !strings.EqualFold(q[:6], "select") || unshareable.MatchString(q) {
		return "", false
	}
	var b strings.Builder
	b.WriteString(query)
	for _, arg := range args {
		switch v := arg.(type) {
		case nil, bool, int, int8, int16, int32, int64, uint, uint8, uint16, uint32, uint64, float32, float64, string, []byte:
			fmt.Fprintf(&b, "\x00%T %q", v, fmt.Sprint(v))
		case time.Time:
			fmt.Fprintf(&b, "\x00time %s", v.Format(time.RFC3339Nano))
		default:
			return "", false
		}
	}
	return b.String(), true
}

// rowSet is a query's rows, read whole.
type rowSet struct {
	columns, types []string
	rows           [][]any
}

func readSets(rows *sql.Rows) ([]rowSet, error) {
	defer rows.Close()
	var sets []rowSet
	for {
		columns, err := rows.Columns()
		if err != nil {
			return nil, err
		}
		kinds, err := rows.ColumnTypes()
		if err != nil {
			return nil, err
		}
		set := rowSet{columns: columns}
		for _, k := range kinds {
			set.types = append(set.types, k.DatabaseTypeName())
		}
		for rows.Next() {
			row, to := make([]any, len(columns)), make([]any, len(columns))
			for i := range row {
				to[i] = &row[i]
			}
			if err := rows.Scan(to...); err != nil {
				return nil, err
			}
			set.rows = append(set.rows, row)
		}
		sets = append(sets, set)
		if !rows.NextResultSet() {
			return sets, rows.Err()
		}
	}
}

// The driver under a shared pool: its selects are shared, and the rest
// goes to the app's own pool.

type sharedConnector struct{ a *answers }

func (c sharedConnector) Connect(context.Context) (driver.Conn, error) {
	return &sharedConn{a: c.a}, nil
}
func (c sharedConnector) Driver() driver.Driver { return sharedDriver{} }

var errSharedPool = errors.New("live: a watch's load runs queries only on the app's connection")

type sharedDriver struct{}

func (sharedDriver) Open(string) (driver.Conn, error) { return nil, errSharedPool }

type sharedConn struct {
	a  *answers
	tx *sql.Tx
}

func (c *sharedConn) Prepare(string) (driver.Stmt, error) { return nil, errSharedPool }
func (c *sharedConn) Close() error                        { return nil }
func (c *sharedConn) Begin() (driver.Tx, error) {
	return c.BeginTx(context.Background(), driver.TxOptions{})
}

func (c *sharedConn) BeginTx(ctx context.Context, o driver.TxOptions) (driver.Tx, error) {
	tx, err := c.a.pool.BeginTx(ctx, &sql.TxOptions{Isolation: sql.IsolationLevel(o.Isolation), ReadOnly: o.ReadOnly})
	if err != nil {
		return nil, err
	}
	c.tx = tx
	return sharedTx{c, tx}, nil
}

type sharedTx struct {
	c  *sharedConn
	tx *sql.Tx
}

func (t sharedTx) Commit() error   { t.c.tx = nil; return t.tx.Commit() }
func (t sharedTx) Rollback() error { t.c.tx = nil; return t.tx.Rollback() }

// CheckNamedValue leaves arguments for the app's own driver to check.
func (c *sharedConn) CheckNamedValue(*driver.NamedValue) error { return nil }

func plainArgs(named []driver.NamedValue) []any {
	args := make([]any, len(named))
	for i, a := range named {
		args[i] = a.Value
		if a.Name != "" {
			args[i] = sql.Named(a.Name, a.Value)
		}
	}
	return args
}

func (c *sharedConn) ExecContext(ctx context.Context, query string, args []driver.NamedValue) (driver.Result, error) {
	if c.tx != nil {
		return c.tx.ExecContext(ctx, query, plainArgs(args)...)
	}
	return c.a.pool.ExecContext(ctx, query, plainArgs(args)...)
}

func (c *sharedConn) QueryContext(ctx context.Context, query string, args []driver.NamedValue) (driver.Rows, error) {
	var sets []rowSet
	var err error
	since, watching := ctx.Value(sinceKey{}).(uint64)
	switch {
	case c.tx != nil:
		var rows *sql.Rows
		if rows, err = c.tx.QueryContext(ctx, query, plainArgs(args)...); err == nil {
			sets, err = readSets(rows)
		}
	case watching:
		sets, err = c.a.read(ctx, since, query, plainArgs(args))
	default:
		sets, err = c.a.ask(ctx, query, plainArgs(args))
	}
	if err != nil {
		return nil, err
	}
	return &sharedRows{sets: sets}, nil
}

type sharedRows struct {
	sets []rowSet
	next int
}

func (r *sharedRows) Columns() []string                       { return r.sets[0].columns }
func (r *sharedRows) ColumnTypeDatabaseTypeName(i int) string { return r.sets[0].types[i] }
func (r *sharedRows) Close() error                            { return nil }

func (r *sharedRows) Next(dest []driver.Value) error {
	if r.next == len(r.sets[0].rows) {
		return io.EOF
	}
	for i, v := range r.sets[0].rows[r.next] {
		dest[i] = v
	}
	r.next++
	return nil
}

func (r *sharedRows) HasNextResultSet() bool { return len(r.sets) > 1 }

func (r *sharedRows) NextResultSet() error {
	if len(r.sets) < 2 {
		return io.EOF
	}
	r.sets, r.next = r.sets[1:], 0
	return nil
}
