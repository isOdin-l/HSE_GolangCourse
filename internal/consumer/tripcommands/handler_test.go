package tripcommands

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"
	"uuid"

	domain "github.com/isOdin-l/HSE_GolangCourse.git/internal/domain/trip"
	"github.com/isOdin-l/HSE_GolangCourse.git/internal/infra/broker"
	"github.com/isOdin-l/HSE_GolangCourse.git/internal/usecase/trip/create"
)

const (
	testCommandID = "3a7c1e55-2f90-4b6d-9a11-6d4e0f2b8c73"
	testUserID    = "5cb72c04-7650-45c9-a79b-bcdba0631e0c"
	testDriverID  = "8860b315-ec86-42eb-a17c-7c163d721ff5"

	testHeaderContentType      = "content-type"
	testHeaderContentTypeValue = "application/json"
)

type fakeCreator struct {
	calls     int
	command   create.CreateTripCommand
	duplicate bool
	err       error
}

func (f *fakeCreator) CreateFromCommand(
	_ context.Context,
	command create.CreateTripCommand,
) (domain.Trip, bool, error) {
	f.calls++
	f.command = command

	return domain.Trip{}, f.duplicate, f.err
}

type fakeDeadLetters struct {
	calls   int
	message broker.Message
	reason  string
	cause   error
	err     error
}

func (f *fakeDeadLetters) Publish(
	_ context.Context,
	message broker.Message,
	reason string,
	cause error,
) error {
	f.calls++
	f.message = message
	f.reason = reason
	f.cause = cause

	return f.err
}

type fakeMetrics struct {
	results []string
}

func (f *fakeMetrics) CommandConsumed(_ context.Context, result string) {
	f.results = append(f.results, result)
}

type fakeLogger struct{}

func (*fakeLogger) Info(_ context.Context, _ string, _ ...any)  {}
func (*fakeLogger) Error(_ context.Context, _ string, _ ...any) {}

func commandMessage(value []byte) broker.Message {
	return broker.Message{
		Topic:     "trip.commands.v1",
		Partition: 2,
		Offset:    41,
		Key:       []byte(testDriverID),
		Value:     value,
		Headers:   []broker.Header{{Key: testHeaderContentType, Value: []byte(testHeaderContentTypeValue)}},
	}
}

func validCommandJSON() []byte {
	return []byte(fmt.Sprintf(`{
		"command_id": %q,
		"user_id": %q,
		"driver_id": %q,
		"start_point": {"latitude": 59.9398, "longitude": 30.3146},
		"end_point": {"latitude": 59.9290, "longitude": 30.3626},
		"price": 1450,
		"issued_at": "2026-08-24T12:00:00Z"
	}`, testCommandID, testUserID, testDriverID))
}

func TestHandlerCreatesTrip(t *testing.T) {
	creator := &fakeCreator{}
	deadLetters := &fakeDeadLetters{}
	metrics := &fakeMetrics{}
	logger := &fakeLogger{}
	handler := New(creator, deadLetters, metrics, logger, time.Second)

	message := commandMessage(validCommandJSON())
	if err := handler.Handle(context.Background(), message); err != nil {
		t.Fatalf("Handle: %v", err)
	}

	if creator.calls != 1 {
		t.Fatalf("creator calls = %d, want 1", creator.calls)
	}
	if creator.command.CommandID != uuid.MustParse(testCommandID) {
		t.Errorf("command_id = %q, want %q", creator.command.CommandID, testCommandID)
	}
	if creator.command.UserID != uuid.MustParse(testUserID) {
		t.Errorf("user_id = %q, want %q", creator.command.UserID, testUserID)
	}
	if creator.command.DriverID != uuid.MustParse(testDriverID) {
		t.Errorf("driver_id = %q, want %q", creator.command.DriverID, testDriverID)
	}
	if creator.command.Price != 1450 {
		t.Errorf("price = %d, want 1450", creator.command.Price)
	}
	if creator.command.StartCoordinates.Latitude != 59.9398 {
		t.Errorf("start latitude = %v, want 59.9398", creator.command.StartCoordinates.Latitude)
	}
	wantIssuedAt := time.Date(2026, 8, 24, 12, 0, 0, 0, time.UTC)
	if !creator.command.IssuedAt.Equal(wantIssuedAt) {
		t.Errorf("issued_at = %v, want %v", creator.command.IssuedAt, wantIssuedAt)
	}

	if len(metrics.results) != 1 || metrics.results[0] != resultOK {
		t.Errorf("results = %v, want [ok]", metrics.results)
	}
	if deadLetters.calls != 0 {
		t.Errorf("dlq calls = %d, want 0", deadLetters.calls)
	}
}

func TestHandlerDuplicate(t *testing.T) {
	creator := &fakeCreator{duplicate: true}
	deadLetters := &fakeDeadLetters{}
	metrics := &fakeMetrics{}
	handler := New(creator, deadLetters, metrics, &fakeLogger{}, time.Second)

	if err := handler.Handle(context.Background(), commandMessage(validCommandJSON())); err != nil {
		t.Fatalf("Handle: %v", err)
	}

	if len(metrics.results) != 1 || metrics.results[0] != resultDuplicate {
		t.Errorf("results = %v, want [duplicate]", metrics.results)
	}
	if deadLetters.calls != 0 {
		t.Errorf("dlq calls = %d, want 0", deadLetters.calls)
	}
}

func TestHandlerInvalidMessageGoesToDLQ(t *testing.T) {
	creator := &fakeCreator{}
	deadLetters := &fakeDeadLetters{}
	metrics := &fakeMetrics{}
	handler := New(creator, deadLetters, metrics, &fakeLogger{}, time.Second)

	message := commandMessage([]byte(`{"command_id":"not-a-uuid"}`))
	if err := handler.Handle(context.Background(), message); err != nil {
		t.Fatalf("Handle: %v", err)
	}

	if creator.calls != 0 {
		t.Errorf("creator calls = %d, want 0", creator.calls)
	}
	if deadLetters.calls != 1 {
		t.Fatalf("dlq calls = %d, want 1", deadLetters.calls)
	}
	if deadLetters.reason != reasonInvalidCommand {
		t.Errorf("dlq reason = %q, want %q", deadLetters.reason, reasonInvalidCommand)
	}
	if deadLetters.cause == nil {
		t.Error("dlq cause = nil, want decode error")
	}
	if deadLetters.message.Offset != message.Offset {
		t.Errorf("dlq offset = %d, want %d", deadLetters.message.Offset, message.Offset)
	}
	if len(metrics.results) != 1 || metrics.results[0] != resultDLQ {
		t.Errorf("results = %v, want [dlq]", metrics.results)
	}
}

func TestHandlerInvalidMessageDoesNotBlockNext(t *testing.T) {
	creator := &fakeCreator{}
	deadLetters := &fakeDeadLetters{}
	metrics := &fakeMetrics{}
	handler := New(creator, deadLetters, metrics, &fakeLogger{}, time.Second)

	invalid := commandMessage([]byte(`not json`))
	valid := commandMessage(validCommandJSON())
	valid.Offset = 42

	if err := handler.Handle(context.Background(), invalid); err != nil {
		t.Fatalf("Handle invalid: %v", err)
	}
	if err := handler.Handle(context.Background(), valid); err != nil {
		t.Fatalf("Handle valid: %v", err)
	}

	if deadLetters.calls != 1 {
		t.Errorf("dlq calls = %d, want 1", deadLetters.calls)
	}
	if creator.calls != 1 {
		t.Errorf("creator calls = %d, want 1", creator.calls)
	}
	if len(metrics.results) != 2 || metrics.results[0] != resultDLQ || metrics.results[1] != resultOK {
		t.Errorf("results = %v, want [dlq ok]", metrics.results)
	}
}

func TestHandlerProcessingErrorGoesToDLQ(t *testing.T) {
	processingErr := errors.New("db is down")
	creator := &fakeCreator{err: processingErr}
	deadLetters := &fakeDeadLetters{}
	metrics := &fakeMetrics{}
	handler := New(creator, deadLetters, metrics, &fakeLogger{}, time.Second)

	if err := handler.Handle(context.Background(), commandMessage(validCommandJSON())); err != nil {
		t.Fatalf("Handle: %v", err)
	}

	if deadLetters.calls != 1 {
		t.Fatalf("dlq calls = %d, want 1", deadLetters.calls)
	}
	if deadLetters.reason != reasonProcessingFailed {
		t.Errorf("dlq reason = %q, want %q", deadLetters.reason, reasonProcessingFailed)
	}
	if !errors.Is(deadLetters.cause, processingErr) {
		t.Errorf("dlq cause = %v, want %v", deadLetters.cause, processingErr)
	}
	if len(metrics.results) != 1 || metrics.results[0] != resultDLQ {
		t.Errorf("results = %v, want [dlq]", metrics.results)
	}
}

func TestHandlerDLQFailureReturnsError(t *testing.T) {
	dlqErr := errors.New("broker unavailable")
	creator := &fakeCreator{}
	deadLetters := &fakeDeadLetters{err: dlqErr}
	metrics := &fakeMetrics{}
	handler := New(creator, deadLetters, metrics, &fakeLogger{}, time.Second)

	err := handler.Handle(context.Background(), commandMessage([]byte(`not json`)))
	if !errors.Is(err, dlqErr) {
		t.Fatalf("Handle error = %v, want %v", err, dlqErr)
	}
	if len(metrics.results) != 0 {
		t.Errorf("results = %v, want empty", metrics.results)
	}
}
