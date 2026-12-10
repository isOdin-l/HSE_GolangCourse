package telemetry

import (
	"context"
	"fmt"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
	semconv "go.opentelemetry.io/otel/semconv/v1.37.0"
)

// Бизнес-метрики поездок
type TripMetrics struct {
	created   metric.Int64Counter
	completed metric.Int64Counter
	saved     metric.Int64Counter
}

func NewTripMetrics(meter metric.Meter) (*TripMetrics, error) {
	created, err := meter.Int64Counter("tripgo.trips.created",
		metric.WithDescription("Created trips"),
		metric.WithUnit("{trip}"))
	if err != nil {
		return nil, fmt.Errorf("create counter tripgo.trips.created: %w", err)
	}

	completed, err := meter.Int64Counter("tripgo.trips.completed",
		metric.WithDescription("Completed trips"),
		metric.WithUnit("{trip}"))
	if err != nil {
		return nil, fmt.Errorf("create counter tripgo.trips.completed: %w", err)
	}

	saved, err := meter.Int64Counter("tripgo.positions.saved",
		metric.WithDescription("Saved trip positions"),
		metric.WithUnit("{position}"))
	if err != nil {
		return nil, fmt.Errorf("create counter tripgo.positions.saved: %w", err)
	}

	return &TripMetrics{created: created, completed: completed, saved: saved}, nil
}

func (m *TripMetrics) TripCreated(ctx context.Context) {
	m.created.Add(ctx, 1)
}

func (m *TripMetrics) TripCompleted(ctx context.Context) {
	m.completed.Add(ctx, 1)
}

func (m *TripMetrics) PositionSaved(ctx context.Context) {
	m.saved.Add(ctx, 1)
}

// Показывает, сколько запросов обрабатывается прямо сейчас
type HTTPMetrics struct {
	activeRequests metric.Int64UpDownCounter
}

func NewHTTPMetrics(meter metric.Meter) (*HTTPMetrics, error) {
	active, err := meter.Int64UpDownCounter("http.server.active_requests",
		metric.WithDescription("Requests currently being handled"),
		metric.WithUnit("{request}"))
	if err != nil {
		return nil, fmt.Errorf("create updown counter http.server.active_requests: %w", err)
	}

	return &HTTPMetrics{activeRequests: active}, nil
}

func (m *HTTPMetrics) RequestStarted(ctx context.Context, method, route string) {
	m.activeRequests.Add(ctx, 1, httpRouteAttrs(method, route))
}

func (m *HTTPMetrics) RequestFinished(ctx context.Context, method, route string) {
	m.activeRequests.Add(ctx, -1, httpRouteAttrs(method, route))
}

func httpRouteAttrs(method, route string) metric.MeasurementOption {
	return metric.WithAttributes(
		semconv.HTTPRequestMethodKey.String(method),
		semconv.HTTPRouteKey.String(route),
	)
}

// GRPCMetrics описывает метрики gRPC-транспорта.
// Имена и лейблы зафиксированы в docs/observability.md, п. 4.
type GRPCMetrics struct {
	serverDuration metric.Float64Histogram
	clientDuration metric.Float64Histogram
}

func NewGRPCMetrics(meter metric.Meter) (*GRPCMetrics, error) {
	serverDuration, err := meter.Float64Histogram("rpc.server.duration",
		metric.WithDescription("Duration of incoming gRPC calls"),
		metric.WithUnit("s"))
	if err != nil {
		return nil, fmt.Errorf("create histogram rpc.server.duration: %w", err)
	}

	clientDuration, err := meter.Float64Histogram("rpc.client.duration",
		metric.WithDescription("Duration of outgoing gRPC calls"),
		metric.WithUnit("s"))
	if err != nil {
		return nil, fmt.Errorf("create histogram rpc.client.duration: %w", err)
	}

	return &GRPCMetrics{serverDuration: serverDuration, clientDuration: clientDuration}, nil
}

func (m *GRPCMetrics) ServerHandled(ctx context.Context, method string, code int64, duration time.Duration) {
	m.serverDuration.Record(ctx, duration.Seconds(), rpcAttributes(method, code))
}

func (m *GRPCMetrics) ClientHandled(ctx context.Context, method string, code int64, duration time.Duration) {
	m.clientDuration.Record(ctx, duration.Seconds(), rpcAttributes(method, code))
}

func rpcAttributes(method string, code int64) metric.MeasurementOption {
	return metric.WithAttributes(
		attribute.String("rpc.method", method),
		attribute.Int64("rpc.grpc.status_code", code),
	)
}

type MessagingMetrics struct {
	publishDuration  metric.Float64Histogram
	eventsPublished  metric.Int64Counter
	commandsConsumed metric.Int64Counter
	consumerLag      metric.Int64Gauge
}

func NewMessagingMetrics(meter metric.Meter) (*MessagingMetrics, error) {
	publishDuration, err := meter.Float64Histogram("messaging.publish.duration",
		metric.WithDescription("Duration of publishing a message to a destination"),
		metric.WithUnit("s"))
	if err != nil {
		return nil, fmt.Errorf("create histogram messaging.publish.duration: %w", err)
	}

	eventsPublished, err := meter.Int64Counter("tripgo.events.published",
		metric.WithDescription("Published trip events"),
		metric.WithUnit("{event}"))
	if err != nil {
		return nil, fmt.Errorf("create counter tripgo.events.published: %w", err)
	}

	commandsConsumed, err := meter.Int64Counter("tripgo.commands.consumed",
		metric.WithDescription("Consumed trip commands"),
		metric.WithUnit("{command}"))
	if err != nil {
		return nil, fmt.Errorf("create counter tripgo.commands.consumed: %w", err)
	}

	consumerLag, err := meter.Int64Gauge("tripgo.consumer.lag",
		metric.WithDescription("Consumer group lag"),
		metric.WithUnit("{message}"))
	if err != nil {
		return nil, fmt.Errorf("create gauge tripgo.consumer.lag: %w", err)
	}

	return &MessagingMetrics{
		publishDuration:  publishDuration,
		eventsPublished:  eventsPublished,
		commandsConsumed: commandsConsumed,
		consumerLag:      consumerLag,
	}, nil
}

func (m *MessagingMetrics) PublishRecorded(ctx context.Context, destination string, duration time.Duration) {
	m.publishDuration.Record(ctx, duration.Seconds(), metric.WithAttributes(
		attribute.String("messaging.destination.name", destination),
	))
}

func (m *MessagingMetrics) EventPublished(ctx context.Context, eventType, result string) {
	m.eventsPublished.Add(ctx, 1, metric.WithAttributes(
		attribute.String("event_type", eventType),
		attribute.String("result", result),
	))
}

func (m *MessagingMetrics) CommandConsumed(ctx context.Context, result string) {
	m.commandsConsumed.Add(ctx, 1, metric.WithAttributes(
		attribute.String("result", result),
	))
}

func (m *MessagingMetrics) ConsumerLag(ctx context.Context, lag int64) {
	m.consumerLag.Record(ctx, lag)
}
