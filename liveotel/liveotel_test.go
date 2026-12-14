package liveotel

import (
	"context"
	"testing"
	"time"

	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"

	live "github.com/paulmanoni/laravel-go-liveview"
)

func TestObserver(t *testing.T) {
	r := sdkmetric.NewManualReader()
	o := New(sdkmetric.NewMeterProvider(sdkmetric.WithReader(r)))
	o.Event(context.Background(), live.EventStats{Page: "*orders.List", Handler: "Save", Duration: 20 * time.Millisecond, Bytes: 300})
	o.Event(context.Background(), live.EventStats{Page: "*orders.List", Handler: "Save", Error: "no"})
	var rm metricdata.ResourceMetrics
	if err := r.Collect(context.Background(), &rm); err != nil {
		t.Fatal(err)
	}
	names := map[string]bool{}
	for _, sm := range rm.ScopeMetrics {
		for _, m := range sm.Metrics {
			names[m.Name] = true
			if m.Name == "live.events" {
				sum := m.Data.(metricdata.Sum[int64])
				if len(sum.DataPoints) != 2 {
					t.Fatalf("by error: %+v", sum.DataPoints)
				}
			}
		}
	}
	for _, n := range []string{"live.events", "live.event.duration", "live.event.size"} {
		if !names[n] {
			t.Errorf("no %s in %v", n, names)
		}
	}
}
