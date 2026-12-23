//go:build integration

package tripcommands

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
	"uuid"

	"github.com/twmb/franz-go/pkg/kadm"
	"github.com/twmb/franz-go/pkg/kgo"
	"go.opentelemetry.io/otel/metric/noop"

	"github.com/isOdin-l/HSE_GolangCourse.git/internal/config"
	"github.com/isOdin-l/HSE_GolangCourse.git/internal/infra/broker"
	"github.com/isOdin-l/HSE_GolangCourse.git/internal/infra/postgres"
	"github.com/isOdin-l/HSE_GolangCourse.git/internal/infra/postgres/transaction"
	"github.com/isOdin-l/HSE_GolangCourse.git/internal/infra/telemetry"
	"github.com/isOdin-l/HSE_GolangCourse.git/internal/queries"
	triprepo "github.com/isOdin-l/HSE_GolangCourse.git/internal/repository/trip"
	"github.com/isOdin-l/HSE_GolangCourse.git/internal/usecase/trip/create"
)

func TestConsumeTripCommandsIntegration(t *testing.T) {
	brokers, databaseURL := os.Getenv("BROKER_BROKERS"), os.Getenv("DATABASE_URL")
	if brokers == "" || databaseURL == "" {
		t.Skip("set BROKER_BROKERS and DATABASE_URL from tripgoctl and run make migrate")
	}

	ctx, cancel := context.WithTimeout(t.Context(), 45*time.Second)
	defer cancel()
	brokerAddresses := strings.Split(brokers, ",")
	client, err := kgo.NewClient(kgo.SeedBrokers(brokerAddresses...), kgo.RecordPartitioner(kgo.ManualPartitioner()))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(client.Close)

	topic := "trip.commands.integration." + uuid.NewV7().String()
	dlqTopic, group := topic+".dlq", topic+".group"
	admin := kadm.NewClient(client)
	topics, err := admin.CreateTopics(ctx, 2, 1, nil, topic, dlqTopic)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if _, err := admin.DeleteTopics(ctx, topic, dlqTopic); err != nil {
			t.Error(err)
		}
	})
	if err := topics.Error(); err != nil {
		t.Fatal(err)
	}

	db, err := postgres.New(ctx, &config.DbConfig{
		Url: databaseURL, MaxConns: 4, ConnectTimeout: 5 * time.Second,
		MaxConnLifeTime: time.Minute,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	userID := uuid.NewV7()
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if _, err := db.Exec(ctx, "DELETE FROM trips WHERE user_id = $1", userID); err != nil {
			t.Error(err)
		}
	})

	meter := noop.NewMeterProvider().Meter("integration")
	tripMetrics, err := telemetry.NewTripMetrics(meter)
	if err != nil {
		t.Fatal(err)
	}
	messagingMetrics, err := telemetry.NewMessagingMetrics(meter)
	if err != nil {
		t.Fatal(err)
	}
	logger := telemetry.NewContextLogger(slog.New(slog.DiscardHandler))
	repo := triprepo.New(db, queries.New(db, 3*time.Second))
	creator := create.New(repo, transaction.New(db.Pool()), tripMetrics, logger)
	producer, err := broker.NewProducer(brokerAddresses, 3*time.Second, messagingMetrics, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(producer.Close)
	deadLetters := &failOnceDeadLetters{publisher: broker.NewDeadLetterPublisher(producer, dlqTopic)}
	handler := New(creator, deadLetters, messagingMetrics, logger, 3*time.Second)
	consumer, err := broker.NewConsumer(brokerAddresses, group, topic, 5*time.Second, handler.Handle, logger, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	go consumer.Run(t.Context())
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := consumer.Shutdown(ctx); err != nil {
			t.Error(err)
		}
	})

	commandID, nextCommandID := uuid.NewV7(), uuid.NewV7()
	first := integrationCommand(topic, commandID, userID, uuid.NewV7())
	duplicate := &kgo.Record{Topic: topic, Partition: 1, Key: first.Key, Value: first.Value}
	broken := &kgo.Record{
		Topic: topic, Value: []byte(`{"broken":`), Headers: []kgo.RecordHeader{
			{Key: testHeaderContentType, Value: []byte(testHeaderContentTypeValue)},
		},
	}
	next := integrationCommand(topic, nextCommandID, userID, uuid.NewV7())
	if err := client.ProduceSync(ctx, first, broken, next, duplicate).FirstErr(); err != nil {
		t.Fatal(err)
	}

	dlq, err := kgo.NewClient(kgo.SeedBrokers(brokerAddresses...), kgo.ConsumeTopics(dlqTopic))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(dlq.Close)
	fetches := dlq.PollRecords(ctx, 1)
	if err := fetches.Err(); err != nil {
		t.Fatal(err)
	}
	record := fetches.Records()[0]
	if record.Key != nil || !bytes.Equal(record.Value, broken.Value) {
		t.Fatalf("DLQ key/value = %q/%q, want nil/%q", record.Key, record.Value, broken.Value)
	}
	headers := make(map[string]string)
	for _, header := range record.Headers {
		headers[header.Key] = string(header.Value)
	}
	for name, want := range map[string]string{
		testHeaderContentType: testHeaderContentTypeValue, "dlq.reason": "invalid_command",
		"dlq.original_topic": topic, "dlq.original_partition": "0",
		"dlq.original_offset": strconv.FormatInt(broken.Offset, 10),
	} {
		if got := headers[name]; got != want {
			t.Errorf("%s = %q, want %q", name, got, want)
		}
	}
	if _, err := time.Parse(time.RFC3339, headers["dlq.occurred_at"]); err != nil || headers["dlq.error"] == "" {
		t.Errorf("missing or invalid DLQ error metadata: %v", headers)
	}

	waitForCommits(t, ctx, admin, group, next, duplicate)
	if got := deadLetters.attempts.Load(); got != 2 {
		t.Errorf("DLQ attempts = %d, want one failed publication and one after redelivery", got)
	}

	var trips, commands int
	err = db.QueryRow(ctx, `
		SELECT count(*), count(pc.command_id)
		FROM trips t LEFT JOIN processed_commands pc ON pc.trip_id = t.id
		WHERE t.user_id = $1`, userID).Scan(&trips, &commands)
	if err != nil {
		t.Fatal(err)
	}
	if trips != 2 || commands != 2 {
		t.Fatalf("trips/processed commands = %d/%d, want 2/2", trips, commands)
	}

	shutdownCtx, cancelShutdown := context.WithTimeout(ctx, 5*time.Second)
	defer cancelShutdown()
	if err := consumer.Shutdown(shutdownCtx); err != nil {
		t.Fatal(err)
	}
}

func waitForCommits(t *testing.T, ctx context.Context, admin *kadm.Client, group string, records ...*kgo.Record) {
	t.Helper()
	ticker := time.NewTicker(50 * time.Millisecond)
	defer ticker.Stop()

	for {
		offsets, err := admin.FetchOffsets(ctx, group)
		if err == nil && !slices.ContainsFunc(records, func(record *kgo.Record) bool {
			offset, ok := offsets.Lookup(record.Topic, record.Partition)
			return !ok || offset.Err != nil || offset.At != record.Offset+1
		}) {
			return
		}
		select {
		case <-ctx.Done():
			t.Fatalf("offsets did not reach end of each partition: offsets=%v error=%v", offsets, err)
		case <-ticker.C:
		}
	}
}

func integrationCommand(topic string, commandID, userID, driverID uuid.UUID) *kgo.Record {
	payload := fmt.Sprintf(`{
		"command_id": %q, "user_id": %q, "driver_id": %q,
		"start_point": {"latitude": 59.9398, "longitude": 30.3146},
		"end_point": {"latitude": 59.9290, "longitude": 30.3626},
		"price": 1450, "issued_at": "2026-08-24T12:00:00Z"
	}`, commandID, userID, driverID)
	return &kgo.Record{Topic: topic, Key: []byte(driverID.String()), Value: []byte(payload)}
}

type failOnceDeadLetters struct {
	publisher *broker.DeadLetterPublisher
	attempts  atomic.Int32
}

func (d *failOnceDeadLetters) Publish(ctx context.Context, message broker.Message, reason string, cause error) error {
	if d.attempts.Add(1) == 1 {
		return errors.New("simulated DLQ publication failure")
	}
	return d.publisher.Publish(ctx, message, reason, cause)
}
