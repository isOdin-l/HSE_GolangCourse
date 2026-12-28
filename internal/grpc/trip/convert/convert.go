package convert

import (
	"time"
	"uuid"

	"google.golang.org/protobuf/types/known/timestamppb"

	domain "github.com/isOdin-l/HSE_GolangCourse.git/internal/domain/trip"
	tripv1 "github.com/isOdin-l/HSE_GolangCourse.git/internal/generated/trip/v1"
)

func UUID(field, value string) (uuid.UUID, error) {
	id, err := uuid.Parse(value)
	if err != nil {
		return uuid.Nil(), &domain.ValidationError{
			Field:  field,
			Reason: "must be a valid UUID",
		}
	}

	return id, nil
}

func CoordinatesFrom(value *tripv1.Coordinates, field string) (domain.Coordinates, error) {
	if value == nil {
		return domain.Coordinates{}, &domain.ValidationError{
			Field:  field,
			Reason: "is required",
		}
	}

	return domain.NewCoordinates(value.GetLatitude(), value.GetLongitude()), nil
}

func Time(value *timestamppb.Timestamp, field string) (time.Time, error) {
	if value == nil {
		return time.Time{}, &domain.ValidationError{
			Field:  field,
			Reason: "is required",
		}
	}
	if err := value.CheckValid(); err != nil {
		return time.Time{}, &domain.ValidationError{
			Field:  field,
			Reason: "must be a valid timestamp",
		}
	}

	return value.AsTime(), nil
}

func Trip(t domain.Trip) *tripv1.Trip {
	return &tripv1.Trip{
		Id:             t.ID.String(),
		UserId:         t.UserID.String(),
		DriverId:       t.DriverID.String(),
		StartPoint:     Coordinates(t.StartCoordinates),
		EndPoint:       Coordinates(t.EndCoordinates),
		Price:          t.Price,
		Status:         Status(t.Status),
		StartedAt:      Timestamp(t.StartedAt),
		FinishedAt:     TimestampPtr(t.FinishedAt),
		LastPositionAt: TimestampPtr(t.LastPositionAt),
	}
}

func Position(p domain.Position) *tripv1.Position {
	return &tripv1.Position{
		Id:          p.ID,
		TripId:      p.TripID.String(),
		Coordinates: Coordinates(p.Coordinates),
		RecordedAt:  Timestamp(p.RecordedAt),
	}
}

func Positions(positions []domain.Position) []*tripv1.Position {
	out := make([]*tripv1.Position, 0, len(positions))
	for _, position := range positions {
		out = append(out, Position(position))
	}

	return out
}

func Coordinates(c domain.Coordinates) *tripv1.Coordinates {
	return &tripv1.Coordinates{
		Latitude:  c.Latitude,
		Longitude: c.Longitude,
	}
}

func Status(s domain.Status) tripv1.TripStatus {
	switch s {
	case domain.StatusActive:
		return tripv1.TripStatus_TRIP_STATUS_ACTIVE
	case domain.StatusCompleted:
		return tripv1.TripStatus_TRIP_STATUS_COMPLETED
	default:
		return tripv1.TripStatus_TRIP_STATUS_UNSPECIFIED
	}
}

func Timestamp(t time.Time) *timestamppb.Timestamp {
	if t.IsZero() {
		return nil
	}

	return timestamppb.New(t)
}

func TimestampPtr(t *time.Time) *timestamppb.Timestamp {
	if t == nil {
		return nil
	}

	return Timestamp(*t)
}
