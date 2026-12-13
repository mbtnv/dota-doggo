// Package jobs contains the worker's serial polling and reporting tasks.
package jobs

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"dota-doggo/internal/domain"
	"dota-doggo/internal/format"
	"dota-doggo/internal/logging"
	"dota-doggo/internal/opendota"
	"dota-doggo/internal/store/postgres"
	"github.com/jackc/pgx/v5/pgxpool"
)

var ErrLockLost = errors.New("worker lock lost")

type RecentAPI interface {
	RecentMatches(context.Context, int64) ([]opendota.MatchData, error)
}
type Sender interface {
	SendMessageParts(context.Context, domain.Topic, []string) ([]int64, error)
}
type Worker struct {
	Pool      *pgxpool.Pool
	API       RecentAPI
	Ranks     RankAPI
	Sender    Sender
	Formatter format.Formatter
	Now       func() time.Time
	Log       *slog.Logger
	Secrets   []string
	// Check verifies ownership of the dedicated worker session before sends.
	Check func(context.Context) error
}

func (w *Worker) now() time.Time {
	if w.Now != nil {
		return w.Now().UTC()
	}
	return time.Now().UTC()
}
func (w *Worker) check(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if w.Check != nil {
		return w.Check(ctx)
	}
	return nil
}
func playerIDs(players []domain.Player) []int64 {
	out := make([]int64, len(players))
	for i, p := range players {
		out[i] = p.ID
	}
	return out
}

func (w *Worker) PollOnce(ctx context.Context) error {
	_, err := w.pollOnce(ctx)
	return err
}

type recentResult struct {
	matches []domain.Match
	err     error
}

func (w *Worker) fetchRecent(ctx context.Context, player domain.Player) ([]domain.Match, error) {
	apiCtx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	recent, err := w.API.RecentMatches(apiCtx, player.AccountID)
	if err != nil {
		return nil, err
	}
	matches := make([]domain.Match, 0, len(recent))
	for _, data := range recent {
		m, err := data.Snapshot(player.ID)
		if err != nil {
			// Advancing past a malformed older match would hide it on recovery.
			return nil, err
		}
		matches = append(matches, m)
	}
	return domain.NewMatches(matches, nil), nil
}

// Outcomes are per topic: a failed poll must not seal its report periods.
func (w *Worker) pollOnce(ctx context.Context) (map[int64]bool, error) {
	outcomes := map[int64]bool{}
	repo := postgres.New(w.Pool)
	topics, err := repo.Topics(ctx)
	if err != nil {
		return outcomes, err
	}
	constants, err := repo.Constants(ctx)
	if err != nil {
		return outcomes, err
	}
	// A player has one account across all topics. Share the immutable result
	// (including errors and empty responses) only for this pass.
	recent := make(map[int64]recentResult)
	var failures []error
	for _, topic := range topics {
		if err := w.check(ctx); err != nil {
			return outcomes, errors.Join(append(failures, err)...)
		}
		if topic.Paused {
			continue
		}
		started := w.now()
		if err := repo.MarkStarted(ctx, topic.ID, started); err != nil {
			failures = append(failures, err)
			continue
		}
		err := w.pollTopic(ctx, topic, constants, recent)
		var message *string
		if err != nil {
			text := logging.Redact(err.Error(), w.Secrets...)
			message = &text
			failures = append(failures, fmt.Errorf("topic %d: %w", topic.ID, err))
		}
		// Persist cancellation/failure status even when the request scope ended.
		finishCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		finishErr := repo.MarkFinished(finishCtx, topic.ID, started, w.now(), message)
		cancel()
		outcomes[topic.ID] = err == nil && finishErr == nil
		if finishErr != nil {
			failures = append(failures, finishErr)
		}
	}
	return outcomes, errors.Join(failures...)
}

func (w *Worker) pollTopic(ctx context.Context, topic domain.Topic, constants domain.Constants, recent map[int64]recentResult) error {
	repo := postgres.New(w.Pool)
	players, err := repo.Players(ctx, topic.ID)
	if err != nil {
		return err
	}
	polled := make(map[int64]bool, len(players))
	var failures []error
	for _, player := range players {
		if err := w.check(ctx); err != nil {
			return errors.Join(append(failures, err)...)
		}
		result, ok := recent[player.ID]
		if !ok {
			result.matches, result.err = w.fetchRecent(ctx, player)
			recent[player.ID] = result
		}
		if result.err != nil {
			failures = append(failures, fmt.Errorf("player %d: %w", player.AccountID, result.err))
			continue
		}
		polled[player.ID] = true
	}
	order, err := w.savePoll(ctx, topic.ID, recent, polled)
	if err != nil {
		return errors.Join(append(failures, err)...)
	}
	for _, id := range order {
		if err := w.deliverMatch(ctx, topic.ID, id, polled, constants); err != nil {
			return errors.Join(append(failures, err)...)
		}
	}
	return errors.Join(failures...)
}

// savePoll rechecks tracked players and cursors under the topic lock. A
// concurrent resync may have advanced a cursor during the OpenDota request.
// Initializing a cursor excludes that player from delivery for this topic only.
func (w *Worker) savePoll(ctx context.Context, topicID int64, recent map[int64]recentResult, polled map[int64]bool) ([]int64, error) {
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	var order []int64
	err := postgres.WithinTopic(ctx, w.Pool, topicID, func(tx *postgres.Store, current domain.Topic) error {
		if current.Paused {
			return nil
		}
		players, err := tx.Players(ctx, current.ID)
		if err != nil {
			return err
		}
		var loadedIDs []int64
		for _, player := range players {
			if !polled[player.ID] {
				continue
			}
			matches := recent[player.ID].matches
			if _, err := tx.SaveMatches(ctx, matches); err != nil {
				return err
			}
			if player.LastSeenMatchID != nil {
				loadedIDs = append(loadedIDs, player.ID)
				continue
			}
			delete(polled, player.ID)
			if len(matches) > 0 {
				if err := tx.AdvanceCursor(ctx, current.ID, player.ID, matches[len(matches)-1].ID); err != nil {
					return err
				}
			}
		}
		order, err = tx.PendingMatchIDs(ctx, current.ID, loadedIDs)
		if err != nil {
			return err
		}
		return w.check(ctx)
	})
	return order, err
}

func (w *Worker) ReportsOnce(ctx context.Context, period domain.Period) error {
	return w.reportsOnce(ctx, period, w.now(), nil)
}

func (w *Worker) reportsOnce(ctx context.Context, period domain.Period, now time.Time, outcomes map[int64]bool) error {
	// Annual summaries are part of December's delivery, never a second job.
	if !period.Valid() || period == domain.Year {
		return errors.New("invalid report period")
	}
	repo := postgres.New(w.Pool)
	topics, err := repo.Topics(ctx)
	if err != nil {
		return err
	}
	constants, err := repo.Constants(ctx)
	if err != nil {
		return err
	}
	var failures []error
	for _, topic := range topics {
		if err := w.check(ctx); err != nil {
			return errors.Join(append(failures, err)...)
		}
		// Queue even blocked periods before the next calendar boundary. Their
		// contents are rendered only after this topic has recovered.
		err := postgres.WithinTopic(ctx, w.Pool, topic.ID, func(tx *postgres.Store, current domain.Topic) error {
			start, end, err := period.Bounds(now, current.Timezone, true)
			if err != nil {
				return err
			}
			players, err := tx.Players(ctx, current.ID)
			if err != nil || len(players) == 0 {
				return err
			}
			return tx.QueueReport(ctx, current.ID, string(period), start, end)
		})
		if err == nil {
			var ids []int64
			ids, err = repo.PendingReportIDs(ctx, topic.ID, string(period))
			if err == nil {
				for _, id := range ids {
					if err = w.deliverReport(ctx, topic.ID, id, constants, outcomes); err != nil {
						break
					}
				}
			}
		}
		if err != nil {
			failures = append(failures, fmt.Errorf("topic %d %s report: %w", topic.ID, period, err))
		}
	}
	return errors.Join(failures...)
}
func (w *Worker) Cycle(ctx context.Context) error {
	var failures []error
	outcomes, err := w.pollOnce(ctx)
	if err != nil {
		failures = append(failures, err)
	}
	now := w.now()
	if w.Ranks != nil {
		err := w.syncRanks(ctx, now)
		if errors.Is(err, ErrLockLost) {
			return errors.Join(append(failures, err)...)
		}
		if err != nil && ctx.Err() == nil && w.Log != nil {
			w.Log.Warn("rank history refresh failed", "error", logging.Redact(err.Error(), w.Secrets...))
		}
	}
	for _, period := range []domain.Period{domain.Day, domain.Week, domain.Month} {
		if err := w.check(ctx); err != nil {
			return errors.Join(append(failures, err)...)
		}
		if err := w.reportsOnce(ctx, period, now, outcomes); err != nil {
			failures = append(failures, err)
		}
	}
	return errors.Join(failures...)
}
