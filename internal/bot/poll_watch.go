package bot

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"dota-doggo/internal/domain"
	"dota-doggo/internal/format"
	"dota-doggo/internal/store/postgres"
	"github.com/jackc/pgx/v5/pgxpool"
)

// PollWatch runs in the bot process so a worker exit cannot disable alerts.
type PollWatch struct {
	Pool     *pgxpool.Pool
	Telegram Telegram
	Interval time.Duration
}

func (w PollWatch) Run(ctx context.Context, log *slog.Logger) {
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for ctx.Err() == nil {
		if err := w.check(ctx, time.Now()); err != nil && ctx.Err() == nil {
			log.Error("poll alert check failed", "error", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (w PollWatch) check(ctx context.Context, now time.Time) error {
	cutoff := domain.PollCutoff(now, w.Interval)
	listCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	topics, err := postgres.New(w.Pool).DuePollAlerts(listCtx, cutoff)
	cancel()
	if err != nil || len(topics) == 0 {
		return err
	}
	message := fmt.Sprintf("За три интервала (%s) в этой теме не завершилось ни одного успешного опроса. Подробности — /status.", format.PollDuration(now.Sub(cutoff)))
	parts, err := format.TextParts("⚠️ Опросы задерживаются", message)
	if err != nil {
		return err
	}
	var failures []error
	for _, topic := range topics {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		sendCtx, stop := context.WithTimeout(ctx, 30*time.Second)
		err := postgres.InTx(sendCtx, w.Pool, func(tx *postgres.Store) error {
			claimed, err := tx.ClaimPollAlert(sendCtx, topic.ID, cutoff)
			if err != nil || !claimed {
				return err
			}
			_, err = w.Telegram.SendMessageParts(sendCtx, topic, parts)
			return err
		})
		stop()
		if err != nil {
			failures = append(failures, fmt.Errorf("topic %d: %w", topic.ID, err))
		}
	}
	return errors.Join(failures...)
}
