package livelaravel

import (
	"context"
	"database/sql"
	"database/sql/driver"

	"go.laravel.com/db"
)

// CountingDriver is d, telling count of each query that reaches the
// database.
func CountingDriver(d db.Driver, count func(query string)) db.Driver { return countingDriver{d, count} }

type countingDriver struct {
	db.Driver
	count func(query string)
}

func (d countingDriver) Open(cfg db.Config) (*sql.DB, db.Dialect, error) {
	pool, dialect, err := d.Driver.Open(cfg)
	if err != nil {
		return nil, dialect, err
	}
	return sql.OpenDB(countingConnector{sharedConnector{&answers{pool: pool}}, d.count}), dialect, nil
}

type countingConnector struct {
	sharedConnector
	count func(query string)
}

func (c countingConnector) Connect(context.Context) (driver.Conn, error) {
	return countingConn{&sharedConn{a: c.a}, c.count}, nil
}

type countingConn struct {
	*sharedConn
	count func(query string)
}

func (c countingConn) QueryContext(ctx context.Context, query string, args []driver.NamedValue) (driver.Rows, error) {
	c.count(query)
	return c.sharedConn.QueryContext(context.WithValue(ctx, sinceKey{}, nil), query, args)
}
