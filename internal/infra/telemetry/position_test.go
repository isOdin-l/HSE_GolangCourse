package telemetry

import (
	"context"
	"testing"

	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
)

func TestPositionMetrics(t *testing.T) {
	reader := sdkmetric.NewManualReader()
	ctx := context.Background()
	queueSize := 3

	metrics, err := NewPositionMetrics(
		sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader)).Meter("test"),
		func() int { return queueSize },
	)
	if err != nil {
		t.Fatalf("NewPositionMetrics: %v", err)
	}

	metrics.StaleCheck(ctx, "queued")
	metrics.StaleCheck(ctx, "queued")
	metrics.StaleCheck(ctx, "dropped")

	var data metricdata.ResourceMetrics
	if err := reader.Collect(ctx, &data); err != nil {
		t.Fatalf("collect: %v", err)
	}

	var staleChecks metricdata.Sum[int64]
	var queueSizes metricdata.Gauge[int64]
	for _, scope := range data.ScopeMetrics {
		for _, m := range scope.Metrics {
			switch m.Name {
			case "tripgo.stale_checks":
				var ok bool
				staleChecks, ok = m.Data.(metricdata.Sum[int64])
				if !ok {
					t.Fatalf("tripgo.stale_checks data = %T, want Sum[int64]", m.Data)
				}
			case "tripgo.position_requests.queue.size":
				var ok bool
				queueSizes, ok = m.Data.(metricdata.Gauge[int64])
				if !ok {
					t.Fatalf("tripgo.position_requests.queue.size data = %T, want Gauge[int64]", m.Data)
				}
			}
		}
	}

	results := make(map[string]int64)
	for _, point := range staleChecks.DataPoints {
		results[attributeStringSet(point.Attributes)] = point.Value
	}
	wantValue(t, results, "result=queued;", 2)
	wantValue(t, results, "result=dropped;", 1)

	if len(queueSizes.DataPoints) != 1 {
		t.Fatalf("queue size points = %d, want 1", len(queueSizes.DataPoints))
	}
	if got := queueSizes.DataPoints[0].Value; got != int64(queueSize) {
		t.Errorf("queue size = %d, want %d", got, queueSize)
	}
}
