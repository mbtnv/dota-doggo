//go:build integration

package jobs

import (
	"errors"
	"strings"
	"testing"

	"dota-doggo/internal/domain"
	"dota-doggo/internal/opendota"
	"dota-doggo/internal/store/postgres"
	"github.com/jackc/pgx/v5"
)

func TestSharedGameAfterOnePlayerRecovers(t *testing.T) {
	ctx, _, repo, api, sender, w := setup(t)
	topic, a := track(t, ctx, repo, -1, 123, "Alice", ptr(int64(99)))
	_, b := track(t, ctx, repo, -1, 456, "Bob", ptr(int64(99)))

	// Another topic loads Bob's part of the shared match first.
	other, _ := track(t, ctx, repo, -2, 456, "Other", nil)
	if err := repo.SetPaused(ctx, topic.ID, true); err != nil {
		t.Fatal(err)
	}
	game := match(t, 100)
	game.PlayerSlot, game.HeroID = ptr(1), ptr(1)
	api.matches[456] = []opendota.MatchData{game}
	if err := w.PollOnce(ctx); err != nil {
		t.Fatal(err)
	}
	if err := repo.SetPaused(ctx, other.ID, true); err != nil {
		t.Fatal(err)
	}
	if err := repo.SetPaused(ctx, topic.ID, false); err != nil {
		t.Fatal(err)
	}

	// Both players appear on the card, but OpenDota fails for Bob.
	api.matches[123] = []opendota.MatchData{match(t, 100)}
	offline := errors.New("Bob unavailable")
	api.fail[456] = offline
	if err := w.PollOnce(ctx); !errors.Is(err, offline) {
		t.Fatalf("first poll: %v", err)
	}
	sent := sender.snapshot()
	if len(sent) != 1 || sent[0].topic.ID != topic.ID || !strings.Contains(sent[0].text, "Alice и Bob") {
		t.Fatalf("expected one shared card, got %+v", sent)
	}
	if *cursor(t, ctx, repo, topic.ID, a) != 100 || *cursor(t, ctx, repo, topic.ID, b) != 99 {
		t.Fatal("failed player's cursor must not advance")
	}
	d, err := repo.MatchDelivery(ctx, topic.ID, 100)
	if err != nil || len(d.MessageIDs) != 1 || len(d.PlayerIDs) != 2 {
		t.Fatal("missing shared receipt", d, err)
	}
	w = &Worker{Pool: w.Pool, API: api, Sender: sender, Now: w.Now}
	if err := w.PollOnce(ctx); !errors.Is(err, offline) {
		t.Fatal("expected ongoing outage after restart", err)
	}
	delete(api.fail, 456)
	api.matches[456] = nil // The shared game has left the recentMatches window.
	if err := w.PollOnce(ctx); err != nil {
		t.Fatal(err)
	}
	if *cursor(t, ctx, repo, topic.ID, b) != 100 {
		t.Error("Bob did not catch up")
	}
	if _, err := repo.MatchDelivery(ctx, topic.ID, 100); !errors.Is(err, pgx.ErrNoRows) {
		t.Fatal("receipt not cleared after recovery", err)
	}
	if sent := sender.snapshot(); len(sent) != 1 {
		t.Fatalf("expected one notification for match 100, got %d", len(sent))
	}
}

func TestPendingGameDoesNotBlockUnrelatedPlayer(t *testing.T) {
	ctx, _, repo, api, sender, w := setup(t)
	topic, a := track(t, ctx, repo, -1, 123, "Alice", ptr(int64(99)))
	_, b := track(t, ctx, repo, -1, 456, "Bob", ptr(int64(99)))
	api.matches[123] = []opendota.MatchData{match(t, 100)}
	sender.failMatch = "/matches/100"
	if err := w.PollOnce(ctx); err == nil {
		t.Fatal("expected a send error")
	}
	if _, err := repo.MatchDelivery(ctx, topic.ID, 100); err != nil {
		t.Fatal(err)
	}

	sender.failMatch = ""
	offline := errors.New("Alice unavailable")
	api.fail[123] = offline
	api.matches[456] = []opendota.MatchData{match(t, 101)}
	err := w.PollOnce(ctx)
	if !errors.Is(err, offline) {
		t.Fatalf("expected Alice's API error, got %v", err)
	}
	afterFailure := sender.snapshot()
	cursorA, cursorB := *cursor(t, ctx, repo, topic.ID, a), *cursor(t, ctx, repo, topic.ID, b)
	if cursorA != 99 {
		t.Errorf("Alice's cursor advanced to %d during API failure", cursorA)
	}
	if len(afterFailure) != 1 || !strings.Contains(afterFailure[0].text, "/matches/101") || cursorB != 101 {
		t.Errorf("expected unrelated match 101 during Alice's outage. Sent %d, Bob's cursor %d, error %v", len(afterFailure), cursorB, err)
	}
	delete(api.fail, 123)
	api.matches[123] = []opendota.MatchData{match(t, 102)}
	if err := w.PollOnce(ctx); err != nil {
		t.Fatal(err)
	}
	sent := sender.snapshot()
	if len(sent) != 3 || !strings.Contains(sent[1].text, "/matches/100") || !strings.Contains(sent[2].text, "/matches/102") ||
		*cursor(t, ctx, repo, topic.ID, a) != 102 || *cursor(t, ctx, repo, topic.ID, b) != 101 {
		t.Fatal("expected Alice's notifications in order after recovery", sent)
	}
}

func TestSharedPendingGameAcknowledgesOnlySuccessfulPolls(t *testing.T) {
	ctx, _, repo, api, sender, w := setup(t)
	topic, a := track(t, ctx, repo, -1, 123, "Alice", ptr(int64(98)))
	_, b := track(t, ctx, repo, -1, 456, "Bob", ptr(int64(98)))
	api.matches[123] = []opendota.MatchData{match(t, 100)}
	api.matches[456] = []opendota.MatchData{match(t, 100)}
	sender.failMatch = "/matches/100"
	if err := w.PollOnce(ctx); err == nil {
		t.Fatal("expected a send error")
	}
	sender.failMatch = ""
	offline := errors.New("Alice unavailable")
	api.fail[123] = offline
	api.matches[456] = []opendota.MatchData{match(t, 101)}
	if err := w.PollOnce(ctx); !errors.Is(err, offline) {
		t.Fatal(err)
	}
	if *cursor(t, ctx, repo, topic.ID, a) != 98 || *cursor(t, ctx, repo, topic.ID, b) != 101 {
		t.Fatal("did not isolate player cursors")
	}
	delete(api.fail, 123)
	api.matches[123] = []opendota.MatchData{match(t, 99)}
	if err := w.PollOnce(ctx); err != nil {
		t.Fatal(err)
	}
	sent := sender.snapshot()
	if len(sent) != 3 || !strings.Contains(sent[0].text, "/matches/100") || !strings.Contains(sent[1].text, "/matches/101") ||
		!strings.Contains(sent[2].text, "/matches/99") || *cursor(t, ctx, repo, topic.ID, a) != 100 {
		t.Fatal("recovery skipped an older match or repeated the shared card", sent)
	}
}

func TestResyncAndUntrackClearSharedReceipts(t *testing.T) {
	ctx, pool, repo, api, sender, w := setup(t)
	a, alice := track(t, ctx, repo, -1, 123, "Alice", ptr(int64(100)))
	b, _ := track(t, ctx, repo, -2, 123, "Alice", ptr(int64(100)))
	_, bob := track(t, ctx, repo, -1, 456, "Bob", ptr(int64(99)))
	track(t, ctx, repo, -2, 456, "Bob", ptr(int64(99)))
	for _, topic := range []domain.Topic{a, b} {
		if err := repo.CreateMatchDelivery(ctx, topic.ID, 100, []int64{alice, bob}, []string{"shared"}); err != nil {
			t.Fatal(err)
		}
		if err := repo.AdvanceMatchDelivery(ctx, topic.ID, 100, 1); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := postgres.CommitHistory(ctx, pool, a.ID, bob, nil, 101); err != nil {
		t.Fatal(err)
	}
	if removed, err := repo.RemovePlayer(ctx, b.ID, "456"); err != nil || !removed {
		t.Fatal("untrack", removed, err)
	}
	api.fail[456] = errors.New("still offline")
	if err := w.PollOnce(ctx); !errors.Is(err, api.fail[456]) {
		t.Fatal(err)
	}
	for _, topic := range []domain.Topic{a, b} {
		if _, err := repo.MatchDelivery(ctx, topic.ID, 100); !errors.Is(err, pgx.ErrNoRows) {
			t.Fatal("obsolete receipt", topic.ID, err)
		}
	}
	if len(sender.snapshot()) != 0 || *cursor(t, ctx, repo, a.ID, bob) != 101 {
		t.Fatal("obsolete receipt affected delivery")
	}
}

func TestRecentMatchesSharedOnlyWithinOnePoll(t *testing.T) {
	ctx, _, repo, api, sender, w := setup(t)
	a, player := track(t, ctx, repo, -1, 123, "new", nil)
	b, _ := track(t, ctx, repo, -2, 123, "existing", ptr(int64(99)))
	calls := 0
	api.hook = func(int64) { calls++ }
	if err := w.PollOnce(ctx); err != nil || calls != 1 {
		t.Fatal("empty result", calls, err)
	}
	offline := errors.New("unavailable")
	api.fail[123] = offline
	if err := w.PollOnce(ctx); !errors.Is(err, offline) || calls != 2 {
		t.Fatal("failed poll", calls, err)
	}
	for _, topic := range []domain.Topic{a, b} {
		state, err := repo.Runtime(ctx, topic.ID)
		if err != nil || state.Error == nil {
			t.Fatal("missing topic failure", state, err)
		}
	}
	delete(api.fail, 123)
	api.matches[123] = []opendota.MatchData{match(t, 100)}
	if err := w.PollOnce(ctx); err != nil || calls != 3 {
		t.Fatal("recovery", calls, err)
	}
	sent := sender.snapshot()
	if len(sent) != 1 || sent[0].topic.ID != b.ID || !strings.Contains(sent[0].text, "existing") ||
		*cursor(t, ctx, repo, a.ID, player) != 100 || *cursor(t, ctx, repo, b.ID, player) != 100 {
		t.Fatal("silent initialization affected the other topic", sent)
	}
}
