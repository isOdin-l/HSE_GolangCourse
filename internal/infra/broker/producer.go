package broker

import (
	"context"
	"fmt"
	"time"

	"github.com/twmb/franz-go/pkg/kgo"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"
	"go.opentelemetry.io/otel/trace/noop"
)

const (
	publishResultOK    = "ok"
	publishResultError = "error"

	instrumentationName = "github.com/isOdin-l/HSE_GolangCourse.git/internal/infra/kafka"
)

type Metrics interface {
	PublishRecorded(ctx context.Context, destination string, duration time.Duration)
	EventPublished(ctx context.Context, eventType, result string)
}

type Publisher interface {
	Publish(ctx context.Context, topic, key string, value []byte, headers []kgo.RecordHeader) error
}

type Producer struct {
	client         *kgo.Client
	metrics        Metrics
	tracer         trace.Tracer
	publishTimeout time.Duration
}

func NewProducer(
	brokers []string,
	publishTimeout time.Duration,
	metrics Metrics,
	tp trace.TracerProvider,
) (*Producer, error) {
	client, err := kgo.NewClient(
		kgo.SeedBrokers(brokers...),
		kgo.RequiredAcks(kgo.AllISRAcks()),
	)
	if err != nil {
		return nil, fmt.Errorf("create kafka client: %w", err)
	}

	tracer := noop.NewTracerProvider().Tracer(instrumentationName)
	if tp != nil {
		tracer = tp.Tracer(instrumentationName)
	}

	return &Producer{
		client:         client,
		metrics:        metrics,
		tracer:         tracer,
		publishTimeout: publishTimeout,
	}, nil
}

func (p *Producer) Publish(
	ctx context.Context,
	topic, key string,
	value []byte,
	headers []kgo.RecordHeader,
) error {
	ctx, span := p.tracer.Start(ctx, "messaging.publish",
		trace.WithSpanKind(trace.SpanKindProducer),
		trace.WithAttributes(
			attribute.String("messaging.system", "kafka"),
			attribute.String("messaging.destination.name", topic),
			attribute.String("messaging.operation", "publish"),
		),
	)
	defer span.End()

	started := time.Now()
	defer func() {
		if p.metrics != nil {
			p.metrics.PublishRecorded(context.WithoutCancel(ctx), topic, time.Since(started))
		}
	}()

	if p.publishTimeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, p.publishTimeout)
		defer cancel()
	}

	record := &kgo.Record{
		Topic:   topic,
		Key:     []byte(key),
		Value:   value,
		Headers: headers,
	}

	if err := p.client.ProduceSync(ctx, record).FirstErr(); err != nil {
		span.RecordError(err)
		span.SetStatus(codes.Error, err.Error())

		return fmt.Errorf("publish to %s: %w", topic, err)
	}

	return nil
}

func (p *Producer) Close() {
	if p.client == nil {
		return
	}

	p.client.Close()
}
