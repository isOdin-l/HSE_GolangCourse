package interceptor

import (
	"context"
	"strings"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/status"
)

type ServerMetrics interface {
	ServerHandled(ctx context.Context, method string, code int64, duration time.Duration)
}

func UnaryMetrics(metrics ServerMetrics) grpc.UnaryServerInterceptor {
	return func(ctx context.Context, req any, info *grpc.UnaryServerInfo, handler grpc.UnaryHandler) (any, error) {
		start := time.Now()
		resp, err := handler(ctx, req)
		recordServerCall(ctx, metrics, info.FullMethod, err, time.Since(start))

		return resp, err
	}
}

func StreamMetrics(metrics ServerMetrics) grpc.StreamServerInterceptor {
	return func(srv any, stream grpc.ServerStream, info *grpc.StreamServerInfo, handler grpc.StreamHandler) error {
		start := time.Now()
		err := handler(srv, stream)
		recordServerCall(stream.Context(), metrics, info.FullMethod, err, time.Since(start))

		return err
	}
}

func recordServerCall(ctx context.Context, metrics ServerMetrics, method string, err error, duration time.Duration) {
	if metrics == nil {
		return
	}

	metrics.ServerHandled(ctx, strings.TrimPrefix(method, "/"), int64(status.Code(err)), duration)
}
