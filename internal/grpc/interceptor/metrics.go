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

type ClientMetrics interface {
	ClientHandled(ctx context.Context, method string, code int64, duration time.Duration)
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

func UnaryClientMetrics(metrics ClientMetrics) grpc.UnaryClientInterceptor {
	return func(
		ctx context.Context,
		method string,
		req, reply any,
		cc *grpc.ClientConn,
		invoker grpc.UnaryInvoker,
		opts ...grpc.CallOption,
	) error {
		start := time.Now()
		err := invoker(ctx, method, req, reply, cc, opts...)
		recordClientCall(ctx, metrics, method, err, time.Since(start))

		return err
	}
}

func recordClientCall(ctx context.Context, metrics ClientMetrics, method string, err error, duration time.Duration) {
	if metrics == nil {
		return
	}

	metrics.ClientHandled(ctx, strings.TrimPrefix(method, "/"), int64(status.Code(err)), duration)
}
