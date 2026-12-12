package list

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
	result []domain.Position
	err    error
	gotID  uuid.UUID
}

func (f *fakeUseCase) List(_ context.Context, tripID uuid.UUID) ([]domain.Position, error) {
	f.gotID = tripID
	return f.result, f.err
}

func TestHandlerListPositions(t *testing.T) {
	tripID := uuid.NewV7()
	recordedAt := time.Date(2026, 11, 10, 12, 0, 0, 0, time.UTC)
	positions := []domain.Position{
		{
			ID:          1,
			TripID:      tripID,
			Coordinates: domain.NewCoordinates(59.93, 30.31),
			RecordedAt:  recordedAt,
		},
		{
			ID:          2,
			TripID:      tripID,
			Coordinates: domain.NewCoordinates(59.94, 30.32),
			RecordedAt:  recordedAt.Add(time.Second),
		},
	}

	tests := []struct {
		name    string
		tripID  string
		result  []domain.Position
		err     error
		wantErr codes.Code
		wantLen int
	}{
		{name: "success", tripID: tripID.String(), result: positions, wantLen: 2},
		{name: "empty", tripID: tripID.String(), result: []domain.Position{}, wantLen: 0},
		{name: "invalid id", tripID: "bad", wantErr: codes.InvalidArgument},
		{name: "not found", tripID: tripID.String(), err: domain.ErrTripNotFound, wantErr: codes.NotFound},
		{name: "internal", tripID: tripID.String(), err: errors.New("db down"), wantErr: codes.Internal},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			uc := &fakeUseCase{result: tt.result, err: tt.err}
			resp, err := New(uc).ListPositions(context.Background(), &tripv1.ListPositionsRequest{TripId: tt.tripID})
			if status.Code(err) != tt.wantErr {
				t.Fatalf("code = %s, want %s (err %v)", status.Code(err), tt.wantErr, err)
			}
			if tt.wantErr != codes.OK {
				return
			}
			if len(resp.GetPositions()) != tt.wantLen {
				t.Errorf("positions = %d, want %d", len(resp.GetPositions()), tt.wantLen)
			}
			if uc.gotID != tripID {
				t.Errorf("usecase id = %s, want %s", uc.gotID, tripID)
			}
		})
	}
}
