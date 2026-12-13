//go:build integration

package service

import (
	"context"
	"errors"
	"testing"

	"dota-doggo/internal/domain"
	"dota-doggo/internal/opendota"
	"dota-doggo/internal/store/postgres"
	"dota-doggo/internal/testdb"
)

func TestHistoryRefreshesStoredSparseMatchAndKeepsTopicCursorsIndependent(t *testing.T) {
	ctx, _, pool := testdb.Open(t, true)
	repo := postgres.New(pool)
	topic, err := repo.EnsureTopic(ctx, -1, nil, nil, "UTC")
	if err != nil {
		t.Fatal(err)
	}
	other, err := repo.EnsureTopic(ctx, -2, nil, nil, "UTC")
	if err != nil {
		t.Fatal(err)
	}
	id, err := repo.UpsertPlayer(ctx, 123, "Player", nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, topicID := range []int64{topic.ID, other.ID} {
		if _, err := repo.AddPlayer(ctx, topicID, id, nil, nil); err != nil {
			t.Fatal(err)
		}
	}
	full := historyMatch(t, 100)
	brief := full
	brief.HeroDamage = nil
	m, err := brief.Snapshot(id)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := repo.SaveMatches(ctx, []domain.Match{m}); err != nil {
		t.Fatal(err)
	}
	api := &historyAPI{pages: map[int][]opendota.MatchData{0: {brief}}, details: map[int64][]opendota.MatchData{100: {full}}}
	history := History{API: api, Commit: func(ctx context.Context, topicID, playerID int64, matches []domain.Match, cursor int64) (int, error) {
		return postgres.CommitHistory(ctx, pool, topicID, playerID, matches, cursor)
	}}
	player := domain.Player{ID: id, AccountID: 123}
	result, err := history.Sync(ctx, topic.ID, player, 7, nil)
	if err != nil || result != (HistoryResult{Fetched: 1}) {
		t.Fatal(result, err)
	}
	rows, err := repo.RecentMatches(ctx, []int64{id}, []int64{id}, 1)
	if err != nil || len(rows) != 1 || rows[0].HeroDamage != 30000 {
		t.Fatal(rows, err)
	}
	players, err := repo.Players(ctx, topic.ID)
	if err != nil || players[0].LastSeenMatchID == nil || *players[0].LastSeenMatchID != 100 {
		t.Fatal(players, err)
	}
	players, err = repo.Players(ctx, other.ID)
	if err != nil || players[0].LastSeenMatchID != nil {
		t.Fatal(players, err)
	}
	api.detailErr = map[int64]error{100: errors.New("offline")}
	result, err = history.Sync(ctx, topic.ID, player, 7, nil)
	if err != nil || result.Failed != 1 || result.Inserted != 0 {
		t.Fatal(result, err)
	}
	rows, err = repo.RecentMatches(ctx, []int64{id}, []int64{id}, 1)
	if err != nil || len(rows) != 1 || rows[0].HeroDamage != 30000 {
		t.Fatal(rows, err)
	}

	// Force the cursor update to fail after SaveMatches. Retain the previous
	// successful resync and roll back just the new match.
	if _, err := pool.Exec(ctx, "ALTER TABLE topic_players ADD CHECK (last_seen_match_id <= 100)"); err != nil {
		t.Fatal(err)
	}
	next := historyMatch(t, 101)
	api.pages[0] = []opendota.MatchData{next}
	api.details[101] = []opendota.MatchData{next}
	result, err = history.Sync(ctx, topic.ID, player, 7, nil)
	if err == nil || result.Inserted != 0 {
		t.Fatal("expected a failed commit", result, err)
	}
	rows, err = repo.RecentMatches(ctx, []int64{id}, []int64{id}, 2)
	if err != nil || len(rows) != 1 || rows[0].ID != 100 {
		t.Fatal("failed commit changed history", rows, err)
	}
	players, err = repo.Players(ctx, topic.ID)
	if err != nil || len(players) != 1 || players[0].LastSeenMatchID == nil || *players[0].LastSeenMatchID != 100 {
		t.Fatal("failed commit changed cursor", players, err)
	}
}
