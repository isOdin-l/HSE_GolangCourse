package create

import (
	"context"

	domain "github.com/isOdin-l/HSE_GolangCourse.git/internal/domain/trip"
)

type UseCase struct {
	repo    repository
	tx      txManager
	metrics tripMetrics
	log     eventLogger
}

func New(repo repository, tx txManager, metrics tripMetrics, log eventLogger) *UseCase {
	return &UseCase{repo: repo, tx: tx, metrics: metrics, log: log}
}

func (uc *UseCase) Create(ctx context.Context, trip domain.Trip) (domain.Trip, error) {
	err := uc.tx.Do(ctx, func(ctx context.Context) error {
		return uc.save(ctx, trip)
	})

	if err == nil {
		uc.metrics.TripCreated(ctx)
		uc.log.Info(ctx, "trip created", "trip_id", trip.ID)
	}

	return trip, err
}

func (uc *UseCase) CreateFromCommand(
	ctx context.Context,
	command CreateTripCommand,
) (domain.Trip, bool, error) {
	trip, err := command.newTrip()
	if err != nil {
		return domain.Trip{}, false, err
	}

	duplicate := false

	err = uc.tx.Do(ctx, func(ctx context.Context) error {
		inserted, err := uc.repo.MarkCommandProcessed(ctx, command.CommandID, trip.ID)
		if err != nil {
			return err
		}
		if !inserted {
			duplicate = true
			return nil
		}

		return uc.save(ctx, trip)
	})
	if err != nil {
		return domain.Trip{}, false, err
	}
	if duplicate {
		return domain.Trip{}, true, nil
	}

	uc.metrics.TripCreated(ctx)
	uc.log.Info(ctx, "trip created from command",
		"trip_id", trip.ID,
		"command_id", command.CommandID,
	)

	return trip, false, nil
}

func (uc *UseCase) save(ctx context.Context, trip domain.Trip) error {
	if err := uc.repo.Save(ctx, trip); err != nil {
		return err
	}

	return uc.repo.SaveStatusChange(ctx, domain.StatusEvent{
		TripID: trip.ID,
		To:     trip.Status,
		Reason: "trip created",
	})
}
