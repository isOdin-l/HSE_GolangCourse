package positions

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"uuid"

	"github.com/isOdin-l/HSE_GolangCourse.git/internal/domain/trip"
)

type fakeWorkerMetrics struct {
	active    atomic.Int64
	maxActive atomic.Int64
	requests  chan string
}

func newFakeWorkerMetrics(buffer int) *fakeWorkerMetrics {
	return &fakeWorkerMetrics{requests: make(chan string, buffer)}
}

func (m *fakeWorkerMetrics) WorkersActive(_ context.Context, delta int64) {
	active := m.active.Add(delta)
	for {
		maxActive := m.maxActive.Load()
		if active <= maxActive || m.maxActive.CompareAndSwap(maxActive, active) {
			return
		}
	}
}

func (m *fakeWorkerMetrics) PositionRequest(_ context.Context, result string, _ time.Duration) {
	m.requests <- result
}

func (m *fakeWorkerMetrics) PositionRequestCancelled(_ context.Context) {
	m.requests <- "cancelled"
}

type fakeRequester struct {
	mu        sync.Mutex
	calls     []uuid.UUID
	started   chan uuid.UUID
	release   chan struct{}
	blockTrip uuid.UUID
	blockAll  bool
	errByTrip map[uuid.UUID]error
}

func (r *fakeRequester) RequestPosition(ctx context.Context, _, tripID uuid.UUID) error {
	r.mu.Lock()
	r.calls = append(r.calls, tripID)
	block := r.blockTrip == tripID || r.blockAll
	err := r.errByTrip[tripID]
	r.mu.Unlock()

	if r.started != nil {
		r.started <- tripID
	}
	if block && r.release != nil {
		select {
		case <-r.release:
		case <-ctx.Done():
			return ctx.Err()
		}
	}

	return err
}

func (r *fakeRequester) callCount() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.calls)
}

func newTestPool(t *testing.T, requester positionRequester, metrics workerMetrics, queue *Queue, workers int) *Pool {
	t.Helper()

	pool, err := NewPool(nil, queue, requester, metrics, newFakeLogger(), workers, time.Second)
	if err != nil {
		t.Fatalf("NewPool: %v", err)
	}
	pool.Start()
	t.Cleanup(func() {
		if err := pool.Shutdown(context.Background()); err != nil {
			t.Errorf("Shutdown: %v", err)
		}
	})

	return pool
}

func TestPoolProcessesWithFixedWorkers(t *testing.T) {
	queue, err := NewQueue(10)
	if err != nil {
		t.Fatalf("NewQueue: %v", err)
	}

	metrics := newFakeWorkerMetrics(10)
	requester := &fakeRequester{
		started:  make(chan uuid.UUID, 3),
		release:  make(chan struct{}),
		blockAll: true,
	}
	stale := []trip.StaleTrip{staleTrip(), staleTrip(), staleTrip(), staleTrip()}
	for _, item := range stale {
		if got := queue.Enqueue(item); got != EnqueueQueued {
			t.Fatalf("Enqueue = %q, want %q", got, EnqueueQueued)
		}
	}

	newTestPool(t, requester, metrics, queue, 3)

	for range 3 {
		<-requester.started
	}
	if got := metrics.maxActive.Load(); got != 3 {
		t.Fatalf("max active workers = %d, want 3", got)
	}

	close(requester.release)
	for range stale {
		if got := <-metrics.requests; got != requestResultSuccess {
			t.Fatalf("request result = %q, want success", got)
		}
	}
}

func TestPoolContinuesAfterRequestError(t *testing.T) {
	queue, err := NewQueue(10)
	if err != nil {
		t.Fatalf("NewQueue: %v", err)
	}

	first := staleTrip()
	second := staleTrip()
	metrics := newFakeWorkerMetrics(2)
	requester := &fakeRequester{
		errByTrip: map[uuid.UUID]error{first.ID: errors.New("push failed")},
	}

	if got := queue.Enqueue(first); got != EnqueueQueued {
		t.Fatalf("Enqueue first = %q, want %q", got, EnqueueQueued)
	}
	if got := queue.Enqueue(second); got != EnqueueQueued {
		t.Fatalf("Enqueue second = %q, want %q", got, EnqueueQueued)
	}

	newTestPool(t, requester, metrics, queue, 1)

	if got := <-metrics.requests; got != "error" {
		t.Fatalf("first result = %q, want error", got)
	}
	if got := <-metrics.requests; got != requestResultSuccess {
		t.Fatalf("second result = %q, want success", got)
	}
}

func TestPoolCancellationSkipsRequest(t *testing.T) {
	queue, err := NewQueue(10)
	if err != nil {
		t.Fatalf("NewQueue: %v", err)
	}

	first := staleTrip()
	second := staleTrip()
	metrics := newFakeWorkerMetrics(2)
	requester := &fakeRequester{
		started:   make(chan uuid.UUID, 2),
		release:   make(chan struct{}),
		blockTrip: first.ID,
	}

	if got := queue.Enqueue(first); got != EnqueueQueued {
		t.Fatalf("Enqueue first = %q, want %q", got, EnqueueQueued)
	}

	pool := newTestPool(t, requester, metrics, queue, 1)

	if got := <-requester.started; got != first.ID {
		t.Fatalf("started trip = %s, want %s", got, first.ID)
	}

	if got := queue.Enqueue(second); got != EnqueueQueued {
		t.Fatalf("Enqueue second = %q, want %q", got, EnqueueQueued)
	}
	pool.Cancel(second.ID)

	requester.release <- struct{}{}

	if got := <-metrics.requests; got != requestResultSuccess {
		t.Fatalf("first result = %q, want success", got)
	}
	if got := <-metrics.requests; got != "cancelled" {
		t.Fatalf("second result = %q, want cancelled", got)
	}

	if err := pool.Shutdown(context.Background()); err != nil {
		t.Fatalf("Shutdown: %v", err)
	}
	if got := requester.callCount(); got != 1 {
		t.Fatalf("request count = %d, want 1", got)
	}
}

func TestPoolShutdownDrainsQueue(t *testing.T) {
	queue, err := NewQueue(10)
	if err != nil {
		t.Fatalf("NewQueue: %v", err)
	}

	stale := []trip.StaleTrip{staleTrip(), staleTrip(), staleTrip()}
	for _, item := range stale {
		if got := queue.Enqueue(item); got != EnqueueQueued {
			t.Fatalf("Enqueue = %q, want %q", got, EnqueueQueued)
		}
	}

	metrics := newFakeWorkerMetrics(10)
	requester := &fakeRequester{}
	pool, err := NewPool(nil, queue, requester, metrics, newFakeLogger(), 2, time.Second)
	if err != nil {
		t.Fatalf("NewPool: %v", err)
	}
	pool.Start()

	for range stale {
		if got := <-metrics.requests; got != requestResultSuccess {
			t.Fatalf("request result = %q, want success", got)
		}
	}

	if err := pool.Shutdown(context.Background()); err != nil {
		t.Fatalf("Shutdown: %v", err)
	}
	if got := requester.callCount(); got != len(stale) {
		t.Fatalf("request count = %d, want %d", got, len(stale))
	}
}
