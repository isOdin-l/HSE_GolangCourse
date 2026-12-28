package create

import (
	"context"
	"errors"
	"testing"
	"time"
	"uuid"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	domain "github.com/isOdin-l/HSE_GolangCourse.git/internal/domain/trip"
	tripv1 "github.com/isOdin-l/HSE_GolangCourse.git/internal/generated/trip/v1"
)

type fakeUseCase struct {
	result domain.Trip
	err    error
	got    domain.Trip
}

func (f *fakeUseCase) Create(_ context.Context, t domain.Trip) (domain.Trip, error) {
	f.got = t
	return f.result, f.err
}

func validRequest() *tripv1.CreateTripRequest {
	return &tripv1.CreateTripRequest{
		UserId:     uuid.NewV7().String(),
		DriverId:   uuid.NewV7().String(),
		StartPoint: &tripv1.Coordinates{Latitude: 59.93, Longitude: 30.31},
		EndPoint:   &tripv1.Coordinates{Latitude: 60.01, Longitude: 30.26},
		Price:      1450,
	}
}

func TestHandlerCreateTrip(t *testing.T) {
	tripID := uuid.NewV7()

	tests := []struct {
		name    string
		mutate  func(*tripv1.CreateTripRequest)
		result  domain.Trip
		err     error
		wantErr codes.Code
	}{
		{
			name: "success",
			result: domain.RestoreTrip(
				tripID, uuid.NewV7(), uuid.NewV7(),
				domain.NewCoordinates(59.93, 30.31),
				domain.NewCoordinates(60.01, 30.26),
				1450,
				domain.StatusActive,
				time.Date(2026, 11, 10, 12, 0, 0, 0, time.UTC),
				nil,
				nil,
			),
		},
		{
			name:    "invalid user id",
			mutate:  func(r *tripv1.CreateTripRequest) { r.UserId = "bad" },
			wantErr: codes.InvalidArgument,
		},
		{
			name:    "missing start point",
			mutate:  func(r *tripv1.CreateTripRequest) { r.StartPoint = nil },
			wantErr: codes.InvalidArgument,
		},
		{
			name:    "negative price",
			mutate:  func(r *tripv1.CreateTripRequest) { r.Price = -1 },
			wantErr: codes.InvalidArgument,
		},
		{
			name:    "driver busy",
			err:     domain.ErrDriverBusy,
			wantErr: codes.AlreadyExists,
		},
		{
			name:    "internal",
			err:     errors.New("db down"),
			wantErr: codes.Internal,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := validRequest()
			if tt.mutate != nil {
				tt.mutate(req)
			}

			uc := &fakeUseCase{result: tt.result, err: tt.err}
			resp, err := New(uc).CreateTrip(context.Background(), req)
			if status.Code(err) != tt.wantErr {
				t.Fatalf("code = %s, want %s (err %v)", status.Code(err), tt.wantErr, err)
			}
			if tt.wantErr != codes.OK {
				return
			}
			if resp.GetId() != tripID.String() {
				t.Errorf("id = %s, want %s", resp.GetId(), tripID)
			}
			if uc.got.Price != 1450 {
				t.Errorf("usecase price = %d, want 1450", uc.got.Price)
			}
		})
	}
}
