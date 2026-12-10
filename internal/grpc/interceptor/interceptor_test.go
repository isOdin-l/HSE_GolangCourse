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
