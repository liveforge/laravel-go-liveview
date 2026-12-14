// Package liveotel reports live events to OpenTelemetry: a counter, a
// duration histogram and a size histogram per page and handler.
//
//	live.Config{Observer: liveotel.New(otel.GetMeterProvider())}
//
// It is its own module, so the live module stays free of dependencies.
package liveotel

import (
	"context"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"

	live "github.com/paulmanoni/laravel-go-liveview"
)

// Observer is a live.Observer that records to a meter.
type Observer struct {
	events   metric.Int64Counter
	duration metric.Float64Histogram
	bytes    metric.Int64Histogram
}

// New records with mp's meter "github.com/paulmanoni/laravel-go-liveview":
// live.events (count), live.event.duration (seconds) and
// live.event.size (bytes), each by live.page, live.handler and
// live.error (whether it failed).
func New(mp metric.MeterProvider) *Observer {
	m := mp.Meter("github.com/paulmanoni/laravel-go-liveview")
	o := &Observer{}
	o.events, _ = m.Int64Counter("live.events", metric.WithDescription("Events live pages ran"))
	o.duration, _ = m.Float64Histogram("live.event.duration", metric.WithUnit("s"), metric.WithDescription("How long an event's handler and render took"))
	o.bytes, _ = m.Int64Histogram("live.event.size", metric.WithUnit("By"), metric.WithDescription("The size of an event's reply"))
	return o
}

// Event records one event.
func (o *Observer) Event(ctx context.Context, e live.EventStats) {
	attrs := metric.WithAttributes(
		attribute.String("live.page", e.Page),
		attribute.String("live.handler", e.Handler),
		attribute.Bool("live.error", e.Error != ""),
	)
	o.events.Add(ctx, 1, attrs)
	o.duration.Record(ctx, e.Duration.Seconds(), attrs)
	o.bytes.Record(ctx, int64(e.Bytes), attrs)
}

var _ live.Observer = (*Observer)(nil)
