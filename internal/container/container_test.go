package container

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"
)

// Остановки должны стартовать одновременно: каждая ждёт сигнала старта другой.
// При последовательном запуске первая не дождалась бы второй и вернула бы ошибку
func TestShutdownParallelRunsConcurrently(t *testing.T) {
	const waitLimit = 2 * time.Second

	started1 := make(chan struct{})
	started2 := make(chan struct{})
	release := make(chan struct{})

	first := func(context.Context) error {
		close(started1)
		select {
		case <-started2:
		case <-time.After(waitLimit):
			return errors.New("second shutdown did not start concurrently")
		}
		<-release
		return nil
	}
	second := func(context.Context) error {
		close(started2)
		select {
		case <-started1:
		case <-time.After(waitLimit):
			return errors.New("first shutdown did not start concurrently")
		}
		<-release
		return nil
	}

	done := make(chan error, 1)
	go func() {
		done <- shutdownParallel(context.Background(), first, second)
	}()

	select {
	case <-started1:
	case <-time.After(waitLimit):
		t.Fatal("first shutdown did not start")
	}
	select {
	case <-started2:
	case <-time.After(waitLimit):
		t.Fatal("second shutdown did not start")
	}

	close(release)

	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("shutdownParallel: %v", err)
		}
	case <-time.After(waitLimit):
		t.Fatal("shutdownParallel did not return")
	}
}

func TestShutdownParallelJoinsErrors(t *testing.T) {
	errHTTP := errors.New("http shutdown failed")
	errGRPC := errors.New("grpc shutdown failed")

	err := shutdownParallel(context.Background(),
		func(context.Context) error { return errHTTP },
		func(context.Context) error { return errGRPC },
	)

	if !errors.Is(err, errHTTP) || !errors.Is(err, errGRPC) {
		t.Fatalf("err = %v, want both errors joined", err)
	}
}

func TestShutdownParallelAllOK(t *testing.T) {
	var called atomic.Int32

	err := shutdownParallel(context.Background(),
		func(context.Context) error { called.Add(1); return nil },
		func(context.Context) error { called.Add(1); return nil },
	)
	if err != nil {
		t.Fatalf("err = %v, want nil", err)
	}
	if got := called.Load(); got != 2 {
		t.Fatalf("called = %d, want 2", got)
	}
}

// Обе остановки получают один и тот же контекст
func TestShutdownParallelSharesContext(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Hour)
	defer cancel()

	want, _ := ctx.Deadline()
	var got1, got2 time.Time

	err := shutdownParallel(ctx,
		func(c context.Context) error { got1, _ = c.Deadline(); return nil },
		func(c context.Context) error { got2, _ = c.Deadline(); return nil },
	)
	if err != nil {
		t.Fatalf("shutdownParallel: %v", err)
	}

	if got1 != want || got2 != want {
		t.Fatalf("deadlines = %s, %s, want shared %s", got1, got2, want)
	}
}
