package create

import (
	"time"
	"uuid"

	domain "github.com/isOdin-l/HSE_GolangCourse.git/internal/domain/trip"
)

type CreateTripCommand struct {
	CommandID        uuid.UUID
	UserID           uuid.UUID
	DriverID         uuid.UUID
	StartCoordinates domain.Coordinates
	EndCoordinates   domain.Coordinates
	Price            int64
	IssuedAt         time.Time
}

func (c CreateTripCommand) newTrip() (domain.Trip, error) {
	if c.CommandID == uuid.Nil() {
		return domain.Trip{}, &domain.ValidationError{
			Field:  "command_id",
			Reason: "must not be empty",
		}
	}
	if c.IssuedAt.IsZero() {
		return domain.Trip{}, &domain.ValidationError{
			Field:  "issued_at",
			Reason: "must not be empty",
		}
	}

	return domain.NewTrip(c.UserID, c.DriverID, c.StartCoordinates, c.EndCoordinates, c.Price)
}
