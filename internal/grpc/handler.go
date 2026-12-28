package handler

import (
	tripv1 "github.com/isOdin-l/HSE_GolangCourse.git/internal/generated/trip/v1"
	tripCreate "github.com/isOdin-l/HSE_GolangCourse.git/internal/grpc/trip/create"
	tripFinish "github.com/isOdin-l/HSE_GolangCourse.git/internal/grpc/trip/finish"
	tripGet "github.com/isOdin-l/HSE_GolangCourse.git/internal/grpc/trip/get"
	positionCreate "github.com/isOdin-l/HSE_GolangCourse.git/internal/grpc/trip/position/create"
	positionList "github.com/isOdin-l/HSE_GolangCourse.git/internal/grpc/trip/position/list"
)

type (
	TripCreateHandler     = tripCreate.Handler
	TripGetHandler        = tripGet.Handler
	TripFinishHandler     = tripFinish.Handler
	PositionCreateHandler = positionCreate.Handler
	PositionListHandler   = positionList.Handler
)

type unimplemented struct {
	tripv1.UnimplementedTripServiceServer
}

type Service struct {
	unimplemented

	*TripCreateHandler
	*TripGetHandler
	*TripFinishHandler
	*PositionCreateHandler
	*PositionListHandler
}

func New(
	create *tripCreate.Handler,
	get *tripGet.Handler,
	finish *tripFinish.Handler,
	positionAdd *positionCreate.Handler,
	positionList *positionList.Handler,
) *Service {
	return &Service{
		TripCreateHandler:     create,
		TripGetHandler:        get,
		TripFinishHandler:     finish,
		PositionCreateHandler: positionAdd,
		PositionListHandler:   positionList,
	}
}
