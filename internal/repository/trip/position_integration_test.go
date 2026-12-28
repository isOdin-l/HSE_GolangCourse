//go:build integration

package trip

import (
	"context"
	"errors"
	"testing"
	"time"
	"uuid"

	domain "github.com/isOdin-l/HSE_GolangCourse.git/internal/domain/trip"
)

func TestRepositorySavePositionKeepsLatestTimestamp(t *testing.T) {
	repo, db, txManager := newRepository(t)

	tripID := uuid.NewV7()
	created := testTrip(tripID, uuid.NewV7(), uuid.NewV7())
	cleanupTrip(t, db, tripID)

	if err := repo.Save(context.Background(), created); err != nil {
		t.Fatalf("Save trip: %v", err)
	}

	newer := time.Date(2026, 11, 30, 12, 0, 10, 0, time.UTC)
	older := newer.Add(-time.Minute)

	err := txManager.Do(context.Background(), func(ctx context.Context) error {
		position, err := repo.SavePosition(ctx, domain.Position{
			TripID:      tripID,
			Coordinates: domain.NewCoordinates(59.935, 30.335),
			RecordedAt:  newer,
		})
		if err != nil {
			return err
		}
		if position.ID == 0 {
			return errors.New("position ID is zero")
		}
		if err := repo.TouchLastPosition(ctx, tripID, newer); err != nil {
			return err
		}

		if _, err := repo.SavePosition(ctx, domain.Position{
			TripID:      tripID,
			Coordinates: domain.NewCoordinates(59.936, 30.336),
			RecordedAt:  older,
		}); err != nil {
			return err
		}

		return repo.TouchLastPosition(ctx, tripID, older)
	})
	if err != nil {
		t.Fatalf("save positions in transaction: %v", err)
	}

	var lastPositionAt *time.Time
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := db.QueryRow(ctx, "SELECT last_position_at FROM trips WHERE id = $1", tripID).Scan(&lastPositionAt); err != nil {
		t.Fatalf("select last_position_at: %v", err)
	}
	if lastPositionAt == nil || !lastPositionAt.Equal(newer) {
		t.Fatalf("last_position_at = %v, want %v", lastPositionAt, newer)
	}

	positions, err := repo.ListPositions(context.Background(), tripID, domain.PositionFilter{})
	if err != nil {
		t.Fatalf("ListPositions: %v", err)
	}
	if len(positions) != 2 {
		t.Fatalf("positions count = %d, want 2", len(positions))
	}
	if !positions[0].RecordedAt.Equal(older) || !positions[1].RecordedAt.Equal(newer) {
		t.Errorf("positions order = [%v, %v], want [%v, %v]",
			positions[0].RecordedAt, positions[1].RecordedAt, older, newer)
	}
}

func TestRepositoryListPositionsFilters(t *testing.T) {
	repo, db, _ := newRepository(t)

	tripID := uuid.NewV7()
	created := testTrip(tripID, uuid.NewV7(), uuid.NewV7())
	cleanupTrip(t, db, tripID)

	if err := repo.Save(context.Background(), created); err != nil {
		t.Fatalf("Save trip: %v", err)
	}

	base := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	minute := time.Minute
	timestamps := []time.Time{base, base.Add(minute), base.Add(2 * minute)}
	for i, recordedAt := range timestamps {
		if _, err := repo.SavePosition(context.Background(), domain.Position{
			TripID:      tripID,
			Coordinates: domain.NewCoordinates(59.93+float64(i)/1000, 30.31),
			RecordedAt:  recordedAt,
		}); err != nil {
			t.Fatalf("SavePosition %d: %v", i, err)
		}
	}

	times := func(positions []domain.Position) []time.Time {
		got := make([]time.Time, 0, len(positions))
		for _, position := range positions {
			got = append(got, position.RecordedAt)
		}

		return got
	}
	list := func(t *testing.T, filter domain.PositionFilter) []time.Time {
		t.Helper()

		positions, err := repo.ListPositions(context.Background(), tripID, filter)
		if err != nil {
			t.Fatalf("ListPositions(%+v): %v", filter, err)
		}

		return times(positions)
	}

	tests := []struct {
		name   string
		filter domain.PositionFilter
		want   []time.Time
	}{
		{
			name:   "empty filter returns the whole route",
			filter: domain.PositionFilter{},
			want:   timestamps,
		},
		{
			name:   "from bound is inclusive",
			filter: domain.PositionFilter{From: &base},
			want:   timestamps,
		},
		{
			name:   "from cuts earlier positions",
			filter: domain.PositionFilter{From: &timestamps[1]},
			want:   timestamps[1:],
		},
		{
			name:   "to bound is inclusive",
			filter: domain.PositionFilter{To: &timestamps[1]},
			want:   timestamps[:2],
		},
		{
			name:   "from and to meet at a single point",
			filter: domain.PositionFilter{From: &timestamps[1], To: &timestamps[1]},
			want:   timestamps[1:2],
		},
		{
			name:   "limit keeps earliest positions",
			filter: domain.PositionFilter{From: &base, To: &timestamps[2], Limit: 2},
			want:   timestamps[:2],
		},
		{
			name: "range outside data returns nothing",
			filter: func() domain.PositionFilter {
				far := base.Add(time.Hour)
				return domain.PositionFilter{From: &far}
			}(),
			want: nil,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := list(t, tt.filter)
			if len(got) != len(tt.want) {
				t.Fatalf("positions = %v, want %v", got, tt.want)
			}
			for i := range got {
				if !got[i].Equal(tt.want[i]) {
					t.Errorf("positions[%d] = %v, want %v", i, got[i], tt.want[i])
				}
			}
		})
	}
}

func TestRepositorySavePositionRollsBackWithTransaction(t *testing.T) {
	repo, db, txManager := newRepository(t)

	tripID := uuid.NewV7()
	created := testTrip(tripID, uuid.NewV7(), uuid.NewV7())
	cleanupTrip(t, db, tripID)

	if err := repo.Save(context.Background(), created); err != nil {
		t.Fatalf("Save trip: %v", err)
	}

	recordedAt := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	wantErr := errors.New("business failure")
	err := txManager.Do(context.Background(), func(ctx context.Context) error {
		if _, err := repo.SavePosition(ctx, domain.Position{
			TripID:      tripID,
			Coordinates: domain.NewCoordinates(59.935, 30.335),
			RecordedAt:  recordedAt,
		}); err != nil {
			return err
		}
		if err := repo.TouchLastPosition(ctx, tripID, recordedAt); err != nil {
			return err
		}
		return wantErr
	})
	if !errors.Is(err, wantErr) {
		t.Fatalf("Do error = %v, want %v", err, wantErr)
	}

	var positions int
	var lastPositionAt *time.Time
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := db.QueryRow(ctx, "SELECT count(*) FROM trip_positions WHERE trip_id = $1", tripID).Scan(&positions); err != nil {
		t.Fatalf("count positions: %v", err)
	}
	if positions != 0 {
		t.Errorf("positions count = %d, want 0", positions)
	}
	if err := db.QueryRow(ctx, "SELECT last_position_at FROM trips WHERE id = $1", tripID).Scan(&lastPositionAt); err != nil {
		t.Fatalf("select last_position_at: %v", err)
	}
	if lastPositionAt != nil {
		t.Errorf("last_position_at = %v, want NULL", lastPositionAt)
	}
}
