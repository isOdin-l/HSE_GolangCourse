package broker

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/twmb/franz-go/pkg/kgo"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/trace/noop"
)

func newTestConsumer(handler Handler) *Consumer {
	return &Consumer{
		handler:    handler,
		commit:     func(context.Context, *kgo.Record) error { return nil },
		tracer:     noop.NewTracerProvider().Tracer("test"),
		propagator: propagation.TraceContext{},
		workers:    make(map[topicPartition]*partitionWorker),
		failures:   make(map[topicPartition]*kgo.Record),
		stop:       make(chan struct{}),
		done:       make(chan struct{}),
	}
}

func testRecords(partition int32, offsets ...int64) []*kgo.Record {
	records := make([]*kgo.Record, 0, len(offsets))
	for _, offset := range offsets {
		records = append(records, &kgo.Record{
			Topic:     testCommandsTopic,
			Partition: partition,
			Offset:    offset,
			Key:       []byte("driver-1"),
			Value:     []byte(`{}`),
		})
	}

	return records
}

const waitTimeout = 2 * time.Second

func waitFor(t *testing.T, cond func() bool) {
	t.Helper()

	deadline := time.Now().Add(waitTimeout)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(2 * time.Millisecond)
	}
	t.Fatal("condition was not met in time")
}

// handled хранит порядок обработанных оффсетов по партициям
type handled struct {
	mu      sync.Mutex
	offsets map[int32][]int64
}

func newHandled() *handled {
	return &handled{offsets: make(map[int32][]int64)}
}

func (h *handled) record(m Message) {
	h.mu.Lock()
	defer h.mu.Unlock()

	h.offsets[m.Partition] = append(h.offsets[m.Partition], m.Offset)
}

func (h *handled) got(partition int32) []int64 {
	h.mu.Lock()
	defer h.mu.Unlock()

	return append([]int64(nil), h.offsets[partition]...)
}

// Замечание ревьюера: пока медленная партиция занята, быстрая должна
// обрабатывать следующие записи, а не ждать её
func TestDispatchProcessesFastPartitionWhileSlowOneBusy(t *testing.T) {
	release := make(chan struct{})
	var commits atomic.Int64

	handler := func(_ context.Context, m Message) error {
		if m.Partition == 0 {
			<-release // нулевая партиция занята до освобождения
		}

		return nil
	}
	c := newTestConsumer(handler)
	c.commit = func(context.Context, *kgo.Record) error {
		commits.Add(1)

		return nil
	}

	var wg sync.WaitGroup
	c.dispatch(context.Background(), &wg, kgo.Fetches{{
		Topics: []kgo.FetchTopic{{
			Topic: testCommandsTopic,
			Partitions: []kgo.FetchPartition{
				{Partition: 0, Records: testRecords(0, 0)},
				{Partition: 1, Records: testRecords(1, 10, 11, 12)},
			},
		}},
	}})

	// Быстрая партиция обработала и закоммитила все свои записи,
	// пока нулевая всё ещё висит в хендлере
	waitFor(t, func() bool { return commits.Load() == 3 })
	select {
	case <-release:
		t.Fatal("slow partition was released too early")
	default:
	}

	close(release)
	waitFor(t, func() bool { return commits.Load() == 4 })
}

func TestDispatchKeepsPartitionOrder(t *testing.T) {
	captured := newHandled()
	handler := func(_ context.Context, m Message) error {
		captured.record(m)

		return nil
	}
	c := newTestConsumer(handler)

	// Записи приходят не по порядку — dispatch сортирует по оффсету
	var wg sync.WaitGroup
	c.dispatch(context.Background(), &wg, kgo.Fetches{{
		Topics: []kgo.FetchTopic{{
			Topic: testCommandsTopic,
			Partitions: []kgo.FetchPartition{
				{Partition: 2, Records: testRecords(2, 13, 11, 12)},
			},
		}},
	}})

	waitFor(t, func() bool { return len(captured.got(2)) == 3 })
	if got := captured.got(2); got[0] != 11 || got[1] != 12 || got[2] != 13 {
		t.Errorf("handled offsets = %v, want [11 12 13]", got)
	}
}

// Сбой хендлера отравляет партицию: хвост очереди отбрасывается,
// упавшая запись попадает в rewind и перечитается после паузы
func TestDispatchRewindsFailedRecordAndDropsTail(t *testing.T) {
	captured := newHandled()
	handler := func(_ context.Context, m Message) error {
		captured.record(m)

		if m.Offset == 5 {
			return errors.New("processing failed")
		}

		return nil
	}
	var committed []int64
	var mu sync.Mutex
	c := newTestConsumer(handler)
	c.commit = func(_ context.Context, record *kgo.Record) error {
		mu.Lock()
		defer mu.Unlock()
		committed = append(committed, record.Offset)

		return nil
	}

	var wg sync.WaitGroup
	c.dispatch(context.Background(), &wg, kgo.Fetches{{
		Topics: []kgo.FetchTopic{{
			Topic: testCommandsTopic,
			Partitions: []kgo.FetchPartition{
				{Partition: 0, Records: testRecords(0, 4, 5, 6, 7)},
			},
		}},
	}})

	waitFor(t, func() bool {
		got := captured.got(0)
		return len(got) >= 2 && got[0] == 4 && got[1] == 5
	})

	// Хвост отбрасывается без обработки и без коммита
	time.Sleep(50 * time.Millisecond)
	if got := captured.got(0); len(got) != 2 {
		t.Errorf("handled = %v, want only [4 5]", got)
	}
	mu.Lock()
	if len(committed) != 1 || committed[0] != 4 {
		t.Errorf("committed = %v, want [4]", committed)
	}
	mu.Unlock()

	offsets := c.takeFailures()
	want := map[string]map[int32]kgo.EpochOffset{
		testCommandsTopic: {0: {Epoch: 0, Offset: 5}},
	}
	if len(offsets) != 1 || offsets[testCommandsTopic][0].Offset != 5 {
		t.Errorf("rewind offsets = %v, want %v", offsets, want)
	}
}

// Сбой коммита обрабатывается так же, как сбой хендлера
func TestDispatchRewindsOnCommitFailure(t *testing.T) {
	captured := newHandled()
	handler := func(_ context.Context, m Message) error {
		captured.record(m)

		return nil
	}
	c := newTestConsumer(handler)
	c.commit = func(_ context.Context, record *kgo.Record) error {
		if record.Offset == 6 {
			return errors.New("commit failed")
		}

		return nil
	}

	var wg sync.WaitGroup
	c.dispatch(context.Background(), &wg, kgo.Fetches{{
		Topics: []kgo.FetchTopic{{
			Topic: testCommandsTopic,
			Partitions: []kgo.FetchPartition{
				{Partition: 3, Records: testRecords(3, 5, 6, 7)},
			},
		}},
	}})

	waitFor(t, func() bool {
		got := captured.got(3)
		return len(got) >= 2 && got[0] == 5 && got[1] == 6
	})

	time.Sleep(50 * time.Millisecond)
	if got := captured.got(3); len(got) != 2 {
		t.Errorf("handled = %v, want only [5 6]", got)
	}
	if offsets := c.takeFailures(); offsets[testCommandsTopic][3].Offset != 6 {
		t.Errorf("rewind offsets = %v, want offset 6", offsets)
	}
}

// Revoke-хук не должен завершиться, пока партиция занята обработкой
func TestAwaitIdleWaitsForBusyPartition(t *testing.T) {
	release := make(chan struct{})
	handler := func(_ context.Context, m Message) error {
		<-release

		return nil
	}
	c := newTestConsumer(handler)

	var wg sync.WaitGroup
	c.dispatch(context.Background(), &wg, kgo.Fetches{{
		Topics: []kgo.FetchTopic{{
			Topic: testCommandsTopic,
			Partitions: []kgo.FetchPartition{
				{Partition: 0, Records: testRecords(0, 0)},
			},
		}},
	}})

	revoked := map[string][]int32{testCommandsTopic: {0}}
	done := make(chan struct{})
	go func() {
		c.awaitIdle(revoked)
		close(done)
	}()

	select {
	case <-done:
		t.Fatal("awaitIdle returned while the partition was busy")
	case <-time.After(50 * time.Millisecond):
	}

	close(release)
	select {
	case <-done:
	case <-time.After(waitTimeout):
		t.Fatal("awaitIdle did not return after the partition went idle")
	}
}
