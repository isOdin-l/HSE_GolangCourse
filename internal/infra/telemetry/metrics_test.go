package telemetry

import (
	"context"
	"testing"
	"time"

	"go.opentelemetry.io/otel/attribute"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
)

func gaugeByAttrs(t *testing.T, reader *sdkmetric.ManualReader, name string) (map[string]int64, bool) {
	t.Helper()

	var data metricdata.ResourceMetrics
	if err := reader.Collect(context.Background(), &data); err != nil {
		t.Fatalf("collect: %v", err)
	}

	for _, scope := range data.ScopeMetrics {
		for _, m := range scope.Metrics {
			if m.Name != name {
				continue
			}

			sum, ok := m.Data.(metricdata.Sum[int64])
			if !ok {
				t.Fatalf("%s is not a Sum[int64] metric, got %T", name, m.Data)
			}

			out := make(map[string]int64, len(sum.DataPoints))
			for _, dp := range sum.DataPoints {
				out[attributeStringSet(dp.Attributes)] += dp.Value
			}

			return out, true
		}
	}

	return nil, false
}

func checkGauge(t *testing.T, data metricdata.ResourceMetrics, name string, want int64) {
	t.Helper()

	for _, scope := range data.ScopeMetrics {
		for _, m := range scope.Metrics {
			if m.Name != name {
				continue
			}

			gauge, ok := m.Data.(metricdata.Gauge[int64])
			if !ok {
				t.Fatalf("%s is not a Gauge[int64], got %T", name, m.Data)
			}
			if len(gauge.DataPoints) != 1 {
				t.Fatalf("%s data points = %d, want 1", name, len(gauge.DataPoints))
			}
			if gauge.DataPoints[0].Value != want {
				t.Errorf("%s = %d, want %d", name, gauge.DataPoints[0].Value, want)
			}

			return
		}
	}

	t.Fatalf("%s was not reported", name)
}

func attributeStringSet(set attribute.Set) string {
	out := ""

	for _, kv := range set.ToSlice() {
		out += string(kv.Key) + "=" + kv.Value.String() + ";"
	}

	return out
}

func wantValue(t *testing.T, gauges map[string]int64, attrs string, want int64) {
	t.Helper()

	if got, ok := gauges[attrs]; !ok || got != want {
		t.Errorf("value for %q = (%d, ok=%t), want %d", attrs, got, ok, want)
	}
}

func TestTripMetricsCounts(t *testing.T) {
	reader := sdkmetric.NewManualReader()
	ctx := context.Background()

	metrics, err := NewTripMetrics(sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader)).Meter("test"))
	if err != nil {
		t.Fatalf("NewTripMetrics: %v", err)
	}

	metrics.TripCreated(ctx)
	metrics.TripCreated(ctx)
	metrics.TripCompleted(ctx)

	created, ok := gaugeByAttrs(t, reader, "tripgo.trips.created")
	if !ok {
		t.Fatal("tripgo.trips.created was not reported")
	}

	for attrs, value := range created {
		if attrs != "" {
			t.Errorf("tripgo.trips.created has unexpected labels %q (value %d)", attrs, value)
		}
		if value != 2 {
			t.Errorf("tripgo.trips.created = %d, want 2", value)
		}
	}

	completed, ok := gaugeByAttrs(t, reader, "tripgo.trips.completed")
	if !ok {
		t.Fatal("tripgo.trips.completed was not reported")
	}
	if completed[""] != 1 {
		t.Errorf("tripgo.trips.completed = %d, want 1", completed[""])
	}
}

func TestHTTPMetricsUpDownCounter(t *testing.T) {
	reader := sdkmetric.NewManualReader()
	ctx := context.Background()

	metrics, err := NewHTTPMetrics(sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader)).Meter("test"))
	if err != nil {
		t.Fatalf("NewHTTPMetrics: %v", err)
	}

	template := "/api/v1/trips/{tripId}"

	metrics.RequestStarted(ctx, "POST", "/api/v1/trips")
	metrics.RequestStarted(ctx, "GET", template)

	_, ok := gaugeByAttrs(t, reader, "http.server.active_requests")
	if !ok {
		t.Fatal("http.server.active_requests was not reported")
	}

	active, _ := gaugeByAttrs(t, reader, "http.server.active_requests")
	wantValue(t, active, "http.request.method=POST;http.route=/api/v1/trips;", 1)
	wantValue(t, active, "http.request.method=GET;http.route="+template+";", 1)

	metrics.RequestFinished(ctx, "POST", "/api/v1/trips")

	active, _ = gaugeByAttrs(t, reader, "http.server.active_requests")
	wantValue(t, active, "http.request.method=POST;http.route=/api/v1/trips;", 0)
}

func TestMessagingMetrics(t *testing.T) {
	reader := sdkmetric.NewManualReader()
	ctx := context.Background()

	metrics, err := NewMessagingMetrics(sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader)).Meter("test"))
	if err != nil {
		t.Fatalf("NewMessagingMetrics: %v", err)
	}

	metrics.PublishRecorded(ctx, "trip.events.v1", 10*time.Millisecond)
	metrics.EventPublished(ctx, "trip.completed", "ok")
	metrics.EventPublished(ctx, "trip.completed", "error")
	metrics.CommandConsumed(ctx, "ok")
	metrics.CommandConsumed(ctx, "duplicate")
	metrics.CommandConsumed(ctx, "dlq")
	metrics.ConsumerLag(ctx, 5)

	published, ok := gaugeByAttrs(t, reader, "tripgo.events.published")
	if !ok {
		t.Fatal("tripgo.events.published was not reported")
	}
	wantValue(t, published, "event_type=trip.completed;result=error;", 1)
	wantValue(t, published, "event_type=trip.completed;result=ok;", 1)

	consumed, ok := gaugeByAttrs(t, reader, "tripgo.commands.consumed")
	if !ok {
		t.Fatal("tripgo.commands.consumed was not reported")
	}
	wantValue(t, consumed, "result=dlq;", 1)
	wantValue(t, consumed, "result=duplicate;", 1)
	wantValue(t, consumed, "result=ok;", 1)

	var data metricdata.ResourceMetrics
	if err := reader.Collect(ctx, &data); err != nil {
		t.Fatalf("collect: %v", err)
	}

	checkGauge(t, data, "tripgo.consumer.lag", 5)

	for _, scope := range data.ScopeMetrics {
		for _, m := range scope.Metrics {
			if m.Name != "messaging.publish.duration" {
				continue
			}

			histogram, ok := m.Data.(metricdata.Histogram[float64])
			if !ok {
				t.Fatalf("messaging.publish.duration is not a Histogram[float64], got %T", m.Data)
			}
			if len(histogram.DataPoints) != 1 {
				t.Fatalf("data points = %d, want 1", len(histogram.DataPoints))
			}
			got, ok := histogram.DataPoints[0].Attributes.Value("messaging.destination.name")
			if !ok || got.AsString() != "trip.events.v1" {
				t.Errorf("messaging.destination.name = %q, want trip.events.v1", got.AsString())
			}
			if histogram.DataPoints[0].Count != 1 {
				t.Errorf("count = %d, want 1", histogram.DataPoints[0].Count)
			}

			return
		}
	}

	t.Fatal("messaging.publish.duration was not reported")
}

func TestTripMetricsPositionsSaved(t *testing.T) {
	reader := sdkmetric.NewManualReader()
	ctx := context.Background()

	metrics, err := NewTripMetrics(sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader)).Meter("test"))
	if err != nil {
		t.Fatalf("NewTripMetrics: %v", err)
	}

	metrics.PositionSaved(ctx)
	metrics.PositionSaved(ctx)

	saved, ok := gaugeByAttrs(t, reader, "tripgo.positions.saved")
	if !ok {
		t.Fatal("tripgo.positions.saved was not reported")
	}
	if saved[""] != 2 {
		t.Errorf("tripgo.positions.saved = %d, want 2", saved[""])
	}
}
