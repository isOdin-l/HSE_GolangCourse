package trip

import (
	"time"
	"uuid"
)

const TripCompletedEventType = "trip.completed"

type TripCompletedEvent struct {
	EventID    uuid.UUID
	EventType  string
	TripID     uuid.UUID
	UserID     uuid.UUID
	DriverID   uuid.UUID
	Price      int64
	StartedAt  time.Time
	FinishedAt time.Time
	OccurredAt time.Time
}

func NewTripCompletedEvent(t Trip, occurredAt time.Time) TripCompletedEvent {
	finishedAt := occurredAt
	if t.FinishedAt != nil {
		finishedAt = *t.FinishedAt
	}

	return TripCompletedEvent{
		EventID:    uuid.NewV7(),
		EventType:  TripCompletedEventType,
		TripID:     t.ID,
		UserID:     t.UserID,
		DriverID:   t.DriverID,
		Price:      t.Price,
		StartedAt:  t.StartedAt.UTC(),
		FinishedAt: finishedAt.UTC(),
		OccurredAt: occurredAt.UTC(),
	}
}
