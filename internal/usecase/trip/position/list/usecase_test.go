package list

import (
	"context"
	"errors"
	"testing"
	"time"
	"uuid"

	"go.uber.org/mock/gomock"

	domain "github.com/isOdin-l/HSE_GolangCourse.git/internal/domain/trip"
)

func TestUseCaseList(t *testing.T) {
	tripID := uuid.NewV7()
	position := domain.Position{
		ID:          1,
		TripID:      tripID,
		Coordinates: domain.NewCoordinates(59.93, 30.31),
		RecordedAt:  time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC),
	}

	t.Run("returns positions for existing trip", func(t *testing.T) {
		ctrl := gomock.NewController(t)
		repo := NewMockrepository(ctrl)
		repo.EXPECT().Get(gomock.Any(), tripID).Return(domain.Trip{}, nil)
		repo.EXPECT().ListPositions(gomock.Any(), tripID, domain.PositionFilter{}).Return([]domain.Position{position}, nil)

		positions, err := New(repo).List(context.Background(), tripID, domain.PositionFilter{})
		if err != nil {
			t.Fatalf("List: %v", err)
		}
		if len(positions) != 1 || positions[0].ID != position.ID {
			t.Errorf("positions = %+v, want %+v", positions, []domain.Position{position})
		}
	})

	t.Run("passes filter to repository", func(t *testing.T) {
		ctrl := gomock.NewController(t)
		repo := NewMockrepository(ctrl)

		from := time.Date(2026, 11, 30, 10, 0, 0, 0, time.UTC)
		to := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
		filter := domain.PositionFilter{From: &from, To: &to, Limit: 5}

		repo.EXPECT().Get(gomock.Any(), tripID).Return(domain.Trip{}, nil)
		repo.EXPECT().ListPositions(gomock.Any(), tripID, filter).Return([]domain.Position{position}, nil)

		positions, err := New(repo).List(context.Background(), tripID, filter)
		if err != nil {
			t.Fatalf("List: %v", err)
		}
		if len(positions) != 1 {
			t.Errorf("positions = %d, want 1", len(positions))
		}
	})

	t.Run("rejects from after to without touching repository", func(t *testing.T) {
		ctrl := gomock.NewController(t)
		repo := NewMockrepository(ctrl)

		from := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
		to := time.Date(2026, 11, 30, 10, 0, 0, 0, time.UTC)
		filter := domain.PositionFilter{From: &from, To: &to}

		if _, err := New(repo).List(context.Background(), tripID, filter); !errors.Is(err, domain.ErrValidation) {
			t.Fatalf("List error = %v, want ErrValidation", err)
		}
	})

	t.Run("rejects negative limit without touching repository", func(t *testing.T) {
		ctrl := gomock.NewController(t)
		repo := NewMockrepository(ctrl)

		filter := domain.PositionFilter{Limit: -1}

		if _, err := New(repo).List(context.Background(), tripID, filter); !errors.Is(err, domain.ErrValidation) {
			t.Fatalf("List error = %v, want ErrValidation", err)
		}
	})

	t.Run("propagates trip not found", func(t *testing.T) {
		ctrl := gomock.NewController(t)
		repo := NewMockrepository(ctrl)
		repo.EXPECT().Get(gomock.Any(), tripID).Return(domain.Trip{}, domain.ErrTripNotFound)

		if _, err := New(repo).List(context.Background(), tripID, domain.PositionFilter{}); !errors.Is(err, domain.ErrTripNotFound) {
			t.Fatalf("List error = %v, want ErrTripNotFound", err)
		}
	})
}
