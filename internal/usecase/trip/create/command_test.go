package create

import (
	"context"
	"errors"
	"testing"
	"time"
	"uuid"

	"go.uber.org/mock/gomock"

	domain "github.com/isOdin-l/HSE_GolangCourse.git/internal/domain/trip"
)

func testCommand() CreateTripCommand {
	return CreateTripCommand{
		CommandID:        uuid.NewV7(),
		UserID:           uuid.NewV7(),
		DriverID:         uuid.NewV7(),
		StartCoordinates: domain.NewCoordinates(59.93, 30.31),
		EndCoordinates:   domain.NewCoordinates(60.01, 30.26),
		Price:            1450,
		IssuedAt:         time.Date(2026, 8, 24, 12, 0, 0, 0, time.UTC),
	}
}

func TestUseCaseCreateFromCommand(t *testing.T) {
	delegateInTx := func(ctx context.Context, fn func(ctx context.Context) error) error {
		return fn(ctx)
	}

	storageErr := errors.New("storage failed")
	commandErr := errors.New("command storage failed")

	t.Run("creates trip and marks command processed in one transaction", func(t *testing.T) {
		ctrl := gomock.NewController(t)
		repo := NewMockrepository(ctrl)
		tx := NewMocktxManager(ctrl)
		metrics := NewMocktripMetrics(ctrl)
		logger := NewMockeventLogger(ctrl)
		command := testCommand()

		var saved domain.Trip

		tx.EXPECT().Do(gomock.Any(), gomock.Any()).DoAndReturn(delegateInTx)
		repo.EXPECT().
			MarkCommandProcessed(gomock.Any(), command.CommandID, gomock.Any()).
			DoAndReturn(func(_ context.Context, _, tripID uuid.UUID) (bool, error) {
				if tripID == uuid.Nil() {
					t.Error("trip_id is empty")
				}
				return true, nil
			})
		repo.EXPECT().Save(gomock.Any(), gomock.Any()).DoAndReturn(
			func(_ context.Context, trip domain.Trip) error {
				saved = trip
				return nil
			},
		)
		repo.EXPECT().SaveStatusChange(gomock.Any(), gomock.Any()).Return(nil)
		metrics.EXPECT().TripCreated(gomock.Any()).Times(1)
		logger.EXPECT().Info(gomock.Any(), "trip created from command", gomock.Any()).Times(1)

		uc := New(repo, tx, metrics, logger)

		trip, duplicate, err := uc.CreateFromCommand(context.Background(), command)
		if err != nil {
			t.Fatalf("CreateFromCommand error = %v, want nil", err)
		}
		if duplicate {
			t.Fatal("duplicate = true, want false")
		}
		if trip != saved {
			t.Errorf("returned trip = %+v, want saved %+v", trip, saved)
		}
		if trip.UserID != command.UserID || trip.DriverID != command.DriverID {
			t.Errorf("trip participants = %q/%q, want %q/%q", trip.UserID, trip.DriverID, command.UserID, command.DriverID)
		}
	})

	t.Run("duplicate command does not create second trip", func(t *testing.T) {
		ctrl := gomock.NewController(t)
		repo := NewMockrepository(ctrl)
		tx := NewMocktxManager(ctrl)
		metrics := NewMocktripMetrics(ctrl)
		logger := NewMockeventLogger(ctrl)
		command := testCommand()

		tx.EXPECT().Do(gomock.Any(), gomock.Any()).DoAndReturn(delegateInTx)
		repo.EXPECT().
			MarkCommandProcessed(gomock.Any(), command.CommandID, gomock.Any()).
			Return(false, nil)

		uc := New(repo, tx, metrics, logger)

		trip, duplicate, err := uc.CreateFromCommand(context.Background(), command)
		if err != nil {
			t.Fatalf("CreateFromCommand error = %v, want nil", err)
		}
		if !duplicate {
			t.Fatal("duplicate = false, want true")
		}
		if trip != (domain.Trip{}) {
			t.Errorf("trip = %+v, want zero value", trip)
		}
	})

	t.Run("invalid command is rejected before transaction", func(t *testing.T) {
		ctrl := gomock.NewController(t)
		repo := NewMockrepository(ctrl)
		tx := NewMocktxManager(ctrl)
		metrics := NewMocktripMetrics(ctrl)
		logger := NewMockeventLogger(ctrl)
		command := testCommand()
		command.CommandID = uuid.Nil()

		uc := New(repo, tx, metrics, logger)

		_, duplicate, err := uc.CreateFromCommand(context.Background(), command)
		if !errors.Is(err, domain.ErrValidation) {
			t.Fatalf("error = %v, want ErrValidation", err)
		}
		if duplicate {
			t.Fatal("duplicate = true, want false")
		}
	})

	t.Run("processed command storage error propagates", func(t *testing.T) {
		ctrl := gomock.NewController(t)
		repo := NewMockrepository(ctrl)
		tx := NewMocktxManager(ctrl)
		metrics := NewMocktripMetrics(ctrl)
		logger := NewMockeventLogger(ctrl)
		command := testCommand()

		tx.EXPECT().Do(gomock.Any(), gomock.Any()).DoAndReturn(delegateInTx)
		repo.EXPECT().
			MarkCommandProcessed(gomock.Any(), command.CommandID, gomock.Any()).
			Return(false, commandErr)

		uc := New(repo, tx, metrics, logger)

		_, _, err := uc.CreateFromCommand(context.Background(), command)
		if !errors.Is(err, commandErr) {
			t.Fatalf("error = %v, want %v", err, commandErr)
		}
	})

	t.Run("trip storage error propagates after mark", func(t *testing.T) {
		ctrl := gomock.NewController(t)
		repo := NewMockrepository(ctrl)
		tx := NewMocktxManager(ctrl)
		metrics := NewMocktripMetrics(ctrl)
		logger := NewMockeventLogger(ctrl)
		command := testCommand()

		tx.EXPECT().Do(gomock.Any(), gomock.Any()).DoAndReturn(delegateInTx)
		repo.EXPECT().
			MarkCommandProcessed(gomock.Any(), command.CommandID, gomock.Any()).
			Return(true, nil)
		repo.EXPECT().Save(gomock.Any(), gomock.Any()).Return(storageErr)

		uc := New(repo, tx, metrics, logger)

		_, _, err := uc.CreateFromCommand(context.Background(), command)
		if !errors.Is(err, storageErr) {
			t.Fatalf("error = %v, want %v", err, storageErr)
		}
	})
}
