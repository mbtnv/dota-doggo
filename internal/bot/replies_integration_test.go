//go:build integration

package bot

import (
	"sync"
	"sync/atomic"
	"testing"

	"dota-doggo/internal/store/postgres"
	"dota-doggo/internal/telegram"
	"dota-doggo/internal/testdb"
)

func TestCommandReplayAcrossRestartsAndIndependentMessages(t *testing.T) {
	ctx, db, pool := testdb.Open(t, true)
	tg := &fakeTelegram{}
	msg := telegram.Message{ID: 11, Chat: telegram.Chat{ID: -555, Type: "supergroup"}, ThreadID: ref(int64(10)), Text: "/help"}
	deliver := func(botID int64, m telegram.Message, want int) {
		t.Helper()
		// New handler and store simulate a restart before the polling offset
		// has reached Telegram.
		h := Handler{BotID: botID, Repo: postgres.New(pool), Telegram: tg}
		if err := h.Handle(ctx, m); err != nil {
			t.Fatal(err)
		}
		if len(tg.messages) != want {
			t.Fatalf("got %d replies, want %d", len(tg.messages), want)
		}
	}
	deliver(123, msg, 1)
	deliver(123, msg, 1)
	deliver(456, msg, 2)
	other := msg
	other.Chat.ID = -556
	deliver(123, other, 3)
	other = msg
	other.ID++
	deliver(123, other, 4)
	if _, err := db.ExecContext(ctx, "UPDATE command_receipts SET claimed_at=now()-interval '49 hours' WHERE bot_id=456"); err != nil {
		t.Fatal(err)
	}
	deliver(123, msg, 4)
	var count int
	if err := db.QueryRowContext(ctx, "SELECT count(*) FROM command_receipts").Scan(&count); err != nil || count != 3 {
		t.Fatal(count, err)
	}
}

func TestConcurrentCommandOnlyEnqueuesOnce(t *testing.T) {
	ctx, _, pool := testdb.Open(t, true)
	repo := postgres.New(pool)
	topic, err := repo.EnsureTopic(ctx, -777, nil, nil, "UTC")
	if err != nil {
		t.Fatal(err)
	}
	player, err := repo.UpsertPlayer(ctx, 123, "Max", nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := repo.AddPlayer(ctx, topic.ID, player, nil, nil); err != nil {
		t.Fatal(err)
	}
	msg := telegram.Message{ID: 12, Chat: telegram.Chat{ID: -777, Type: "group"}, From: &telegram.User{ID: 42}, Text: "/resync 30"}
	var sends, jobs atomic.Int32
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			tg := &fakeTelegram{}
			queue := &fakeQueue{}
			h := Handler{BotID: 123, Repo: repo, Telegram: tg, Jobs: queue}
			if err := h.Handle(ctx, msg); err != nil {
				t.Error(err)
			}
			sends.Add(int32(len(tg.messages)))
			jobs.Add(int32(queue.calls))
		})
	}
	wg.Wait()
	if sends.Load() != 1 || jobs.Load() != 1 {
		t.Fatal(sends.Load(), jobs.Load())
	}
}
