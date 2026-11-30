package telemetry

import (
	"context"
	"fmt"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
)

type PositionMetrics struct {
	staleChecks     metric.Int64Counter
	workersActive   metric.Int64UpDownCounter
	requests        metric.Int64Counter
	requestDuration metric.Float64Histogram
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

	workersActive, err := meter.Int64UpDownCounter("tripgo.position_requests.workers.active",
		metric.WithDescription("Workers currently processing position requests"),
		metric.WithUnit("{worker}"))
	if err != nil {
		return nil, fmt.Errorf("create updown counter tripgo.position_requests.workers.active: %w", err)
	}

	requests, err := meter.Int64Counter("tripgo.position_requests",
		metric.WithDescription("Position requests to Push Service"),
		metric.WithUnit("{request}"))
	if err != nil {
		return nil, fmt.Errorf("create counter tripgo.position_requests: %w", err)
	}

	requestDuration, err := meter.Float64Histogram("tripgo.position_requests.duration",
		metric.WithDescription("Position request duration"),
		metric.WithUnit("s"))
	if err != nil {
		return nil, fmt.Errorf("create histogram tripgo.position_requests.duration: %w", err)
	}

	return &PositionMetrics{
		staleChecks:     staleChecks,
		workersActive:   workersActive,
		requests:        requests,
		requestDuration: requestDuration,
	}, nil
}

func (m *PositionMetrics) StaleCheck(ctx context.Context, result string) {
	m.staleChecks.Add(ctx, 1, metric.WithAttributes(attribute.String("result", result)))
}

func (m *PositionMetrics) WorkersActive(ctx context.Context, delta int64) {
	m.workersActive.Add(ctx, delta)
}

func (m *PositionMetrics) PositionRequest(ctx context.Context, result string, duration time.Duration) {
	attrs := metric.WithAttributes(attribute.String("result", result))
	m.requests.Add(ctx, 1, attrs)
	m.requestDuration.Record(ctx, duration.Seconds(), attrs)
}

func (m *PositionMetrics) PositionRequestCancelled(ctx context.Context) {
	m.requests.Add(ctx, 1, metric.WithAttributes(attribute.String("result", "cancelled")))
}
