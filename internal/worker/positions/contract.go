package positions

import (
	"context"
	"time"

	"github.com/isOdin-l/HSE_GolangCourse.git/internal/domain/trip"
)

type staleTripsReader interface {
	ListStaleTrips(ctx context.Context, staleAfter time.Duration) ([]trip.StaleTrip, error)
}

type staleMetrics interface {
	StaleCheck(ctx context.Context, result string)
}

type eventLogger interface {
	Warn(ctx context.Context, msg string, args ...any)
	Error(ctx context.Context, msg string, args ...any)
}
