package broker

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"sync"
	"time"

	"github.com/twmb/franz-go/pkg/kadm"
	"github.com/twmb/franz-go/pkg/kgo"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/trace"
	"go.opentelemetry.io/otel/trace/noop"
)

const (
	maxPollRecords = 16

	fetchMaxWait     = time.Second
	brokerErrorDelay = time.Second
	lagReadTimeout   = 5 * time.Second
	lagReportPeriod  = 10 * time.Second
)

type Handler func(ctx context.Context, message Message) error

type ConsumerMetrics interface {
	ConsumerLag(ctx context.Context, lag int64)
}

type ConsumerLogger interface {
	Info(ctx context.Context, msg string, args ...any)
	Error(ctx context.Context, msg string, args ...any)
}

type Consumer struct {
	client        *kgo.Client
	admin         *kadm.Client
	handler       Handler
	metrics       ConsumerMetrics
	log           ConsumerLogger
	group         string
	commitTimeout time.Duration
	tracer        trace.Tracer
	propagator    propagation.TextMapPropagator

	stop     chan struct{}
	done     chan struct{}
	stopOnce sync.Once
}

func NewConsumer(
	brokers []string,
	group, topic string,
	commitTimeout time.Duration,
	handler Handler,
	log ConsumerLogger,
	metrics ConsumerMetrics,
	tp trace.TracerProvider,
) (*Consumer, error) {
	if commitTimeout <= 0 {
		return nil, fmt.Errorf("kafka offset commit timeout must be positive: %s", commitTimeout)
	}

	client, err := kgo.NewClient(
		kgo.SeedBrokers(brokers...),
		kgo.ConsumerGroup(group),
		kgo.ConsumeTopics(topic),
		kgo.DisableAutoCommit(),
		kgo.BlockRebalanceOnPoll(),
		kgo.FetchMaxWait(fetchMaxWait),
	)
	if err != nil {
		return nil, fmt.Errorf("create kafka consumer: %w", err)
	}

	tracer := noop.NewTracerProvider().Tracer(instrumentationName)
	if tp != nil {
		tracer = tp.Tracer(instrumentationName)
	}

	return &Consumer{
		client:        client,
		admin:         kadm.NewClient(client),
		handler:       handler,
		metrics:       metrics,
		log:           log,
		group:         group,
		commitTimeout: commitTimeout,
		tracer:        tracer,
		propagator:    propagation.TraceContext{},
		stop:          make(chan struct{}),
		done:          make(chan struct{}),
	}, nil
}

func (c *Consumer) Run(ctx context.Context) {
	defer close(c.done)
	defer c.client.CloseAllowingRebalance()

	pollCtx, cancelPoll := context.WithCancel(ctx)
	var background sync.WaitGroup
	background.Go(func() {
		select {
		case <-c.stop:
			cancelPoll()
		case <-pollCtx.Done():
		}
	})
	background.Go(func() { c.reportLag(pollCtx) })
	defer func() {
		cancelPoll()
		background.Wait()
	}()

	for pollCtx.Err() == nil {
		fetches := c.client.PollRecords(pollCtx, maxPollRecords)
		if pollCtx.Err() != nil || fetches.IsClientClosed() {
			return
		}

		fetchErrors := fetches.Errors()
		for _, fetchErr := range fetchErrors {
			c.logError(ctx, "poll trip commands",
				"topic", fetchErr.Topic, "partition", fetchErr.Partition, "error", fetchErr.Err)
		}

		rewound := c.processFetches(ctx, fetches)
		c.client.AllowRebalance()

		if rewound || (len(fetchErrors) > 0 && fetches.NumRecords() == 0) {
			timer := time.NewTimer(brokerErrorDelay)
			select {
			case <-pollCtx.Done():
			case <-timer.C:
			}
			timer.Stop()
		}
	}
}

func (c *Consumer) processFetches(ctx context.Context, fetches kgo.Fetches) bool {
	partitionCount := 0
	fetches.EachTopic(func(ft kgo.FetchTopic) {
		partitionCount += len(ft.Partitions)
	})

	failed := make(chan *kgo.Record, partitionCount)
	var wg sync.WaitGroup
	fetches.EachTopic(func(ft kgo.FetchTopic) {
		ft.EachPartition(func(fp kgo.FetchPartition) {
			records := fp.Records
			wg.Go(func() {
				slices.SortFunc(records, func(a, b *kgo.Record) int {
					return cmp.Compare(a.Offset, b.Offset)
				})
				if record := c.processPartition(ctx, records); record != nil {
					failed <- record
				}
			})
		})
	})
	wg.Wait()
	close(failed)

	offsets := make(map[string]map[int32]kgo.EpochOffset)
	for record := range failed {
		if offsets[record.Topic] == nil {
			offsets[record.Topic] = make(map[int32]kgo.EpochOffset)
		}
		offsets[record.Topic][record.Partition] = kgo.EpochOffset{
			Epoch: record.LeaderEpoch, Offset: record.Offset,
		}
	}
	c.client.SetOffsets(offsets)

	return len(offsets) > 0
}

func (c *Consumer) processPartition(ctx context.Context, records []*kgo.Record) *kgo.Record {
	for _, record := range records {
		select {
		case <-ctx.Done():
			return nil
		case <-c.stop:
			return nil
		default:
		}

		message := messageFromRecord(record)
		processCtx, span := c.startRecordSpan(ctx, record)

		err := c.handler(processCtx, message)
		if err != nil {
			span.RecordError(err)
			span.SetStatus(codes.Error, err.Error())
		}
		span.End()
		if err != nil {
			return record
		}

		commitCtx, cancel := context.WithTimeout(ctx, c.commitTimeout)
		err = c.client.CommitRecords(commitCtx, record)
		cancel()
		if err != nil {
			c.logError(ctx, "commit trip command offset",
				"topic", message.Topic,
				"partition", message.Partition,
				"offset", message.Offset,
				"error", err,
			)

			return record
		}
	}

	return nil
}

func (c *Consumer) startRecordSpan(ctx context.Context, record *kgo.Record) (context.Context, trace.Span) {
	ctx = c.propagator.Extract(ctx, recordCarrier{record: record})

	return c.tracer.Start(ctx, "messaging.process",
		trace.WithSpanKind(trace.SpanKindConsumer),
		trace.WithAttributes(
			attribute.String("messaging.system", "kafka"),
			attribute.String("messaging.destination.name", record.Topic),
			attribute.String("messaging.operation", "process"),
			attribute.Int("messaging.kafka.partition", int(record.Partition)),
			attribute.Int64("messaging.kafka.offset", record.Offset),
		),
	)
}

func (c *Consumer) reportLag(ctx context.Context) {
	ticker := time.NewTicker(lagReportPeriod)
	defer ticker.Stop()

	c.recordLag(ctx)

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			c.recordLag(ctx)
		}
	}
}

func (c *Consumer) recordLag(ctx context.Context) {
	if c.metrics == nil || c.admin == nil {
		return
	}

	lagCtx, cancel := context.WithTimeout(ctx, lagReadTimeout)
	defer cancel()

	lags, err := c.admin.Lag(lagCtx, c.group)
	if err != nil {
		if ctx.Err() == nil {
			c.logError(ctx, "read consumer lag", "error", err)
		}
		return
	}

	lag, ok := lags[c.group]
	if !ok || lag.Error() != nil {
		return
	}

	c.metrics.ConsumerLag(ctx, lag.Lag.Total())
}

func (c *Consumer) Stop() {
	c.stopOnce.Do(func() { close(c.stop) })
}

func (c *Consumer) Shutdown(ctx context.Context) error {
	c.Stop()

	select {
	case <-c.done:
		return nil
	case <-ctx.Done():
		return fmt.Errorf("stop kafka consumer: %w", ctx.Err())
	}
}

func (c *Consumer) logError(ctx context.Context, msg string, args ...any) {
	if c.log != nil {
		c.log.Error(ctx, msg, args...)
	}
}

func messageFromRecord(record *kgo.Record) Message {
	headers := make([]Header, 0, len(record.Headers))
	for _, header := range record.Headers {
		headers = append(headers, Header{Key: header.Key, Value: header.Value})
	}

	return Message{
		Topic:     record.Topic,
		Partition: record.Partition,
		Offset:    record.Offset,
		Key:       record.Key,
		Value:     record.Value,
		Headers:   headers,
	}
}
