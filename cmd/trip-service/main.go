package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"

	grpcpkg "google.golang.org/grpc"

	"github.com/isOdin-l/HSE_GolangCourse.git/internal/config"
	"github.com/isOdin-l/HSE_GolangCourse.git/internal/container"
)

func main() {
	os.Exit(run())
}

func run() int {
	cfg, err := config.Load()
	if err != nil {
		slog.Error("parse config", "error", err)
		return 1
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	app, err := container.New(ctx, cfg)
	if err != nil {
		slog.Error("build dependencies", "error", err)
		return 1
	}

	app.Start()

	serverErrors := make(chan error, 2)

	app.Logger.Info("HTTP server is listening", "addr", cfg.HttpAddress)
	go func() {
		serverErrors <- app.HTTPServer.ListenAndServe()
	}()

	app.Logger.Info("gRPC server is listening", "addr", cfg.GRPCAddress)
	go func() {
		serverErrors <- app.GRPCServer.Serve()
	}()

	select {
	case err := <-serverErrors:
		if !errors.Is(err, http.ErrServerClosed) && !errors.Is(err, grpcpkg.ErrServerStopped) {
			app.Logger.Error("serve", "error", err)
		}
	case <-ctx.Done():
	}
	stop()

	shutdownCtx, cancelShutdown := context.WithTimeout(context.Background(), cfg.ShutdownTimeout)
	defer cancelShutdown()

	if err := app.GracefulShutdown(shutdownCtx); err != nil {
		app.Logger.Error("shutdown", "error", err)
	}

	return 0
}
