package jobs

import (
	"context"
	"errors"
	"fmt"
	"time"

	"dota-doggo/internal/domain"
	"dota-doggo/internal/store/postgres"
)

type RankAPI interface {
	RankHistory(context.Context, int64) ([]domain.RankPoint, error)
}

func (w *Worker) syncRanks(ctx context.Context, now time.Time) error {
	repo := postgres.New(w.Pool)
	due, err := repo.RankSyncDue(ctx, now)
	if err != nil {
		return err
	}
	// Give match polling and report delivery time to run even during backfill.
	budget, stop := context.WithTimeout(ctx, 30*time.Second)
	defer stop()
	var failures []error
	for _, player := range due {
		if budget.Err() != nil {
			break
		}
		if err := w.check(ctx); err != nil {
			return errors.Join(append(failures, err)...)
		}
		if err := repo.StartRankSync(budget, player.ID, w.now()); err != nil {
			return errors.Join(append(failures, err)...)
		}
		request, cancel := context.WithTimeout(budget, 15*time.Second)
		points, err := w.Ranks.RankHistory(request, player.AccountID)
		cancel()
		if err == nil {
			err = repo.SaveRankHistory(budget, player.ID, w.now(), points)
		}
		if err != nil {
			failures = append(failures, fmt.Errorf("player %d: %w", player.AccountID, err))
		}
	}
	return errors.Join(failures...)
}
