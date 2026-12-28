package list

import (
	"context"
	"uuid"

	domain "github.com/isOdin-l/HSE_GolangCourse.git/internal/domain/trip"
	tripv1 "github.com/isOdin-l/HSE_GolangCourse.git/internal/generated/trip/v1"
	"github.com/isOdin-l/HSE_GolangCourse.git/internal/grpc/domainerror"
	"github.com/isOdin-l/HSE_GolangCourse.git/internal/grpc/trip/convert"
)

type usecase interface {
	List(ctx context.Context, tripID uuid.UUID, filter domain.PositionFilter) ([]domain.Position, error)
}

type Handler struct {
	uc usecase
}

func New(uc usecase) *Handler {
	return &Handler{uc: uc}
}

func (h *Handler) ListPositions(ctx context.Context, req *tripv1.ListPositionsRequest) (*tripv1.ListPositionsResponse, error) {
	tripID, err := convert.UUID("trip_id", req.GetTripId())
	if err != nil {
		return nil, domainerror.From(ctx, err)
	}

	filter, err := positionFilter(req)
	if err != nil {
		return nil, domainerror.From(ctx, err)
	}

	positions, err := h.uc.List(ctx, tripID, filter)
	if err != nil {
		return nil, domainerror.From(ctx, err)
	}

	return &tripv1.ListPositionsResponse{Positions: convert.Positions(positions)}, nil
}

func positionFilter(req *tripv1.ListPositionsRequest) (domain.PositionFilter, error) {
	filter := domain.PositionFilter{Limit: int(req.GetLimit())}

	if ts := req.GetFrom(); ts != nil {
		from, err := convert.Time(ts, "from")
		if err != nil {
			return domain.PositionFilter{}, err
		}
		filter.From = &from
	}
	if ts := req.GetTo(); ts != nil {
		to, err := convert.Time(ts, "to")
		if err != nil {
			return domain.PositionFilter{}, err
		}
		filter.To = &to
	}

	return filter, nil
}
