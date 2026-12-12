package broker

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/twmb/franz-go/pkg/kgo"

	"github.com/isOdin-l/HSE_GolangCourse.git/internal/domain/trip"
)

const (
	headerEventType   = "event_type"
	headerEventID     = "event_id"
	headerContentType = "content-type"

	contentTypeJSON = "application/json"
)

type TripEventPublisher struct {
	publisher Publisher
	topic     string
	metrics   Metrics
}

func NewTripEventPublisher(publisher Publisher, topic string, metrics Metrics) *TripEventPublisher {
	return &TripEventPublisher{
		publisher: publisher,
		topic:     topic,
		metrics:   metrics,
	}
}

func (p *TripEventPublisher) PublishTripCompleted(
	ctx context.Context,
	event trip.TripCompletedEvent,
) error {
	err := p.publish(ctx, event)

	result := publishResultOK
	if err != nil {
		result = publishResultError
	}
	if p.metrics != nil {
		p.metrics.EventPublished(context.WithoutCancel(ctx), event.EventType, result)
	}

	return err
}

func (p *TripEventPublisher) publish(ctx context.Context, event trip.TripCompletedEvent) error {
	payload := tripCompletedPayload{
		EventID:    event.EventID.String(),
		EventType:  event.EventType,
		TripID:     event.TripID.String(),
		UserID:     event.UserID.String(),
		DriverID:   event.DriverID.String(),
		Price:      event.Price,
		StartedAt:  formatTime(event.StartedAt),
		FinishedAt: formatTime(event.FinishedAt),
		OccurredAt: formatTime(event.OccurredAt),
	}

	value, err := json.Marshal(payload)
	if err != nil {
		return fmt.Errorf("marshal trip completed event: %w", err)
	}

	headers := []kgo.RecordHeader{
		{Key: headerEventType, Value: []byte(event.EventType)},
		{Key: headerEventID, Value: []byte(event.EventID.String())},
		{Key: headerContentType, Value: []byte(contentTypeJSON)},
	}

	if err := p.publisher.Publish(ctx, p.topic, []byte(event.TripID.String()), value, headers); err != nil {
		return fmt.Errorf("publish trip completed event: %w", err)
	}

	return nil
}

type tripCompletedPayload struct {
	EventID    string `json:"event_id"`
	EventType  string `json:"event_type"`
	TripID     string `json:"trip_id"`
	UserID     string `json:"user_id"`
	DriverID   string `json:"driver_id"`
	Price      int64  `json:"price"`
	StartedAt  string `json:"started_at"`
	FinishedAt string `json:"finished_at"`
	OccurredAt string `json:"occurred_at"`
}

func formatTime(t time.Time) string {
	return t.UTC().Format(time.RFC3339)
}
