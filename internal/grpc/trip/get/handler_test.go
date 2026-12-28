package get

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
	gotID  uuid.UUID
}

func (f *fakeUseCase) Get(_ context.Context, id uuid.UUID) (domain.Trip, error) {
	f.gotID = id
	return f.result, f.err
}

func TestHandlerGetTrip(t *testing.T) {
	tripID := uuid.NewV7()
	trip := domain.RestoreTrip(
		tripID, uuid.NewV7(), uuid.NewV7(),
		domain.NewCoordinates(59.93, 30.31),
		domain.NewCoordinates(60.01, 30.26),
		1450,
		domain.StatusActive,
		time.Date(2026, 11, 10, 12, 0, 0, 0, time.UTC),
		nil,
		nil,
	)

	tests := []struct {
		name    string
		tripID  string
		result  domain.Trip
		err     error
		wantErr codes.Code
	}{
		{name: "success", tripID: tripID.String(), result: trip},
		{name: "invalid id", tripID: "bad", wantErr: codes.InvalidArgument},
		{name: "not found", tripID: tripID.String(), err: domain.ErrTripNotFound, wantErr: codes.NotFound},
		{name: "internal", tripID: tripID.String(), err: errors.New("db down"), wantErr: codes.Internal},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			uc := &fakeUseCase{result: tt.result, err: tt.err}
			resp, err := New(uc).GetTrip(context.Background(), &tripv1.GetTripRequest{TripId: tt.tripID})
			if status.Code(err) != tt.wantErr {
				t.Fatalf("code = %s, want %s (err %v)", status.Code(err), tt.wantErr, err)
			}
			if tt.wantErr != codes.OK {
				return
			}
			if resp.GetId() != tripID.String() {
				t.Errorf("id = %s, want %s", resp.GetId(), tripID)
			}
			if uc.gotID != tripID {
				t.Errorf("usecase id = %s, want %s", uc.gotID, tripID)
			}
		})
	}
}
