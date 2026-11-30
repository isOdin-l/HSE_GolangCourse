package trip

import (
	"context"
	"time"

	domain "github.com/isOdin-l/HSE_GolangCourse.git/internal/domain/trip"
)

func (r *Repository) ListStaleTrips(ctx context.Context, staleAfter time.Duration) ([]domain.StaleTrip, error) {
	return r.queries.ListStaleTrips(ctx, staleAfter)
}
