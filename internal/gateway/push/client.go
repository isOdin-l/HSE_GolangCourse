package push

import (
	"context"
	"fmt"
	"time"
	"uuid"

	"go.opentelemetry.io/contrib/instrumentation/google.golang.org/grpc/otelgrpc"
	"go.opentelemetry.io/otel/metric/noop"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/trace"
	grpcpkg "google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"

	pushv1 "github.com/isOdin-l/HSE_GolangCourse.git/internal/generated/push/v1"
	"github.com/isOdin-l/HSE_GolangCourse.git/internal/grpc/interceptor"
)

type Client struct {
	conn           *grpcpkg.ClientConn
	client         pushv1.PushServiceClient
	requestTimeout time.Duration
}

func New(
	addr string,
	tp trace.TracerProvider,
	metrics interceptor.ClientMetrics,
	requestTimeout time.Duration,
	opts ...grpcpkg.DialOption,
) (*Client, error) {
	if requestTimeout <= 0 {
		return nil, fmt.Errorf("PUSH_REQUEST_TIMEOUT must be positive: %s", requestTimeout)
	}

	dialOpts := make([]grpcpkg.DialOption, 0, 3+len(opts))
	dialOpts = append(dialOpts,
		grpcpkg.WithTransportCredentials(insecure.NewCredentials()),
		grpcpkg.WithStatsHandler(otelgrpc.NewClientHandler(
			otelgrpc.WithTracerProvider(tp),
			otelgrpc.WithMeterProvider(noop.NewMeterProvider()),
			otelgrpc.WithPropagators(propagation.TraceContext{}),
		)),
		grpcpkg.WithChainUnaryInterceptor(interceptor.UnaryClientMetrics(metrics)),
	)
	dialOpts = append(dialOpts, opts...)

	conn, err := grpcpkg.NewClient(addr, dialOpts...)
	if err != nil {
		return nil, fmt.Errorf("create push grpc client: %w", err)
	}

	return &Client{
		conn:           conn,
		client:         pushv1.NewPushServiceClient(conn),
		requestTimeout: requestTimeout,
	}, nil
}

func (c *Client) RequestPosition(ctx context.Context, recipientID, tripID uuid.UUID) error {
	requestCtx, cancel := context.WithTimeout(ctx, c.requestTimeout)
	defer cancel()

	_, err := c.client.SendPush(requestCtx, &pushv1.SendPushRequest{
		RequestId:   uuid.NewV7().String(),
		RecipientId: recipientID.String(),
		Kind:        pushv1.PushKind_PUSH_KIND_REQUEST_POSITION,
		Data: map[string]string{
			"trip_id": tripID.String(),
		},
	})
	if err != nil {
		return fmt.Errorf("send push: %w", err)
	}

	return nil
}

func (c *Client) Close() {
	if c.conn == nil {
		return
	}

	_ = c.conn.Close()
}
