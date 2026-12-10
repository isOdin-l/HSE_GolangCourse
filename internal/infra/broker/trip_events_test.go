package broker

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"
	"uuid"

	"github.com/twmb/franz-go/pkg/kgo"

	"github.com/isOdin-l/HSE_GolangCourse.git/internal/domain/trip"
)

type capturedRecord struct {
	topic   string
	key     []byte
	value   []byte
	headers []kgo.RecordHeader
}

type fakePublisher struct {
	called bool
	record capturedRecord
	err    error
}

func (f *fakePublisher) Publish(
	_ context.Context,
	topic string,
	key, value []byte,
	headers []kgo.RecordHeader,
) error {
	f.called = true
	f.record = capturedRecord{topic: topic, key: key, value: value, headers: headers}

	return f.err
}

type fakeMessagingMetrics struct {
	published []string
}

func (m *fakeMessagingMetrics) PublishRecorded(_ context.Context, _ string, _ time.Duration) {}

func (m *fakeMessagingMetrics) EventPublished(_ context.Context, eventType, result string) {
	m.published = append(m.published, eventType+":"+result)
}

func headerValue(t *testing.T, headers []kgo.RecordHeader, key string) string {
	t.Helper()

	for _, header := range headers {
		if header.Key == key {
			return string(header.Value)
		}
	}
	t.Fatalf("header %q is missing", key)

	return ""
}

func TestTripEventPublisherPublishesCompletedEvent(t *testing.T) {
	finishedAt := time.Date(2026, 8, 24, 12, 18, 0, 0, time.UTC)
	startedAt := time.Date(2026, 8, 24, 12, 0, 0, 0, time.UTC)
	tripID := uuid.NewV7()
	userID := uuid.NewV7()
	driverID := uuid.NewV7()

	completed := trip.RestoreTrip(
		tripID, userID, driverID,
		trip.Coordinates{}, trip.Coordinates{},
		1450,
		trip.StatusCompleted,
		startedAt,
		&finishedAt,
		nil,
	)
	event := trip.NewTripCompletedEvent(completed, finishedAt)

	publisher := &fakePublisher{}
	metrics := &fakeMessagingMetrics{}
	adapter := NewTripEventPublisher(publisher, "trip.events.v1", metrics)

	if err := adapter.PublishTripCompleted(context.Background(), event); err != nil {
		t.Fatalf("PublishTripCompleted: %v", err)
	}

	if !publisher.called {
		t.Fatal("message was not published")
	}
	if publisher.record.topic != "trip.events.v1" {
		t.Errorf("topic = %q, want trip.events.v1", publisher.record.topic)
	}
	if string(publisher.record.key) != tripID.String() {
		t.Errorf("key = %q, want %q", publisher.record.key, tripID)
	}
	if got := headerValue(t, publisher.record.headers, headerEventType); got != trip.TripCompletedEventType {
		t.Errorf("event_type header = %q, want %q", got, trip.TripCompletedEventType)
	}
	if got := headerValue(t, publisher.record.headers, headerEventID); got != event.EventID.String() {
		t.Errorf("event_id header = %q, want %q", got, event.EventID)
	}
	if got := headerValue(t, publisher.record.headers, headerContentType); got != contentTypeJSON {
		t.Errorf("content-type header = %q, want %q", got, contentTypeJSON)
	}

	var payload map[string]any
	if err := json.Unmarshal(publisher.record.value, &payload); err != nil {
		t.Fatalf("decode payload: %v", err)
	}

	want := map[string]any{
		"event_id":    event.EventID.String(),
		"event_type":  trip.TripCompletedEventType,
		"trip_id":     tripID.String(),
		"user_id":     userID.String(),
		"driver_id":   driverID.String(),
		"price":       float64(1450),
		"started_at":  "2026-08-24T12:00:00Z",
		"finished_at": "2026-08-24T12:18:00Z",
		"occurred_at": "2026-08-24T12:18:00Z",
	}
	for field, value := range want {
		if payload[field] != value {
			t.Errorf("%s = %v, want %v", field, payload[field], value)
		}
	}

	if len(metrics.published) != 1 || metrics.published[0] != "trip.completed:ok" {
		t.Errorf("events.published = %v, want [trip.completed:ok]", metrics.published)
	}
}

func TestTripEventPublisherReportsPublishError(t *testing.T) {
	finishedAt := time.Date(2026, 8, 24, 12, 18, 0, 0, time.UTC)
	completed := trip.RestoreTrip(
		uuid.NewV7(), uuid.NewV7(), uuid.NewV7(),
		trip.Coordinates{}, trip.Coordinates{},
		1450,
		trip.StatusCompleted,
		finishedAt.Add(-10*time.Minute),
		&finishedAt,
		nil,
	)

	publishErr := errors.New("broker unavailable")
	publisher := &fakePublisher{err: publishErr}
	metrics := &fakeMessagingMetrics{}
	adapter := NewTripEventPublisher(publisher, "trip.events.v1", metrics)

	err := adapter.PublishTripCompleted(context.Background(), trip.NewTripCompletedEvent(completed, finishedAt))
	if !errors.Is(err, publishErr) {
		t.Fatalf("error = %v, want %v", err, publishErr)
	}

	if len(metrics.published) != 1 || metrics.published[0] != "trip.completed:error" {
		t.Errorf("events.published = %v, want [trip.completed:error]", metrics.published)
	}
}
