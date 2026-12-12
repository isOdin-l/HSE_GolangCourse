package finish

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
	gotAt  time.Time
}

func (f *fakeUseCase) Finish(_ context.Context, id uuid.UUID, at time.Time) (domain.Trip, error) {
	f.gotID = id
	f.gotAt = at
	return f.result, f.err
}

func TestHandlerFinishTrip(t *testing.T) {
	tripID := uuid.NewV7()
	finishedAt := time.Date(2026, 11, 10, 12, 30, 0, 0, time.UTC)
	trip := domain.RestoreTrip(
		tripID, uuid.NewV7(), uuid.NewV7(),
		domain.NewCoordinates(59.93, 30.31),
		domain.NewCoordinates(60.01, 30.26),
		1450,
		domain.StatusCompleted,
		finishedAt.Add(-30*time.Minute),
		&finishedAt,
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
		{name: "completed", tripID: tripID.String(), err: domain.ErrTripCompleted, wantErr: codes.FailedPrecondition},
		{name: "internal", tripID: tripID.String(), err: errors.New("db down"), wantErr: codes.Internal},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			uc := &fakeUseCase{result: tt.result, err: tt.err}
			resp, err := New(uc).FinishTrip(context.Background(), &tripv1.FinishTripRequest{TripId: tt.tripID})
			if status.Code(err) != tt.wantErr {
				t.Fatalf("code = %s, want %s (err %v)", status.Code(err), tt.wantErr, err)
			}
			if tt.wantErr != codes.OK {
				return
			}
			if resp.GetStatus() != tripv1.TripStatus_TRIP_STATUS_COMPLETED {
				t.Errorf("status = %s, want completed", resp.GetStatus())
			}
			if uc.gotID != tripID {
				t.Errorf("usecase id = %s, want %s", uc.gotID, tripID)
			}
			if uc.gotAt.IsZero() {
				t.Error("finish time is zero")
			}
		})
	}
}
