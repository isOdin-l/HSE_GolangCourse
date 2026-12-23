package push

import (
	"context"
	"errors"
	"net"
	"testing"
	"time"
	"uuid"

	"go.opentelemetry.io/otel/trace/noop"
	grpcpkg "google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"

	pushv1 "github.com/isOdin-l/HSE_GolangCourse.git/internal/generated/push/v1"
	"github.com/isOdin-l/HSE_GolangCourse.git/internal/grpc/interceptor"
)

type fakeServer struct {
	pushv1.UnimplementedPushServiceServer

	got chan *pushv1.SendPushRequest
	err error
}

func (s *fakeServer) SendPush(_ context.Context, req *pushv1.SendPushRequest) (*pushv1.SendPushResponse, error) {
	select {
	case s.got <- req:
	default:
	}

	if s.err != nil {
		return nil, s.err
	}

	return &pushv1.SendPushResponse{MessageId: "message-1"}, nil
}

func newTestServer(t *testing.T, srv pushv1.PushServiceServer) *bufconn.Listener {
	t.Helper()

	listener := bufconn.Listen(1 << 20)
	server := grpcpkg.NewServer()
	pushv1.RegisterPushServiceServer(server, srv)

	go func() {
		_ = server.Serve(listener)
	}()
	t.Cleanup(server.Stop)

	return listener
}

func dialer(listener *bufconn.Listener) grpcpkg.DialOption {
	return grpcpkg.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) {
		return listener.DialContext(ctx)
	})
}

func newTestClient(
	t *testing.T,
	listener *bufconn.Listener,
	metrics *fakeMetrics,
	requestTimeout time.Duration,
) *Client {
	t.Helper()

	var m interceptor.ClientMetrics
	if metrics != nil {
		m = metrics
	}

	client, err := New(
		"passthrough:///bufnet",
		noop.NewTracerProvider(),
		m,
		requestTimeout,
		dialer(listener),
	)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	t.Cleanup(client.Close)

	return client
}

func TestClientRequestPosition(t *testing.T) {
	tripID := uuid.NewV7()
	driverID := uuid.NewV7()

	server := &fakeServer{got: make(chan *pushv1.SendPushRequest, 1)}
	client := newTestClient(t, newTestServer(t, server), nil, time.Second)

	if err := client.RequestPosition(context.Background(), driverID, tripID); err != nil {
		t.Fatalf("RequestPosition: %v", err)
	}

	req := <-server.got
	if req.GetRequestId() == "" {
		t.Error("request_id is empty")
	}
	if req.GetRecipientId() != driverID.String() {
		t.Errorf("recipient_id = %q, want %q", req.GetRecipientId(), driverID)
	}
	if req.GetKind() != pushv1.PushKind_PUSH_KIND_REQUEST_POSITION {
		t.Errorf("kind = %s, want PUSH_KIND_REQUEST_POSITION", req.GetKind())
	}
	if req.GetData()["trip_id"] != tripID.String() {
		t.Errorf("trip_id = %q, want %q", req.GetData()["trip_id"], tripID)
	}
}

func TestClientServerError(t *testing.T) {
	server := &fakeServer{
		got: make(chan *pushv1.SendPushRequest, 1),
		err: status.Error(codes.InvalidArgument, "bad recipient"),
	}
	client := newTestClient(t, newTestServer(t, server), nil, time.Second)

	err := client.RequestPosition(context.Background(), uuid.NewV7(), uuid.NewV7())
	if status.Code(err) != codes.InvalidArgument {
		t.Fatalf("code = %s, want InvalidArgument (err %v)", status.Code(err), err)
	}
}

func TestClientTimeout(t *testing.T) {
	release := make(chan struct{})
	t.Cleanup(func() { close(release) })

	srv := grpcpkg.NewServer()
	pushv1.RegisterPushServiceServer(srv, blockingServer{release: release})
	listener := bufconn.Listen(1 << 20)

	go func() {
		_ = srv.Serve(listener)
	}()
	t.Cleanup(srv.Stop)

	client := newTestClient(t, listener, nil, time.Second)

	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()

	err := client.RequestPosition(ctx, uuid.NewV7(), uuid.NewV7())
	if status.Code(err) != codes.DeadlineExceeded {
		t.Fatalf("code = %s, want DeadlineExceeded (err %v)", status.Code(err), err)
	}
}

// Гейтвей ограничивает вызов собственным дедлайном PUSH_REQUEST_TIMEOUT:
// он срабатывает, даже если вызывающий передал контекст без таймаута
func TestClientAppliesOwnDeadline(t *testing.T) {
	release := make(chan struct{})
	t.Cleanup(func() { close(release) })

	srv := grpcpkg.NewServer()
	pushv1.RegisterPushServiceServer(srv, blockingServer{release: release})
	listener := bufconn.Listen(1 << 20)

	go func() {
		_ = srv.Serve(listener)
	}()
	t.Cleanup(srv.Stop)

	client := newTestClient(t, listener, nil, 50*time.Millisecond)

	err := client.RequestPosition(context.Background(), uuid.NewV7(), uuid.NewV7())
	if status.Code(err) != codes.DeadlineExceeded {
		t.Fatalf("code = %s, want DeadlineExceeded (err %v)", status.Code(err), err)
	}
}

type blockingServer struct {
	pushv1.UnimplementedPushServiceServer

	release <-chan struct{}
}

func (s blockingServer) SendPush(ctx context.Context, _ *pushv1.SendPushRequest) (*pushv1.SendPushResponse, error) {
	select {
	case <-s.release:
		return &pushv1.SendPushResponse{}, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

type fakeMetrics struct {
	called   bool
	method   string
	code     int64
	duration time.Duration
}

func (m *fakeMetrics) ClientHandled(_ context.Context, method string, code int64, duration time.Duration) {
	m.called = true
	m.method = method
	m.code = code
	m.duration = duration
}

func TestClientMetrics(t *testing.T) {
	server := &fakeServer{got: make(chan *pushv1.SendPushRequest, 1)}
	metrics := &fakeMetrics{}
	client := newTestClient(t, newTestServer(t, server), metrics, time.Second)

	if err := client.RequestPosition(context.Background(), uuid.NewV7(), uuid.NewV7()); err != nil {
		t.Fatalf("RequestPosition: %v", err)
	}

	if !metrics.called {
		t.Fatal("metric was not recorded")
	}
	if metrics.method != "tripgo.push.v1.PushService/SendPush" {
		t.Errorf("method = %q, want tripgo.push.v1.PushService/SendPush", metrics.method)
	}
	if metrics.code != int64(codes.OK) {
		t.Errorf("code = %d, want %d", metrics.code, codes.OK)
	}
	if metrics.duration <= 0 {
		t.Errorf("duration = %s, want positive", metrics.duration)
	}
}

func TestClientClose(t *testing.T) {
	server := &fakeServer{got: make(chan *pushv1.SendPushRequest, 1)}
	client := newTestClient(t, newTestServer(t, server), nil, time.Second)

	client.Close()

	err := client.RequestPosition(context.Background(), uuid.NewV7(), uuid.NewV7())
	if err == nil {
		t.Fatal("RequestPosition after Close: error = nil, want error")
	}

	var statusErr interface{ GRPCStatus() *status.Status }
	if !errors.As(err, &statusErr) {
		t.Fatalf("error = %v, want gRPC status error", err)
	}
}

func TestNewRequiresPositiveTimeout(t *testing.T) {
	if _, err := New("passthrough:///bufnet", noop.NewTracerProvider(), nil, 0); err == nil {
		t.Fatal("New with zero timeout: error = nil, want error")
	}
}
