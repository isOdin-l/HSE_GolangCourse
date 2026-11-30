package telemetry

import (
	"context"
	"fmt"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
)

type PositionMetrics struct {
	staleChecks metric.Int64Counter
}

func NewPositionMetrics(meter metric.Meter, queueSize func() int) (*PositionMetrics, error) {
	staleChecks, err := meter.Int64Counter("tripgo.stale_checks",
		metric.WithDescription("Results of enqueueing stale trips"),
		metric.WithUnit("{trip}"))
	if err != nil {
		return nil, fmt.Errorf("create counter tripgo.stale_checks: %w", err)
	}

	if _, err := meter.Int64ObservableGauge("tripgo.position_requests.queue.size",
		metric.WithDescription("Trips waiting in the position request queue"),
		metric.WithUnit("{trip}"),
		metric.WithInt64Callback(func(_ context.Context, observer metric.Int64Observer) error {
			observer.Observe(int64(queueSize()))
			return nil
		}),
	); err != nil {
		return nil, fmt.Errorf("create gauge tripgo.position_requests.queue.size: %w", err)
	}

	return &PositionMetrics{staleChecks: staleChecks}, nil
}

func (m *PositionMetrics) StaleCheck(ctx context.Context, result string) {
	m.staleChecks.Add(ctx, 1, metric.WithAttributes(attribute.String("result", result)))
}
