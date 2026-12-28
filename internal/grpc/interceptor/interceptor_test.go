package interceptor

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

const testFullMethod = "/test.Service/Method"

func TestUnaryRecover(t *testing.T) {
	var logBuf bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&logBuf, nil))

	_, err := UnaryRecover(logger)(
		context.Background(),
		nil,
		&grpc.UnaryServerInfo{FullMethod: testFullMethod},
		func(context.Context, any) (any, error) {
			panic("boom")
		},
	)

	if status.Code(err) != codes.Internal {
		t.Fatalf("code = %s, want Internal", status.Code(err))
	}
	if !strings.Contains(logBuf.String(), "panic recovered") {
		t.Errorf("log = %q, want panic recovered", logBuf.String())
	}
}

type fakeMetrics struct {
	method   string
	code     int64
	duration time.Duration
	called   bool
}

func (f *fakeMetrics) ServerHandled(_ context.Context, method string, code int64, duration time.Duration) {
	f.called = true
	f.method = method
	f.code = code
	f.duration = duration
}

func TestUnaryMetrics(t *testing.T) {
	metrics := &fakeMetrics{}
	_, err := UnaryMetrics(metrics)(
		context.Background(),
		nil,
		&grpc.UnaryServerInfo{FullMethod: testFullMethod},
		func(context.Context, any) (any, error) {
			return nil, status.Error(codes.NotFound, "missing")
		},
	)
	if err == nil {
		t.Fatal("error = nil, want NotFound")
	}
	if !metrics.called {
		t.Fatal("metric was not recorded")
	}
	if metrics.method != "test.Service/Method" {
		t.Errorf("method = %q, want test.Service/Method", metrics.method)
	}
	if metrics.code != int64(codes.NotFound) {
		t.Errorf("code = %d, want %d", metrics.code, codes.NotFound)
	}
	if metrics.duration <= 0 {
		t.Errorf("duration = %s, want positive", metrics.duration)
	}
}

type fakeClientMetrics struct {
	method   string
	code     int64
	duration time.Duration
	called   bool
}

func (f *fakeClientMetrics) ClientHandled(_ context.Context, method string, code int64, duration time.Duration) {
	f.called = true
	f.method = method
	f.code = code
	f.duration = duration
}

func TestUnaryClientMetrics(t *testing.T) {
	metrics := &fakeClientMetrics{}
	err := UnaryClientMetrics(metrics)(
		context.Background(),
		testFullMethod,
		nil,
		nil,
		nil,
		func(context.Context, string, any, any, *grpc.ClientConn, ...grpc.CallOption) error {
			return status.Error(codes.Unavailable, "down")
		},
	)
	if status.Code(err) != codes.Unavailable {
		t.Fatalf("code = %s, want Unavailable", status.Code(err))
	}
	if !metrics.called {
		t.Fatal("metric was not recorded")
	}
	if metrics.method != "test.Service/Method" {
		t.Errorf("method = %q, want test.Service/Method", metrics.method)
	}
	if metrics.code != int64(codes.Unavailable) {
		t.Errorf("code = %d, want %d", metrics.code, codes.Unavailable)
	}
	if metrics.duration <= 0 {
		t.Errorf("duration = %s, want positive", metrics.duration)
	}
}

func TestUnaryClientMetricsNil(t *testing.T) {
	err := UnaryClientMetrics(nil)(
		context.Background(),
		testFullMethod,
		nil,
		nil,
		nil,
		func(context.Context, string, any, any, *grpc.ClientConn, ...grpc.CallOption) error {
			return errors.New("boom")
		},
	)
	if status.Code(err) != codes.Unknown {
		t.Fatalf("code = %s, want Unknown", status.Code(err))
	}
}

func TestUnaryMetricsNil(t *testing.T) {
	_, err := UnaryMetrics(nil)(
		context.Background(),
		nil,
		&grpc.UnaryServerInfo{FullMethod: testFullMethod},
		func(context.Context, any) (any, error) {
			return nil, errors.New("boom")
		},
	)
	if status.Code(err) != codes.Unknown {
		t.Fatalf("code = %s, want Unknown", status.Code(err))
	}
}

// Составляет цепочку как grpc.ChainUnaryInterceptor: первый интерцептор — внешний
func chainUnary(
	interceptors []grpc.UnaryServerInterceptor,
	handler grpc.UnaryHandler,
) func(context.Context, any) (any, error) {
	h := handler
	for i := len(interceptors) - 1; i > 0; i-- {
		current, next := interceptors[i], h
		h = func(ctx context.Context, req any) (any, error) {
			return current(ctx, req, &grpc.UnaryServerInfo{FullMethod: testFullMethod}, next)
		}
	}

	first := interceptors[0]
	return func(ctx context.Context, req any) (any, error) {
		return first(ctx, req, &grpc.UnaryServerInfo{FullMethod: testFullMethod}, h)
	}
}

type fakeServerStream struct {
	grpc.ServerStream
	ctx context.Context
}

func (s *fakeServerStream) Context() context.Context { return s.ctx }

// Составляет цепочку как grpc.ChainStreamInterceptor: первый интерцептор — внешний
func chainStream(
	interceptors []grpc.StreamServerInterceptor,
	handler grpc.StreamHandler,
) grpc.StreamHandler {
	h := handler
	for i := len(interceptors) - 1; i > 0; i-- {
		current, next := interceptors[i], h
		h = func(srv any, stream grpc.ServerStream) error {
			return current(srv, stream, &grpc.StreamServerInfo{FullMethod: testFullMethod}, next)
		}
	}

	first := interceptors[0]
	return func(srv any, stream grpc.ServerStream) error {
		return first(srv, stream, &grpc.StreamServerInfo{FullMethod: testFullMethod}, h)
	}
}

// Порядок цепочки как в server.go: logging → metrics → recover.
// Паника должна быть поймана recover'ом и дойти до metrics и logging
// с кодом Internal, а не пропасть вместе с записью результата
func TestUnaryChainPanicRecordedByLoggingAndMetrics(t *testing.T) {
	var logBuf bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&logBuf, nil))
	metrics := &fakeMetrics{}

	handle := chainUnary([]grpc.UnaryServerInterceptor{
		UnaryLogging(logger),
		UnaryMetrics(metrics),
		UnaryRecover(logger),
	}, func(context.Context, any) (any, error) {
		panic("boom")
	})

	_, err := handle(context.Background(), nil)

	if status.Code(err) != codes.Internal {
		t.Fatalf("code = %s, want Internal", status.Code(err))
	}
	if !metrics.called {
		t.Fatal("metric was not recorded on panic")
	}
	if metrics.code != int64(codes.Internal) {
		t.Errorf("metric code = %d, want %d", metrics.code, codes.Internal)
	}

	logged := logBuf.String()
	if !strings.Contains(logged, "grpc request handled") {
		t.Errorf("log = %q, want grpc request handled", logged)
	}
	if !strings.Contains(logged, "code=Internal") {
		t.Errorf("log = %q, want code=Internal", logged)
	}
}

func TestStreamChainPanicRecordedByLoggingAndMetrics(t *testing.T) {
	var logBuf bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&logBuf, nil))
	metrics := &fakeMetrics{}

	handle := chainStream([]grpc.StreamServerInterceptor{
		StreamLogging(logger),
		StreamMetrics(metrics),
		StreamRecover(logger),
	}, func(any, grpc.ServerStream) error {
		panic("boom")
	})

	err := handle(nil, &fakeServerStream{ctx: context.Background()})

	if status.Code(err) != codes.Internal {
		t.Fatalf("code = %s, want Internal", status.Code(err))
	}
	if !metrics.called {
		t.Fatal("metric was not recorded on panic")
	}
	if metrics.code != int64(codes.Internal) {
		t.Errorf("metric code = %d, want %d", metrics.code, codes.Internal)
	}

	logged := logBuf.String()
	if !strings.Contains(logged, "grpc request handled") {
		t.Errorf("log = %q, want grpc request handled", logged)
	}
	if !strings.Contains(logged, "code=Internal") {
		t.Errorf("log = %q, want code=Internal", logged)
	}
}
