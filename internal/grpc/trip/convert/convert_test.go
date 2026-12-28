package convert

import (
	"errors"
	"testing"
	"time"
	"uuid"

	"google.golang.org/protobuf/types/known/timestamppb"

	domain "github.com/isOdin-l/HSE_GolangCourse.git/internal/domain/trip"
	tripv1 "github.com/isOdin-l/HSE_GolangCourse.git/internal/generated/trip/v1"
)

func TestTrip(t *testing.T) {
	startedAt := time.Date(2026, 11, 10, 12, 0, 0, 0, time.UTC)
	finishedAt := startedAt.Add(10 * time.Minute)
	lastPositionAt := startedAt.Add(5 * time.Minute)
	tripID := uuid.NewV7()

	t.Run("nil optional times", func(t *testing.T) {
		source := domain.RestoreTrip(
			tripID, uuid.NewV7(), uuid.NewV7(),
			domain.NewCoordinates(59.93, 30.31),
			domain.NewCoordinates(60.01, 30.26),
			1450,
			domain.StatusActive,
			startedAt,
			nil,
			nil,
		)

		got := Trip(source)
		if got.GetFinishedAt() != nil || got.GetLastPositionAt() != nil {
			t.Fatalf("optional timestamps = %v, %v; want nil", got.GetFinishedAt(), got.GetLastPositionAt())
		}
		if got.GetStartedAt().AsTime() != startedAt {
			t.Errorf("started_at = %s, want %s", got.GetStartedAt().AsTime(), startedAt)
		}
		if got.GetStatus() != tripv1.TripStatus_TRIP_STATUS_ACTIVE {
			t.Errorf("status = %s, want active", got.GetStatus())
		}
	})

	t.Run("zero optional times become nil", func(t *testing.T) {
		zero := time.Time{}
		source := domain.RestoreTrip(
			tripID, uuid.NewV7(), uuid.NewV7(),
			domain.Coordinates{}, domain.Coordinates{},
			0,
			domain.StatusCompleted,
			zero,
			&zero,
			&zero,
		)

		got := Trip(source)
		if got.GetStartedAt() != nil || got.GetFinishedAt() != nil || got.GetLastPositionAt() != nil {
			t.Fatalf("zero timestamps must be nil: %+v", got)
		}
		if got.GetStatus() != tripv1.TripStatus_TRIP_STATUS_COMPLETED {
			t.Errorf("status = %s, want completed", got.GetStatus())
		}
	})

	t.Run("filled optional times", func(t *testing.T) {
		source := domain.RestoreTrip(
			tripID, uuid.NewV7(), uuid.NewV7(),
			domain.NewCoordinates(59.93, 30.31),
			domain.NewCoordinates(60.01, 30.26),
			1450,
			domain.StatusCompleted,
			startedAt,
			&finishedAt,
			&lastPositionAt,
		)

		got := Trip(source)
		if got.GetFinishedAt().AsTime() != finishedAt {
			t.Errorf("finished_at = %s, want %s", got.GetFinishedAt().AsTime(), finishedAt)
		}
		if got.GetLastPositionAt().AsTime() != lastPositionAt {
			t.Errorf("last_position_at = %s, want %s", got.GetLastPositionAt().AsTime(), lastPositionAt)
		}
	})
}

func TestPosition(t *testing.T) {
	recordedAt := time.Date(2026, 11, 10, 12, 0, 0, 0, time.UTC)
	tripID := uuid.NewV7()
	source := domain.Position{
		ID:          42,
		TripID:      tripID,
		Coordinates: domain.NewCoordinates(59.93, 30.31),
		RecordedAt:  recordedAt,
	}

	got := Position(source)
	if got.GetId() != 42 || got.GetTripId() != tripID.String() {
		t.Errorf("position = %+v, want id 42 and trip %s", got, tripID)
	}
	if got.GetRecordedAt().AsTime() != recordedAt {
		t.Errorf("recorded_at = %s, want %s", got.GetRecordedAt().AsTime(), recordedAt)
	}
	if got.GetCoordinates().GetLatitude() != 59.93 {
		t.Errorf("latitude = %v, want 59.93", got.GetCoordinates().GetLatitude())
	}
}

func TestUUID(t *testing.T) {
	want := uuid.NewV7()
	got, err := UUID("trip_id", want.String())
	if err != nil {
		t.Fatalf("UUID() error = %v", err)
	}
	if got != want {
		t.Errorf("UUID() = %s, want %s", got, want)
	}

	_, err = UUID("trip_id", "not-a-uuid")
	if !errors.Is(err, domain.ErrValidation) {
		t.Fatalf("UUID() error = %v, want validation", err)
	}
}

func TestCoordinatesFrom(t *testing.T) {
	_, err := CoordinatesFrom(nil, "start_point")
	if !errors.Is(err, domain.ErrValidation) {
		t.Fatalf("nil coordinates error = %v, want validation", err)
	}

	got, err := CoordinatesFrom(&tripv1.Coordinates{Latitude: 59.93, Longitude: 30.31}, "start_point")
	if err != nil {
		t.Fatalf("CoordinatesFrom() error = %v", err)
	}
	if got.Latitude != 59.93 || got.Longitude != 30.31 {
		t.Errorf("coordinates = %+v", got)
	}
}

func TestTime(t *testing.T) {
	_, err := Time(nil, "recorded_at")
	if !errors.Is(err, domain.ErrValidation) {
		t.Fatalf("nil timestamp error = %v, want validation", err)
	}

	want := time.Date(2026, 11, 10, 12, 0, 0, 0, time.UTC)
	got, err := Time(timestamppb.New(want), "recorded_at")
	if err != nil {
		t.Fatalf("Time() error = %v", err)
	}
	if !got.Equal(want) {
		t.Errorf("time = %s, want %s", got, want)
	}

	_, err = Time(&timestamppb.Timestamp{Seconds: 1, Nanos: -1}, "recorded_at")
	if !errors.Is(err, domain.ErrValidation) {
		t.Fatalf("invalid timestamp error = %v, want validation", err)
	}
}
