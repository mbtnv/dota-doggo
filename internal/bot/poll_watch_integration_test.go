//go:build integration

package bot

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"dota-doggo/internal/domain"
	"dota-doggo/internal/store/postgres"
	"dota-doggo/internal/testdb"
)

type alertTelegram struct {
	fakeTelegram
	sendErr error
}

func (tg *alertTelegram) SendMessageParts(ctx context.Context, topic domain.Topic, parts []string) ([]int64, error) {
	if tg.sendErr != nil {
		return nil, tg.sendErr
	}
	return tg.fakeTelegram.SendMessageParts(ctx, topic, parts)
}

func TestIndependentPollAlert(t *testing.T) {
	ctx, _, pool := testdb.Open(t, true)
	repo := postgres.New(pool)
	thread := int64(45211)
	topic, err := repo.EnsureTopic(ctx, -100, &thread, nil, "Europe/Moscow")
	if err != nil {
		t.Fatal(err)
	}
	tg := &alertTelegram{}
	const interval = 10 * time.Minute
	check := func(at time.Time, want int) {
		t.Helper()
		// Each check uses a fresh watcher, as on a bot restart.
		w := PollWatch{pool, tg, interval}
		if err := w.check(ctx, at); !errors.Is(err, tg.sendErr) {
			t.Fatal(err)
		}
		if len(tg.messages) != want {
			t.Fatalf("at %s: got %d messages, want %d", at, len(tg.messages), want)
		}
	}
	deadline := topic.CreatedAt.Add(3 * interval)
	check(deadline, 0) // Empty roster.
	player, err := repo.UpsertPlayer(ctx, 123, "test", nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := repo.AddPlayer(ctx, topic.ID, player, nil, nil); err != nil {
		t.Fatal(err)
	}
	check(deadline.Add(-time.Microsecond), 0)
	tg.sendErr = errors.New("Telegram unavailable")
	check(deadline, 0)
	tg.sendErr = nil
	// A stalled worker can still hold its topic and player locks. Two bot
	// checks must deliver once without waiting for that worker.
	stalled, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer stalled.Rollback(ctx)
	if _, err := postgres.New(stalled).LockTopic(ctx, topic.ID); err != nil {
		t.Fatal(err)
	}
	alertCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	w := PollWatch{pool, tg, interval}
	errs := make(chan error, 2)
	for range 2 {
		go func() { errs <- w.check(alertCtx, deadline) }()
	}
	for range 2 {
		if err := <-errs; err != nil {
			t.Fatal(err)
		}
	}
	if err := stalled.Rollback(ctx); err != nil {
		t.Fatal(err)
	}
	check(deadline.Add(time.Hour), 1)
	if got := tg.destinations[0]; got.ChatID != topic.ChatID || got.ThreadID == nil || *got.ThreadID != thread || !strings.Contains(tg.messages[0], "/status") {
		t.Fatal(got, tg.messages)
	}

	// Repeated failed or unfinished attempts cannot postpone the warning.
	success := deadline.Add(time.Hour)
	if err := repo.MarkFinished(ctx, topic.ID, success.Add(-time.Second), success, nil); err != nil {
		t.Fatal(err)
	}
	next := success.Add(3 * interval)
	if err := repo.MarkFinished(ctx, topic.ID, next.Add(-2*time.Minute), next.Add(-time.Minute), ref("failed")); err != nil {
		t.Fatal(err)
	}
	if err := repo.MarkStarted(ctx, topic.ID, next.Add(-time.Second)); err != nil {
		t.Fatal(err)
	}
	check(next.Add(-time.Microsecond), 1)
	check(next, 2)
	check(next.Add(time.Hour), 2)
	if err := repo.SetPaused(ctx, topic.ID, true); err != nil {
		t.Fatal(err)
	}
	check(next.Add(24*time.Hour), 2)
}

func TestResumeGrantsOneGracePeriod(t *testing.T) {
	ctx, _, pool := testdb.Open(t, true)
	repo := postgres.New(pool)
	topic, err := repo.EnsureTopic(ctx, -100, nil, nil, "UTC")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, "UPDATE tracked_topics SET created_at=now()-interval '2 days' WHERE id=$1", topic.ID); err != nil {
		t.Fatal(err)
	}
	player, err := repo.UpsertPlayer(ctx, 123, "test", nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := repo.AddPlayer(ctx, topic.ID, player, nil, nil); err != nil {
		t.Fatal(err)
	}
	if err := repo.SetPaused(ctx, topic.ID, true); err != nil {
		t.Fatal(err)
	}
	tg := &alertTelegram{}
	w := PollWatch{pool, tg, 10 * time.Minute}
	if err := w.check(ctx, time.Now()); err != nil || len(tg.messages) != 0 {
		t.Fatal(err, tg.messages)
	}
	if err := repo.SetPaused(ctx, topic.ID, false); err != nil {
		t.Fatal(err)
	}
	state, err := repo.Runtime(ctx, topic.ID)
	if err != nil || state.ResumedAt == nil || state.SucceededAt != nil {
		t.Fatal(state, err)
	}
	if err := repo.SetPaused(ctx, topic.ID, false); err != nil {
		t.Fatal(err)
	}
	deadline := state.ResumedAt.Add(30 * time.Minute)
	if err := w.check(ctx, deadline.Add(-time.Microsecond)); err != nil || len(tg.messages) != 0 {
		t.Fatal(err, tg.messages)
	}
	if err := w.check(ctx, deadline); err != nil || len(tg.messages) != 1 {
		t.Fatal(err, tg.messages)
	}
}
