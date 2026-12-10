package create

import (
	"context"
	"errors"
	"testing"
	"time"
	"uuid"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"

	domain "github.com/isOdin-l/HSE_GolangCourse.git/internal/domain/trip"
	tripv1 "github.com/isOdin-l/HSE_GolangCourse.git/internal/generated/trip/v1"
)

type fakeUseCase struct {
	result domain.Position
	err    error
	gotID  uuid.UUID
	gotAt  time.Time
	gotPos domain.Coordinates
}

func (f *fakeUseCase) Save(
	_ context.Context,
	tripID uuid.UUID,
	coordinates domain.Coordinates,
	recordedAt time.Time,
) (domain.Position, error) {
	f.gotID = tripID
	f.gotPos = coordinates
	f.gotAt = recordedAt
	return f.result, f.err
}

func TestHandlerAddPosition(t *testing.T) {
	tripID := uuid.NewV7()
	recordedAt := time.Date(2026, 11, 10, 12, 0, 0, 0, time.UTC)
	position := domain.Position{
		ID:          7,
		TripID:      tripID,
		Coordinates: domain.NewCoordinates(59.93, 30.31),
		RecordedAt:  recordedAt,
	}

	tests := []struct {
		name    string
		req     *tripv1.AddPositionRequest
		result  domain.Position
		err     error
		wantErr codes.Code
	}{
		{
			name: "success",
			req: &tripv1.AddPositionRequest{
				TripId:      tripID.String(),
				Coordinates: &tripv1.Coordinates{Latitude: 59.93, Longitude: 30.31},
				RecordedAt:  timestamppb.New(recordedAt),
			},
			result: position,
		},
		{
			name: "invalid id",
			req: &tripv1.AddPositionRequest{
				TripId:      "bad",
				Coordinates: &tripv1.Coordinates{},
				RecordedAt:  timestamppb.New(recordedAt),
			},
			wantErr: codes.InvalidArgument,
		},
		{
			name: "missing coordinates",
			req: &tripv1.AddPositionRequest{
				TripId:     tripID.String(),
				RecordedAt: timestamppb.New(recordedAt),
			},
			wantErr: codes.InvalidArgument,
		},
		{
			name: "missing recorded_at",
			req: &tripv1.AddPositionRequest{
				TripId:      tripID.String(),
				Coordinates: &tripv1.Coordinates{},
			},
			wantErr: codes.InvalidArgument,
		},
		{
			name: "not found",
			req: &tripv1.AddPositionRequest{
				TripId:      tripID.String(),
				Coordinates: &tripv1.Coordinates{Latitude: 59.93, Longitude: 30.31},
				RecordedAt:  timestamppb.New(recordedAt),
			},
			err:     domain.ErrTripNotFound,
			wantErr: codes.NotFound,
		},
		{
			name: "completed",
			req: &tripv1.AddPositionRequest{
				TripId:      tripID.String(),
				Coordinates: &tripv1.Coordinates{Latitude: 59.93, Longitude: 30.31},
				RecordedAt:  timestamppb.New(recordedAt),
			},
			err:     domain.ErrTripCompleted,
			wantErr: codes.FailedPrecondition,
		},
		{
			name: "internal",
			req: &tripv1.AddPositionRequest{
				TripId:      tripID.String(),
				Coordinates: &tripv1.Coordinates{Latitude: 59.93, Longitude: 30.31},
				RecordedAt:  timestamppb.New(recordedAt),
			},
			err:     errors.New("db down"),
			wantErr: codes.Internal,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			uc := &fakeUseCase{result: tt.result, err: tt.err}
			resp, err := New(uc).AddPosition(context.Background(), tt.req)
			if status.Code(err) != tt.wantErr {
				t.Fatalf("code = %s, want %s (err %v)", status.Code(err), tt.wantErr, err)
			}
			if tt.wantErr != codes.OK {
				return
			}
			if resp.GetId() != 7 || resp.GetTripId() != tripID.String() {
				t.Errorf("position = %+v", resp)
			}
			if uc.gotID != tripID {
				t.Errorf("usecase id = %s, want %s", uc.gotID, tripID)
			}
			if !uc.gotAt.Equal(recordedAt) {
				t.Errorf("recorded_at = %s, want %s", uc.gotAt, recordedAt)
			}
			if uc.gotPos.Latitude != 59.93 || uc.gotPos.Longitude != 30.31 {
				t.Errorf("coordinates = %+v", uc.gotPos)
			}
		})
	}
}
