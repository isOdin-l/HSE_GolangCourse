package server

import (
	"context"
	"fmt"
	"log/slog"
	"net"

	"go.opentelemetry.io/contrib/instrumentation/google.golang.org/grpc/otelgrpc"
	"go.opentelemetry.io/otel/metric/noop"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/trace"
	grpcpkg "google.golang.org/grpc"
	"google.golang.org/grpc/health"
	healthpb "google.golang.org/grpc/health/grpc_health_v1"
	"google.golang.org/grpc/reflection"

	tripv1 "github.com/isOdin-l/HSE_GolangCourse.git/internal/generated/trip/v1"
	"github.com/isOdin-l/HSE_GolangCourse.git/internal/grpc/interceptor"
)

type Server struct {
	*grpcpkg.Server

	health   *health.Server
	listener net.Listener
}

func New(
	addr string,
	service tripv1.TripServiceServer,
	log *slog.Logger,
	tp trace.TracerProvider,
	metrics interceptor.ServerMetrics,
) (*Server, error) {
	listener, err := net.Listen("tcp", addr)
	if err != nil {
		return nil, fmt.Errorf("listen %s: %w", addr, err)
	}

	return newServer(listener, service, log, tp, metrics), nil
}

func newServer(
	listener net.Listener,
	service tripv1.TripServiceServer,
	log *slog.Logger,
	tp trace.TracerProvider,
	metrics interceptor.ServerMetrics,
) *Server {
	srv := grpcpkg.NewServer(
		grpcpkg.StatsHandler(otelgrpc.NewServerHandler(
			otelgrpc.WithTracerProvider(tp),
			otelgrpc.WithMeterProvider(noop.NewMeterProvider()),
			otelgrpc.WithPropagators(propagation.TraceContext{}),
		)),
		grpcpkg.ChainUnaryInterceptor(
			interceptor.UnaryRecover(log),
			interceptor.UnaryLogging(log),
			interceptor.UnaryMetrics(metrics),
		),
		grpcpkg.ChainStreamInterceptor(
			interceptor.StreamRecover(log),
			interceptor.StreamLogging(log),
			interceptor.StreamMetrics(metrics),
		),
	)

	healthServer := health.NewServer()
	healthpb.RegisterHealthServer(srv, healthServer)
	healthServer.SetServingStatus("", healthpb.HealthCheckResponse_SERVING)
	healthServer.SetServingStatus(tripv1.TripService_ServiceDesc.ServiceName, healthpb.HealthCheckResponse_SERVING)

	reflection.Register(srv)
	tripv1.RegisterTripServiceServer(srv, service)

	return &Server{Server: srv, health: healthServer, listener: listener}
}

func (s *Server) Serve() error {
	return s.Server.Serve(s.listener)
}

func (s *Server) Addr() net.Addr {
	return s.listener.Addr()
}

// Переводит health в NOT_SERVING и даёт активным вызовам завершиться,
// но не позволяет shutdown зависнуть навсегда из-за открытого стрима
func (s *Server) Shutdown(ctx context.Context) error {
	s.SetServing(false)

	done := make(chan struct{})
	go func() {
		s.GracefulStop()
		close(done)
	}()

	select {
	case <-done:
		return nil
	case <-ctx.Done():
		s.Stop()
		<-done
		return ctx.Err()
	}
}

func (s *Server) SetServing(serving bool) {
	status := healthpb.HealthCheckResponse_NOT_SERVING
	if serving {
		status = healthpb.HealthCheckResponse_SERVING
	}

	s.health.SetServingStatus("", status)
	s.health.SetServingStatus(tripv1.TripService_ServiceDesc.ServiceName, status)
}
