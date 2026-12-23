package list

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
	result    []domain.Position
	err       error
	gotID     uuid.UUID
	gotFilter domain.PositionFilter
}

func (f *fakeUseCase) List(_ context.Context, tripID uuid.UUID, filter domain.PositionFilter) ([]domain.Position, error) {
	f.gotID = tripID
	f.gotFilter = filter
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

	afterTo := time.Date(2026, 11, 10, 12, 0, 0, 0, time.UTC)
	beforeFrom := recordedAt.Add(-time.Minute)

	tests := []struct {
		name      string
		tripID    string
		req       *tripv1.ListPositionsRequest
		result    []domain.Position
		err       error
		wantErr   codes.Code
		wantLen   int
		wantFrom  *time.Time
		wantTo    *time.Time
		wantLimit int
	}{
		{
			name:   "success with filters",
			tripID: tripID.String(),
			req: &tripv1.ListPositionsRequest{
				From:  timestamppb.New(beforeFrom),
				To:    timestamppb.New(afterTo),
				Limit: 2,
			},
			result:    positions,
			wantLen:   2,
			wantFrom:  &beforeFrom,
			wantTo:    &afterTo,
			wantLimit: 2,
		},
		{
			name:    "no filters means empty filter",
			tripID:  tripID.String(),
			req:     &tripv1.ListPositionsRequest{},
			result:  []domain.Position{},
			wantLen: 0,
		},
		{
			name:   "from after to is invalid argument",
			tripID: tripID.String(),
			req: &tripv1.ListPositionsRequest{
				From: timestamppb.New(afterTo),
				To:   timestamppb.New(beforeFrom),
			},
			err:     domain.ErrValidation,
			wantErr: codes.InvalidArgument,
		},
		{
			name:    "negative limit is invalid argument",
			tripID:  tripID.String(),
			req:     &tripv1.ListPositionsRequest{Limit: -1},
			err:     domain.ErrValidation,
			wantErr: codes.InvalidArgument,
		},
		{name: "invalid id", tripID: "bad", req: &tripv1.ListPositionsRequest{}, wantErr: codes.InvalidArgument},
		{name: "not found", tripID: tripID.String(), req: &tripv1.ListPositionsRequest{}, err: domain.ErrTripNotFound, wantErr: codes.NotFound},
		{name: "internal", tripID: tripID.String(), req: &tripv1.ListPositionsRequest{}, err: errors.New("db down"), wantErr: codes.Internal},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			request := tt.req
			request.TripId = tt.tripID

			uc := &fakeUseCase{result: tt.result, err: tt.err}
			resp, err := New(uc).ListPositions(context.Background(), request)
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
			if !filterEqual(uc.gotFilter, tt.wantFrom, tt.wantTo, tt.wantLimit) {
				t.Errorf("usecase filter = %+v, want from=%v to=%v limit=%d",
					uc.gotFilter, tt.wantFrom, tt.wantTo, tt.wantLimit)
			}
		})
	}
}

func filterEqual(got domain.PositionFilter, from, to *time.Time, limit int) bool {
	if got.Limit != limit {
		return false
	}
	if (got.From == nil) != (from == nil) || (got.To == nil) != (to == nil) {
		return false
	}
	if from != nil && !got.From.Equal(*from) {
		return false
	}
	if to != nil && !got.To.Equal(*to) {
		return false
	}

	return true
}
