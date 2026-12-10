package create

import (
	"context"

	domain "github.com/isOdin-l/HSE_GolangCourse.git/internal/domain/trip"
	tripv1 "github.com/isOdin-l/HSE_GolangCourse.git/internal/generated/trip/v1"
	"github.com/isOdin-l/HSE_GolangCourse.git/internal/grpc/domainerror"
	"github.com/isOdin-l/HSE_GolangCourse.git/internal/grpc/trip/convert"
)

type usecase interface {
	Create(ctx context.Context, t domain.Trip) (domain.Trip, error)
}

type Handler struct {
	uc usecase
}

func New(uc usecase) *Handler {
	return &Handler{uc: uc}
}

func (h *Handler) CreateTrip(ctx context.Context, req *tripv1.CreateTripRequest) (*tripv1.Trip, error) {
	userID, err := convert.UUID("user_id", req.GetUserId())
	if err != nil {
		return nil, domainerror.From(ctx, err)
	}

	driverID, err := convert.UUID("driver_id", req.GetDriverId())
	if err != nil {
		return nil, domainerror.From(ctx, err)
	}

	start, err := convert.CoordinatesFrom(req.GetStartPoint(), "start_point")
	if err != nil {
		return nil, domainerror.From(ctx, err)
	}

	end, err := convert.CoordinatesFrom(req.GetEndPoint(), "end_point")
	if err != nil {
		return nil, domainerror.From(ctx, err)
	}

	trip, err := domain.NewTrip(userID, driverID, start, end, req.GetPrice())
	if err != nil {
		return nil, domainerror.From(ctx, err)
	}

	created, err := h.uc.Create(ctx, trip)
	if err != nil {
		return nil, domainerror.From(ctx, err)
	}

	return convert.Trip(created), nil
}
