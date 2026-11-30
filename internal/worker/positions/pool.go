package positions

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"
	"uuid"
)

const (
	requestResultSuccess = "success"
	requestResultError   = "error"
)

type Pool struct {
	scanner        *Scanner
	queue          *Queue
	requester      positionRequester
	metrics        workerMetrics
	log            eventLogger
	workers        int
	requestTimeout time.Duration

	scanCancel   context.CancelFunc
	scanDone     chan struct{}
	workerCtx    context.Context
	workerCancel context.CancelFunc
	workersWG    sync.WaitGroup
	workersDone  chan struct{}
}

func NewPool(
	scanner *Scanner,
	queue *Queue,
	requester positionRequester,
	metrics workerMetrics,
	log eventLogger,
	workers int,
	requestTimeout time.Duration,
) (*Pool, error) {
	if queue == nil {
		return nil, errors.New("position queue is required")
	}
	if workers <= 0 {
		return nil, fmt.Errorf("POSITION_WORKERS must be positive: %d", workers)
	}
	if requestTimeout <= 0 {
		return nil, fmt.Errorf("PUSH_REQUEST_TIMEOUT must be positive: %s", requestTimeout)
	}

	return &Pool{
		scanner:        scanner,
		queue:          queue,
		requester:      requester,
		metrics:        metrics,
		log:            log,
		workers:        workers,
		requestTimeout: requestTimeout,
	}, nil
}

// Запускает воркеров и сканер
// Воркеры стартуют первыми, чтобы очередь не заполнялась до начала обработки
// Вызывается ровно один раз до Shutdown.
func (p *Pool) Start() {
	p.workerCtx, p.workerCancel = context.WithCancel(context.Background())
	p.workersDone = make(chan struct{})
	for range p.workers {
		p.workersWG.Add(1)
		go p.worker()
	}
	go func() {
		p.workersWG.Wait()
		close(p.workersDone)
	}()

	if p.scanner != nil {
		ctx, cancel := context.WithCancel(context.Background())
		p.scanCancel = cancel
		p.scanDone = make(chan struct{})
		go func() {
			defer close(p.scanDone)
			p.scanner.Run(ctx)
		}()
	}
}

// Останавливает сканер, закрывает очередь и даёт воркерам доработать
// оставшиеся задачи в пределах контекста
// Вызывается после Start
func (p *Pool) Shutdown(ctx context.Context) error {
	if p.scanCancel != nil {
		p.scanCancel()
	}

	var shutdownErr error
	if p.scanDone != nil {
		select {
		case <-p.scanDone:
		case <-ctx.Done():
			shutdownErr = ctx.Err()
		}
	}

	p.queue.Close()

	select {
	case <-p.workersDone:
	case <-ctx.Done():
		p.workerCancel()
		<-p.workersDone
		if shutdownErr == nil {
			shutdownErr = ctx.Err()
		}
	}

	p.workerCancel()

	return shutdownErr
}

func (p *Pool) Cancel(tripID uuid.UUID) {
	p.queue.Cancel(tripID)
}

func (p *Pool) worker() {
	defer p.workersWG.Done()

	for {
		if p.workerCtx.Err() != nil {
			return
		}

		current, ok := p.queue.Take(p.workerCtx)
		if !ok {
			return
		}
		p.process(current)
	}
}

func (p *Pool) process(current Job) {
	if !p.queue.Claim(current) {
		p.metrics.PositionRequestCancelled(context.WithoutCancel(p.workerCtx))
		return
	}
	defer p.queue.Release(current)

	started := time.Now()
	p.metrics.WorkersActive(context.WithoutCancel(p.workerCtx), 1)
	defer p.metrics.WorkersActive(context.WithoutCancel(p.workerCtx), -1)

	ctx, cancel := context.WithTimeout(p.workerCtx, p.requestTimeout)
	defer cancel()

	err := p.requester.RequestPosition(ctx, current.Trip.DriverID, current.Trip.ID)
	result := requestResultSuccess
	if err != nil {
		result = requestResultError
		p.log.Error(ctx, "request position", "trip_id", current.Trip.ID, "error", err)
	}
	p.metrics.PositionRequest(context.WithoutCancel(ctx), result, time.Since(started))
}
