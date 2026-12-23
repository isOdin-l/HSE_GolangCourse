package container

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"sync"

	"github.com/isOdin-l/HSE_GolangCourse.git/internal/config"
	"github.com/isOdin-l/HSE_GolangCourse.git/internal/consumer/tripcommands"
	"github.com/isOdin-l/HSE_GolangCourse.git/internal/gateway/push"
	grpcHandler "github.com/isOdin-l/HSE_GolangCourse.git/internal/grpc"
	grpcServer "github.com/isOdin-l/HSE_GolangCourse.git/internal/grpc/server"
	grpcTripCreate "github.com/isOdin-l/HSE_GolangCourse.git/internal/grpc/trip/create"
	grpcTripFinish "github.com/isOdin-l/HSE_GolangCourse.git/internal/grpc/trip/finish"
	grpcTripGet "github.com/isOdin-l/HSE_GolangCourse.git/internal/grpc/trip/get"
	grpcPositionCreate "github.com/isOdin-l/HSE_GolangCourse.git/internal/grpc/trip/position/create"
	grpcPositionList "github.com/isOdin-l/HSE_GolangCourse.git/internal/grpc/trip/position/list"
	appHttp "github.com/isOdin-l/HSE_GolangCourse.git/internal/http"
	tripCreate "github.com/isOdin-l/HSE_GolangCourse.git/internal/http/trip/create"
	tripFinish "github.com/isOdin-l/HSE_GolangCourse.git/internal/http/trip/finish"
	tripGet "github.com/isOdin-l/HSE_GolangCourse.git/internal/http/trip/get"
	positionCreate "github.com/isOdin-l/HSE_GolangCourse.git/internal/http/trip/position/create"
	positionList "github.com/isOdin-l/HSE_GolangCourse.git/internal/http/trip/position/list"
	tripReady "github.com/isOdin-l/HSE_GolangCourse.git/internal/http/trip/ready"
	"github.com/isOdin-l/HSE_GolangCourse.git/internal/infra/broker"
	"github.com/isOdin-l/HSE_GolangCourse.git/internal/infra/postgres"
	"github.com/isOdin-l/HSE_GolangCourse.git/internal/infra/postgres/transaction"
	"github.com/isOdin-l/HSE_GolangCourse.git/internal/infra/telemetry"
	"github.com/isOdin-l/HSE_GolangCourse.git/internal/queries"
	repoTrip "github.com/isOdin-l/HSE_GolangCourse.git/internal/repository/trip"
	"github.com/isOdin-l/HSE_GolangCourse.git/internal/server"
	usecaseTripCreate "github.com/isOdin-l/HSE_GolangCourse.git/internal/usecase/trip/create"
	usecaseTripFinish "github.com/isOdin-l/HSE_GolangCourse.git/internal/usecase/trip/finish"
	usecaseTripGet "github.com/isOdin-l/HSE_GolangCourse.git/internal/usecase/trip/get"
	usecasePositionList "github.com/isOdin-l/HSE_GolangCourse.git/internal/usecase/trip/position/list"
	usecasePositionSave "github.com/isOdin-l/HSE_GolangCourse.git/internal/usecase/trip/position/save"
	usecaseTripReady "github.com/isOdin-l/HSE_GolangCourse.git/internal/usecase/trip/ready"
	"github.com/isOdin-l/HSE_GolangCourse.git/internal/worker/positions"
)

const (
	meterName = "github.com/isOdin-l/HSE_GolangCourse.git/trip-service"
)

type App struct {
	Logger     *slog.Logger
	HTTPServer *http.Server
	GRPCServer *grpcServer.Server

	telemetry  *telemetry.Telemetry
	database   *postgres.Database
	positions  *positions.Pool
	pushClient *push.Client
	producer   *broker.Producer
	consumer   *broker.Consumer

	consumerCtx    context.Context
	consumerCancel context.CancelFunc
}

func New(ctx context.Context, cfg config.Config) (*App, error) {
	log, err := telemetry.NewLogger(cfg.LogLevel, cfg.ServiceName)
	if err != nil {
		return nil, fmt.Errorf("init logger: %w", err)
	}
	slog.SetDefault(log)

	tel, err := telemetry.InitFromConfig(ctx, cfg.TelemetryConfig)
	if err != nil {
		return nil, err
	}

	meter := tel.MeterProvider.Meter(meterName)
	tracer := tel.TracerProvider.Tracer(meterName)

	tripMetrics, err := telemetry.NewTripMetrics(meter)
	if err != nil {
		return nil, fmt.Errorf("init trip metrics: %w", err)
	}

	httpMetrics, err := telemetry.NewHTTPMetrics(meter)
	if err != nil {
		return nil, fmt.Errorf("init http metrics: %w", err)
	}

	grpcMetrics, err := telemetry.NewGRPCMetrics(meter)
	if err != nil {
		return nil, fmt.Errorf("init grpc metrics: %w", err)
	}

	messagingMetrics, err := telemetry.NewMessagingMetrics(meter)
	if err != nil {
		return nil, fmt.Errorf("init messaging metrics: %w", err)
	}

	positionQueue, err := positions.NewQueue(cfg.QueueSize, cfg.CheckInterval)
	if err != nil {
		return nil, fmt.Errorf("init position queue: %w", err)
	}

	positionMetrics, err := telemetry.NewPositionMetrics(meter, positionQueue.Size)
	if err != nil {
		return nil, fmt.Errorf("init position metrics: %w", err)
	}

	pushClient, err := push.New(cfg.PushGRPCAddress, tel.TracerProvider, grpcMetrics, cfg.PushRequestTimeout)
	if err != nil {
		return nil, fmt.Errorf("init push client: %w", err)
	}

	producer, err := broker.NewProducer(cfg.Brokers, cfg.PublishTimeout, messagingMetrics, tel.TracerProvider)
	if err != nil {
		return nil, fmt.Errorf("init broker producer: %w", err)
	}

	tripEvents := broker.NewTripEventPublisher(producer, cfg.EventsTopic, messagingMetrics)
	deadLetters := broker.NewDeadLetterPublisher(producer, cfg.CommandsDLQTopic)

	database, err := postgres.New(ctx, &cfg.DbConfig,
		postgres.WithOtel(tel.TracerProvider, tel.MeterProvider))
	if err != nil {
		return nil, err
	}

	eventLog := telemetry.NewContextLogger(log)

	// Repositories
	txManager := transaction.New(database.Pool())
	sqlQueries := queries.New(database, cfg.QueryTimeout)
	repo := repoTrip.New(database, sqlQueries)

	scanner, err := positions.NewScanner(
		repo,
		positionQueue,
		positionMetrics,
		eventLog,
		cfg.CheckInterval,
		cfg.StaleAfter,
		nil,
		tracer,
	)
	if err != nil {
		return nil, fmt.Errorf("init position scanner: %w", err)
	}

	positionPool, err := positions.NewPool(
		scanner,
		positionQueue,
		pushClient,
		repo,
		positionMetrics,
		eventLog,
		cfg.Workers,
		cfg.StaleAfter,
		tracer,
	)
	if err != nil {
		return nil, fmt.Errorf("init position worker pool: %w", err)
	}

	// UseCases
	createTrips := usecaseTripCreate.New(repo, txManager, tripMetrics, eventLog)
	finishTrips := usecaseTripFinish.New(repo, txManager, tripMetrics, eventLog, tripEvents)
	getTrips := usecaseTripGet.New(repo)
	savePosition := usecasePositionSave.New(repo, txManager, tripMetrics, eventLog, positionQueue)
	listPositions := usecasePositionList.New(repo)
	readyUseCase := usecaseTripReady.New(repo)

	// Broker consumer
	commandHandler := tripcommands.New(createTrips, deadLetters, messagingMetrics, eventLog, cfg.QueryTimeout)
	consumer, err := broker.NewConsumer(
		cfg.Brokers,
		cfg.ConsumerGroup,
		cfg.CommandsTopic,
		cfg.PublishTimeout,
		commandHandler.Handle,
		eventLog,
		messagingMetrics,
		tel.TracerProvider,
	)
	if err != nil {
		return nil, fmt.Errorf("init kafka consumer: %w", err)
	}

	// Handlers
	handler := appHttp.New(
		tripCreate.New(createTrips),
		tripGet.New(getTrips),
		tripFinish.New(finishTrips),
		positionCreate.New(savePosition),
		positionList.New(listPositions),
		tripReady.New(readyUseCase, eventLog),
		log,
	)

	// HTTP Server
	httpServer := server.New(handler, cfg.ServerConfig, log,
		tel.TracerProvider, tel.MeterProvider, httpMetrics)

	// gRPC Handlers
	grpcService := grpcHandler.New(
		grpcTripCreate.New(createTrips),
		grpcTripGet.New(getTrips),
		grpcTripFinish.New(finishTrips),
		grpcPositionCreate.New(savePosition),
		grpcPositionList.New(listPositions),
	)

	grpcSrv, err := grpcServer.New(
		cfg.GRPCAddress,
		grpcService,
		log,
		tel.TracerProvider,
		grpcMetrics,
	)
	if err != nil {
		return nil, fmt.Errorf("init grpc server: %w", err)
	}

	consumerCtx, consumerCancel := context.WithCancel(context.WithoutCancel(ctx))

	return &App{
		Logger:         log,
		HTTPServer:     httpServer,
		GRPCServer:     grpcSrv,
		telemetry:      tel,
		database:       database,
		positions:      positionPool,
		pushClient:     pushClient,
		producer:       producer,
		consumer:       consumer,
		consumerCtx:    consumerCtx,
		consumerCancel: consumerCancel,
	}, nil
}

// Запуск фоновых компонентов: сканера, пула воркеров и consumer'а.
func (a *App) Start() {
	a.positions.Start()
	go a.consumer.Run(a.consumerCtx)
}

func (a *App) GracefulShutdown(ctx context.Context) error {
	errs := make([]error, 0, 4)

	a.consumer.Stop()
	// Параллельная остановка HTTP и GRPC транспортов
	errs = append(errs, shutdownParallel(ctx,
		a.HTTPServer.Shutdown,
		a.GRPCServer.Shutdown,
	))
	errs = append(errs, a.positions.Shutdown(ctx))
	errs = append(errs, a.consumer.Shutdown(ctx))
	a.consumerCancel()

	a.pushClient.Close()
	a.producer.Close()
	a.database.Close()

	errs = append(errs, a.telemetry.Shutdown())

	return errors.Join(errs...)
}

func shutdownParallel(ctx context.Context, shutdowns ...func(context.Context) error) error {
	errs := make([]error, len(shutdowns))

	var wg sync.WaitGroup
	for i, shutdown := range shutdowns {
		wg.Go(func() {
			errs[i] = shutdown(ctx)
		})
	}
	wg.Wait()

	return errors.Join(errs...)
}
