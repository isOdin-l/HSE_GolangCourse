package positions

import (
	"context"
	"fmt"
	"sync"
	"uuid"

	"go.opentelemetry.io/otel/trace"

	"github.com/isOdin-l/HSE_GolangCourse.git/internal/domain/trip"
)

type EnqueueResult string

const (
	EnqueueQueued    EnqueueResult = "queued"
	EnqueueDuplicate EnqueueResult = "duplicate"
	EnqueueDropped   EnqueueResult = "dropped"
)

type Job struct {
	Trip     trip.StaleTrip
	Token    uint64
	ScanSpan trace.SpanContext
}

type Queue struct {
	mu        sync.Mutex
	jobs      chan Job
	pending   map[uuid.UUID]uint64
	nextToken uint64
	closed    bool
}

func NewQueue(size int) (*Queue, error) {
	if size <= 0 {
		return nil, fmt.Errorf("queue size must be positive: %d", size)
	}

	return &Queue{
		jobs:    make(chan Job, size),
		pending: make(map[uuid.UUID]uint64),
	}, nil
}

// Enqueue не блокируется, если очередь заполнена, задача отбрасывается
func (q *Queue) Enqueue(stale trip.StaleTrip) EnqueueResult {
	return q.EnqueueWithSpan(stale, trace.SpanContext{})
}

func (q *Queue) EnqueueWithSpan(stale trip.StaleTrip, scanSpan trace.SpanContext) EnqueueResult {
	q.mu.Lock()
	defer q.mu.Unlock()

	if q.closed {
		return EnqueueDropped
	}
	if _, ok := q.pending[stale.ID]; ok {
		return EnqueueDuplicate
	}

	q.nextToken++
	current := Job{Trip: stale, Token: q.nextToken, ScanSpan: scanSpan}

	select {
	case q.jobs <- current:
		q.pending[stale.ID] = current.Token
		return EnqueueQueued
	default:
		return EnqueueDropped
	}
}

// Ждёт следующую задачу
// false - очередь закрыта или контекст отменён
func (q *Queue) Take(ctx context.Context) (Job, bool) {
	select {
	case current, ok := <-q.jobs:
		return current, ok
	case <-ctx.Done():
		return Job{}, false
	}
}

// Проверяет, что задача всё ещё актуальна:
// её не отменили и не заменили новой задачей по той же поездке
func (q *Queue) Claim(current Job) bool {
	q.mu.Lock()
	defer q.mu.Unlock()

	token, ok := q.pending[current.Trip.ID]

	return ok && token == current.Token
}

// Снимает дедупликацию после обработки задачи.
func (q *Queue) Release(current Job) {
	q.mu.Lock()
	defer q.mu.Unlock()

	if token, ok := q.pending[current.Trip.ID]; ok && token == current.Token {
		delete(q.pending, current.Trip.ID)
	}
}

// Убирает поездку из очереди
// Задача, уже лежащая в канале, будет проигнорирована воркером,
// потому что её токен больше не совпадёт с pending.
func (q *Queue) Cancel(id uuid.UUID) {
	q.mu.Lock()
	defer q.mu.Unlock()

	delete(q.pending, id)
}

// Закрывает канал очереди
// После новые задачи не принимаются.
func (q *Queue) Close() {
	q.mu.Lock()
	defer q.mu.Unlock()

	if q.closed {
		return
	}
	q.closed = true
	close(q.jobs)
}

// Возвращает число задач, ожидающих обработки
func (q *Queue) Size() int {
	return len(q.jobs)
}
