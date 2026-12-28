package finish

import (
	"context"
	"time"
	"uuid"

	domain "github.com/isOdin-l/HSE_GolangCourse.git/internal/domain/trip"
	tripv1 "github.com/isOdin-l/HSE_GolangCourse.git/internal/generated/trip/v1"
	"github.com/isOdin-l/HSE_GolangCourse.git/internal/grpc/domainerror"
	"github.com/isOdin-l/HSE_GolangCourse.git/internal/grpc/trip/convert"
)

type usecase interface {
	Finish(ctx context.Context, id uuid.UUID, at time.Time) (domain.Trip, error)
}

type Handler struct {
	uc usecase
}

func New(uc usecase) *Handler {
	return &Handler{uc: uc}
}

func (h *Handler) FinishTrip(ctx context.Context, req *tripv1.FinishTripRequest) (*tripv1.Trip, error) {
	id, err := convert.UUID("trip_id", req.GetTripId())
	if err != nil {
		return nil, domainerror.From(ctx, err)
	}

	trip, err := h.uc.Finish(ctx, id, time.Now().UTC())
	if err != nil {
		return nil, domainerror.From(ctx, err)
	}

	return convert.Trip(trip), nil
}
