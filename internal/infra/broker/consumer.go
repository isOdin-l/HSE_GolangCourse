package broker

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"sync/atomic"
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

	partitionQueueSize = maxPollRecords

	fetchMaxWait     = time.Second
	brokerErrorDelay = time.Second
	lagReadTimeout   = 5 * time.Second
	lagReportPeriod  = 10 * time.Second
	idleWait         = 10 * time.Millisecond
	pollWait         = 200 * time.Millisecond
)

type Handler func(ctx context.Context, message Message) error

type ConsumerMetrics interface {
	ConsumerLag(ctx context.Context, lag int64)
}

type ConsumerLogger interface {
	Info(ctx context.Context, msg string, args ...any)
	Error(ctx context.Context, msg string, args ...any)
}

type topicPartition struct {
	topic     string
	partition int32
}

type partitionWorker struct {
	queue chan *kgo.Record
	busy  atomic.Bool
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

	workers   map[topicPartition]*partitionWorker
	workersMu sync.Mutex

	failures   map[topicPartition]*kgo.Record
	failuresMu sync.Mutex

	commit func(ctx context.Context, record *kgo.Record) error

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

	tracer := noop.NewTracerProvider().Tracer(instrumentationName)
	if tp != nil {
		tracer = tp.Tracer(instrumentationName)
	}

	consumer := &Consumer{
		handler:       handler,
		metrics:       metrics,
		log:           log,
		group:         group,
		commitTimeout: commitTimeout,
		tracer:        tracer,
		propagator:    propagation.TraceContext{},
		workers:       make(map[topicPartition]*partitionWorker),
		failures:      make(map[topicPartition]*kgo.Record),
		stop:          make(chan struct{}),
		done:          make(chan struct{}),
	}

	client, err := kgo.NewClient(
		kgo.SeedBrokers(brokers...),
		kgo.ConsumerGroup(group),
		kgo.ConsumeTopics(topic),
		kgo.DisableAutoCommit(),
		kgo.BlockRebalanceOnPoll(),
		kgo.FetchMaxWait(fetchMaxWait),
		kgo.OnPartitionsRevoked(consumer.onPartitionsRevoked),
		kgo.OnPartitionsLost(consumer.onPartitionsLost),
	)
	if err != nil {
		return nil, fmt.Errorf("create kafka consumer: %w", err)
	}

	consumer.client = client
	consumer.admin = kadm.NewClient(client)
	consumer.commit = consumer.commitRecords

	return consumer, nil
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

	var workers sync.WaitGroup
	for pollCtx.Err() == nil {
		iterCtx, cancelIter := context.WithTimeout(pollCtx, pollWait)
		fetches := c.client.PollRecords(iterCtx, maxPollRecords)
		cancelIter()
		if pollCtx.Err() != nil || fetches.IsClientClosed() {
			break
		}

		// Истечение нашего таймаута простоя — не ошибка: клиент вернёт
		// её как фетч-ошибку с пустым топиком, которую не логируем
		// и не считаем поводом для паузы
		timedOut := errors.Is(iterCtx.Err(), context.DeadlineExceeded)

		fetchErrors := fetches.Errors()
		if !timedOut {
			for _, fetchErr := range fetchErrors {
				c.logError(ctx, "poll trip commands",
					"topic", fetchErr.Topic, "partition", fetchErr.Partition, "error", fetchErr.Err)
			}
		}

		c.dispatch(ctx, &workers, fetches)

		offsets := c.takeFailures()
		if len(offsets) > 0 {
			c.client.SetOffsets(offsets)
		}

		c.client.AllowRebalance()

		if len(offsets) > 0 || (!timedOut && len(fetchErrors) > 0 && fetches.NumRecords() == 0) {
			timer := time.NewTimer(brokerErrorDelay)
			select {
			case <-pollCtx.Done():
			case <-timer.C:
			}
			timer.Stop()
		}
	}

	c.workersMu.Lock()
	for _, worker := range c.workers {
		close(worker.queue)
	}
	c.workersMu.Unlock()
	workers.Wait()
}

func (c *Consumer) dispatch(ctx context.Context, wg *sync.WaitGroup, fetches kgo.Fetches) {
	fetches.EachTopic(func(ft kgo.FetchTopic) {
		ft.EachPartition(func(fp kgo.FetchPartition) {
			records := fp.Records
			if len(records) == 0 {
				return
			}

			slices.SortFunc(records, func(a, b *kgo.Record) int {
				return cmp.Compare(a.Offset, b.Offset)
			})

			worker := c.workerFor(ctx, wg, topicPartition{topic: ft.Topic, partition: fp.Partition})
			for _, record := range records {
				worker.queue <- record
			}
		})
	})
}

func (c *Consumer) workerFor(ctx context.Context, wg *sync.WaitGroup, tp topicPartition) *partitionWorker {
	c.workersMu.Lock()
	defer c.workersMu.Unlock()

	if worker, ok := c.workers[tp]; ok {
		return worker
	}

	worker := &partitionWorker{queue: make(chan *kgo.Record, partitionQueueSize)}
	c.workers[tp] = worker
	wg.Go(func() {
		c.runPartitionWorker(ctx, worker)
	})

	return worker
}

func (c *Consumer) runPartitionWorker(ctx context.Context, worker *partitionWorker) {
	poisoned := false
	for record := range worker.queue {
		if !poisoned && ctx.Err() == nil {
			worker.busy.Store(true)
			err := c.processRecord(ctx, record)
			worker.busy.Store(false)
			if err != nil {
				poisoned = true
				c.setFailure(record)
			}
		}
		if poisoned && len(worker.queue) == 0 {
			poisoned = false
		}
	}
}

func (c *Consumer) processRecord(ctx context.Context, record *kgo.Record) error {
	message := messageFromRecord(record)
	processCtx, span := c.startRecordSpan(ctx, record)

	err := c.handler(processCtx, message)
	if err != nil {
		span.RecordError(err)
		span.SetStatus(codes.Error, err.Error())
	}
	span.End()
	if err != nil {
		return err
	}

	if err := c.commit(ctx, record); err != nil {
		c.logError(ctx, "commit trip command offset",
			"topic", message.Topic,
			"partition", message.Partition,
			"offset", message.Offset,
			"error", err,
		)

		return err
	}

	return nil
}

func (c *Consumer) commitRecords(ctx context.Context, record *kgo.Record) error {
	commitCtx, cancel := context.WithTimeout(ctx, c.commitTimeout)
	defer cancel()

	return c.client.CommitRecords(commitCtx, record)
}

func (c *Consumer) onPartitionsRevoked(_ context.Context, _ *kgo.Client, revoked map[string][]int32) {
	c.awaitIdle(revoked)
}

func (c *Consumer) onPartitionsLost(_ context.Context, _ *kgo.Client, lost map[string][]int32) {
	c.awaitIdle(lost)
}

func (c *Consumer) awaitIdle(revoked map[string][]int32) {
	for {
		var busy bool
		c.workersMu.Lock()
		for topic, partitions := range revoked {
			for _, partition := range partitions {
				worker := c.workers[topicPartition{topic: topic, partition: partition}]
				if worker != nil && (len(worker.queue) > 0 || worker.busy.Load()) {
					busy = true
				}
			}
		}
		c.workersMu.Unlock()
		if !busy {
			return
		}

		select {
		case <-c.stop:
			return
		case <-time.After(idleWait):
		}
	}
}

func (c *Consumer) setFailure(record *kgo.Record) {
	c.failuresMu.Lock()
	defer c.failuresMu.Unlock()

	c.failures[topicPartition{topic: record.Topic, partition: record.Partition}] = record
}

func (c *Consumer) takeFailures() map[string]map[int32]kgo.EpochOffset {
	c.failuresMu.Lock()
	defer c.failuresMu.Unlock()
	if len(c.failures) == 0 {
		return nil
	}

	offsets := make(map[string]map[int32]kgo.EpochOffset, len(c.failures))
	for tp, record := range c.failures {
		if offsets[tp.topic] == nil {
			offsets[tp.topic] = make(map[int32]kgo.EpochOffset)
		}
		offsets[tp.topic][tp.partition] = kgo.EpochOffset{
			Epoch:  record.LeaderEpoch,
			Offset: record.Offset,
		}
	}
	clear(c.failures)

	return offsets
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
