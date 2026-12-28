package create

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
	Save(ctx context.Context, tripID uuid.UUID, coordinates domain.Coordinates, recordedAt time.Time) (domain.Position, error)
}

type Handler struct {
	uc usecase
}

func New(uc usecase) *Handler {
	return &Handler{uc: uc}
}

func (h *Handler) AddPosition(ctx context.Context, req *tripv1.AddPositionRequest) (*tripv1.Position, error) {
	tripID, err := convert.UUID("trip_id", req.GetTripId())
	if err != nil {
		return nil, domainerror.From(ctx, err)
	}

	coordinates, err := convert.CoordinatesFrom(req.GetCoordinates(), "coordinates")
	if err != nil {
		return nil, domainerror.From(ctx, err)
	}

	recordedAt, err := convert.Time(req.GetRecordedAt(), "recorded_at")
	if err != nil {
		return nil, domainerror.From(ctx, err)
	}

	position, err := h.uc.Save(ctx, tripID, coordinates, recordedAt)
	if err != nil {
		return nil, domainerror.From(ctx, err)
	}

	return convert.Position(position), nil
}
